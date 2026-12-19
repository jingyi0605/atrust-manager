package backend

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ForwardConfig describes a local TCP port forward routed through an aTrust server's SOCKS5 tunnel.
// It enables any TCP protocol (SSH, RDP, MySQL, PostgreSQL, Redis, VNC, etc.) to connect directly
// to a local TCP endpoint (e.g. 127.0.0.1:15000) without requiring native SOCKS5 support in the client.
type ForwardConfig struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ServerID   string `json:"serverId"`
	ListenHost string `json:"listenHost"` // default 127.0.0.1
	ListenPort int    `json:"listenPort"` // 0 = auto-allocate starting from 15000
	Target     string `json:"target"`     // host:port
	Protocol   string `json:"protocol"`   // tcp | ssh | rdp | mysql | postgres | redis | vnc
	AutoStart  bool   `json:"autoStart"`
	Enabled    bool   `json:"enabled"`
}

// ForwardState holds live runtime metrics for a TCP forward.
type ForwardState struct {
	ID          string `json:"id"`
	Running     bool   `json:"running"`
	ListenAddr  string `json:"listenAddr"`
	ServerName  string `json:"serverName"`
	ServerPhase string `json:"serverPhase"`
	ActiveConns int64  `json:"activeConns"`
	TotalConns  int64  `json:"totalConns"`
	BytesIn     int64  `json:"bytesIn"`
	BytesOut    int64  `json:"bytesOut"`
	LastError   string `json:"lastError"`
}

// ForwardView combines persisted forward config with live runtime state.
type ForwardView struct {
	Config  ForwardConfig `json:"config"`
	Runtime ForwardState  `json:"runtime"`
}

type forwardRunner struct {
	mu          sync.Mutex
	cfg         ForwardConfig
	ln          net.Listener
	listenAddr  string
	running     bool
	lastError   string
	conns       map[net.Conn]struct{}
	activeConns atomic.Int64
	totalConns  atomic.Int64
	bytesIn     atomic.Int64
	bytesOut    atomic.Int64
}

func (r *forwardRunner) setError(msg string) {
	r.mu.Lock()
	r.lastError = msg
	r.mu.Unlock()
}

func (r *forwardRunner) trackConn(c net.Conn) {
	r.mu.Lock()
	if r.conns == nil {
		r.conns = make(map[net.Conn]struct{})
	}
	r.conns[c] = struct{}{}
	r.mu.Unlock()
}

func (r *forwardRunner) untrackConn(c net.Conn) {
	r.mu.Lock()
	delete(r.conns, c)
	r.mu.Unlock()
}

func (r *forwardRunner) stop() {
	r.mu.Lock()
	ln := r.ln
	r.ln = nil
	r.running = false
	conns := make([]net.Conn, 0, len(r.conns))
	for c := range r.conns {
		conns = append(conns, c)
	}
	r.conns = nil
	r.mu.Unlock()

	if ln != nil {
		_ = ln.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
}

func (r *forwardRunner) state(serverName, serverPhase string) ForwardState {
	r.mu.Lock()
	running := r.running
	addr := r.listenAddr
	if addr == "" {
		addr = net.JoinHostPort(defaultListenHost(r.cfg.ListenHost), strconv.Itoa(r.cfg.ListenPort))
	}
	lastErr := r.lastError
	id := r.cfg.ID
	r.mu.Unlock()
	return ForwardState{
		ID:          id,
		Running:     running,
		ListenAddr:  addr,
		ServerName:  serverName,
		ServerPhase: serverPhase,
		ActiveConns: r.activeConns.Load(),
		TotalConns:  r.totalConns.Load(),
		BytesIn:     r.bytesIn.Load(),
		BytesOut:    r.bytesOut.Load(),
		LastError:   lastErr,
	}
}

type persistedForwards struct {
	Forwards []ForwardConfig `json:"forwards"`
}

// ForwardManager manages persisted TCP port forwards and their live listeners.
type ForwardManager struct {
	mu       sync.RWMutex
	path     string
	configs  []ForwardConfig
	runners  map[string]*forwardRunner
	portNext int
	resolve  func(serverID string) (socksAddr, serverName, phase string, err error)
	onChange func(id string)
}

func NewForwardManager(dir string, resolve func(serverID string) (string, string, string, error), onChange func(string)) *ForwardManager {
	_ = os.MkdirAll(dir, 0o700)
	return &ForwardManager{
		path:     filepath.Join(dir, "forwards.json"),
		runners:  make(map[string]*forwardRunner),
		portNext: 15000,
		resolve:  resolve,
		onChange: onChange,
	}
}

func (m *ForwardManager) LoadAndAutoStart() {
	b, err := os.ReadFile(m.path)
	if err != nil {
		return
	}
	var p persistedForwards
	if err := json.Unmarshal(b, &p); err != nil {
		return
	}
	m.mu.Lock()
	m.configs = p.Forwards
	for _, c := range p.Forwards {
		if c.ListenPort >= m.portNext {
			m.portNext = c.ListenPort + 1
		}
		m.runners[c.ID] = &forwardRunner{cfg: c}
	}
	m.mu.Unlock()

	for _, c := range p.Forwards {
		if c.AutoStart && c.Enabled {
			_ = m.Start(c.ID)
		}
	}
}

func (m *ForwardManager) saveLocked() {
	p := persistedForwards{Forwards: make([]ForwardConfig, len(m.configs))}
	copy(p.Forwards, m.configs)
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, m.path)
}

func (m *ForwardManager) nextFreePortLocked(host string) int {
	used := make(map[int]bool, len(m.configs))
	for _, c := range m.configs {
		if c.ListenPort > 0 {
			used[c.ListenPort] = true
		}
	}
	for tries := 0; tries < 5000; tries++ {
		p := m.portNext
		m.portNext++
		if p < 1024 || p > 65000 {
			p = 15000
			m.portNext = 15001
		}
		if used[p] {
			continue
		}
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(p)))
		if err == nil {
			_ = ln.Close()
			return p
		}
	}
	return m.portNext
}

func defaultListenHost(h string) string {
	h = strings.TrimSpace(h)
	if h == "" {
		return "127.0.0.1"
	}
	return h
}

func inferForwardProtocol(target, proto string) string {
	proto = strings.ToLower(strings.TrimSpace(proto))
	if proto != "" {
		return proto
	}
	_, portStr, err := net.SplitHostPort(target)
	if err != nil {
		return "tcp"
	}
	p, _ := strconv.Atoi(portStr)
	switch p {
	case 22:
		return "ssh"
	case 3389:
		return "rdp"
	case 3306:
		return "mysql"
	case 5432:
		return "postgres"
	case 6379:
		return "redis"
	case 5900, 5901:
		return "vnc"
	case 1433:
		return "mssql"
	case 27017:
		return "mongo"
	default:
		return "tcp"
	}
}

func normalizeForwardTarget(raw string) (string, error) {
	host, port, err := normalizeHostPort(raw, 0, 0)
	if err != nil {
		return "", err
	}
	if port <= 0 || port > 65535 {
		return "", fmt.Errorf("目标端口无效：%d", port)
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), nil
}

func (m *ForwardManager) List() []ForwardView {
	m.mu.RLock()
	list := make([]ForwardConfig, len(m.configs))
	copy(list, m.configs)
	runners := make(map[string]*forwardRunner, len(m.runners))
	for k, v := range m.runners {
		runners[k] = v
	}
	m.mu.RUnlock()

	out := make([]ForwardView, 0, len(list))
	for _, c := range list {
		var sName, sPhase string
		if m.resolve != nil {
			if _, name, phase, err := m.resolve(c.ServerID); err == nil {
				sName, sPhase = name, phase
			}
		}
		st := ForwardState{
			ID:          c.ID,
			ListenAddr:  net.JoinHostPort(defaultListenHost(c.ListenHost), strconv.Itoa(c.ListenPort)),
			ServerName:  sName,
			ServerPhase: sPhase,
		}
		if r := runners[c.ID]; r != nil {
			st = r.state(sName, sPhase)
		}
		out = append(out, ForwardView{Config: c, Runtime: st})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Config.Name != out[j].Config.Name {
			return out[i].Config.Name < out[j].Config.Name
		}
		return out[i].Config.ListenPort < out[j].Config.ListenPort
	})
	return out
}

func (m *ForwardManager) ResolveID(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", fmt.Errorf("请指定转发 ID 或名称")
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, c := range m.configs {
		if c.ID == ref {
			return c.ID, nil
		}
	}
	for _, c := range m.configs {
		if c.Name == ref {
			return c.ID, nil
		}
	}
	for _, c := range m.configs {
		if strings.EqualFold(c.Name, ref) {
			return c.ID, nil
		}
	}
	return "", fmt.Errorf("未找到 TCP 转发 %q", ref)
}

func (m *ForwardManager) Add(c ForwardConfig) (ForwardConfig, error) {
	target, err := normalizeForwardTarget(c.Target)
	if err != nil {
		return c, fmt.Errorf("目标地址无效：%w", err)
	}
	c.Target = target
	if strings.TrimSpace(c.ServerID) == "" {
		return c, fmt.Errorf("请选择所属 aTrust 节点")
	}
	if m.resolve != nil {
		if _, _, _, err := m.resolve(c.ServerID); err != nil {
			return c, err
		}
	}
	c.ListenHost = defaultListenHost(c.ListenHost)
	c.Protocol = inferForwardProtocol(c.Target, c.Protocol)
	if strings.TrimSpace(c.Name) == "" {
		c.Name = fmt.Sprintf("%s-%s", strings.ToUpper(c.Protocol), c.Target)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if c.ListenPort == 0 {
		c.ListenPort = m.nextFreePortLocked(c.ListenHost)
	} else {
		if c.ListenPort < 1 || c.ListenPort > 65535 {
			return c, fmt.Errorf("本地端口无效：%d", c.ListenPort)
		}
		for _, ex := range m.configs {
			if ex.ListenPort == c.ListenPort && defaultListenHost(ex.ListenHost) == c.ListenHost {
				return c, fmt.Errorf("本地端口 %s:%d 已被转发「%s」使用", c.ListenHost, c.ListenPort, ex.Name)
			}
		}
	}
	c.ID = newID()
	c.Enabled = true
	m.configs = append(m.configs, c)
	m.runners[c.ID] = &forwardRunner{cfg: c}
	m.saveLocked()
	return c, nil
}

func (m *ForwardManager) Update(c ForwardConfig) error {
	target, err := normalizeForwardTarget(c.Target)
	if err != nil {
		return fmt.Errorf("目标地址无效：%w", err)
	}
	c.Target = target
	if strings.TrimSpace(c.ServerID) == "" {
		return fmt.Errorf("请选择所属 aTrust 节点")
	}
	if m.resolve != nil {
		if _, _, _, err := m.resolve(c.ServerID); err != nil {
			return err
		}
	}
	c.ListenHost = defaultListenHost(c.ListenHost)
	c.Protocol = inferForwardProtocol(c.Target, c.Protocol)
	if strings.TrimSpace(c.Name) == "" {
		c.Name = fmt.Sprintf("%s-%s", strings.ToUpper(c.Protocol), c.Target)
	}

	var wasRunning bool
	m.mu.Lock()
	idx := -1
	for i := range m.configs {
		if m.configs[i].ID == c.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.mu.Unlock()
		return fmt.Errorf("未找到该转发规则")
	}
	if c.ListenPort == 0 {
		c.ListenPort = m.configs[idx].ListenPort
	}
	for i, ex := range m.configs {
		if i != idx && ex.ListenPort == c.ListenPort && defaultListenHost(ex.ListenHost) == c.ListenHost {
			m.mu.Unlock()
			return fmt.Errorf("本地端口 %s:%d 已被转发「%s」使用", c.ListenHost, c.ListenPort, ex.Name)
		}
	}
	c.Enabled = true
	if r := m.runners[c.ID]; r != nil {
		r.mu.Lock()
		wasRunning = r.running
		r.mu.Unlock()
		r.stop()
	}
	m.configs[idx] = c
	m.runners[c.ID] = &forwardRunner{cfg: c}
	m.saveLocked()
	m.mu.Unlock()

	if wasRunning {
		return m.Start(c.ID)
	}
	if m.onChange != nil {
		m.onChange(c.ID)
	}
	return nil
}

func (m *ForwardManager) Delete(id string) error {
	m.mu.Lock()
	if r := m.runners[id]; r != nil {
		r.stop()
		delete(m.runners, id)
	}
	found := false
	for idx := range m.configs {
		if m.configs[idx].ID == id {
			m.configs = append(m.configs[:idx], m.configs[idx+1:]...)
			found = true
			break
		}
	}
	if found {
		m.saveLocked()
	}
	m.mu.Unlock()
	if !found {
		return fmt.Errorf("未找到该转发规则")
	}
	if m.onChange != nil {
		m.onChange(id)
	}
	return nil
}

func (m *ForwardManager) Start(id string) error {
	m.mu.RLock()
	r := m.runners[id]
	m.mu.RUnlock()
	if r == nil {
		return fmt.Errorf("转发规则不存在")
	}

	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return nil
	}
	addr := net.JoinHostPort(defaultListenHost(r.cfg.ListenHost), strconv.Itoa(r.cfg.ListenPort))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		r.lastError = err.Error()
		r.mu.Unlock()
		return fmt.Errorf("监听 %s 失败：%w", addr, err)
	}
	r.ln = ln
	r.listenAddr = ln.Addr().String()
	r.running = true
	r.lastError = ""
	r.mu.Unlock()

	go m.acceptLoop(r, ln)
	if m.onChange != nil {
		m.onChange(id)
	}
	return nil
}

func (m *ForwardManager) Stop(id string) error {
	m.mu.RLock()
	r := m.runners[id]
	m.mu.RUnlock()
	if r == nil {
		return fmt.Errorf("转发规则不存在")
	}
	r.stop()
	if m.onChange != nil {
		m.onChange(id)
	}
	return nil
}

func (m *ForwardManager) StopAll() {
	m.mu.RLock()
	runners := make([]*forwardRunner, 0, len(m.runners))
	for _, r := range m.runners {
		runners = append(runners, r)
	}
	m.mu.RUnlock()
	for _, r := range runners {
		r.stop()
	}
}

// Ensure finds an existing forward for (serverID, target) or creates one, and ensures it is running.
func (m *ForwardManager) Ensure(serverID, target, name, proto string) (ForwardView, error) {
	normTarget, err := normalizeForwardTarget(target)
	if err != nil {
		return ForwardView{}, fmt.Errorf("目标地址无效：%w", err)
	}
	var existingID string
	m.mu.RLock()
	for _, c := range m.configs {
		if c.ServerID == serverID && strings.EqualFold(c.Target, normTarget) {
			existingID = c.ID
			break
		}
	}
	m.mu.RUnlock()

	id := existingID
	if id == "" {
		cfg, err := m.Add(ForwardConfig{
			Name:      name,
			ServerID:  serverID,
			Target:    normTarget,
			Protocol:  proto,
			AutoStart: true,
		})
		if err != nil {
			return ForwardView{}, err
		}
		id = cfg.ID
	}
	if err := m.Start(id); err != nil {
		return ForwardView{}, err
	}
	for _, v := range m.List() {
		if v.Config.ID == id {
			return v, nil
		}
	}
	return ForwardView{}, fmt.Errorf("创建转发失败")
}

func (m *ForwardManager) acceptLoop(r *forwardRunner, ln net.Listener) {
	for {
		client, err := ln.Accept()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				r.setError(err.Error())
			}
			return
		}
		go m.handleConn(r, client)
	}
}

func (m *ForwardManager) handleConn(r *forwardRunner, client net.Conn) {
	r.trackConn(client)
	r.activeConns.Add(1)
	r.totalConns.Add(1)
	defer func() {
		_ = client.Close()
		r.untrackConn(client)
		r.activeConns.Add(-1)
		if m.onChange != nil {
			m.onChange(r.cfg.ID)
		}
	}()

	if m.resolve == nil {
		r.setError("未配置节点解析器")
		return
	}
	socksAddr, serverName, phase, err := m.resolve(r.cfg.ServerID)
	if err != nil {
		r.setError(err.Error())
		return
	}
	if phase != "running" || socksAddr == "" {
		r.setError(fmt.Sprintf("所属节点「%s」未连接（当前状态：%s）", serverName, phase))
		return
	}

	upstream, err := dialViaSOCKS5(socksAddr, r.cfg.Target, 15*time.Second)
	if err != nil {
		r.setError(fmt.Sprintf("经节点「%s」连接 %s 失败：%v", serverName, r.cfg.Target, err))
		return
	}
	r.trackConn(upstream)
	defer func() {
		_ = upstream.Close()
		r.untrackConn(upstream)
	}()

	r.setError("")
	if m.onChange != nil {
		m.onChange(r.cfg.ID)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		n, _ := io.Copy(upstream, client)
		r.bytesOut.Add(n)
		closeWrite(upstream)
	}()
	go func() {
		defer wg.Done()
		n, _ := io.Copy(client, upstream)
		r.bytesIn.Add(n)
		closeWrite(client)
	}()
	wg.Wait()
}

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}

// ---------- App facade methods for TCP forwards ----------

func (a *App) ListForwards() []ForwardView {
	if a.forwards == nil {
		return []ForwardView{}
	}
	return a.forwards.List()
}

func (a *App) AddForward(c ForwardConfig) (ForwardConfig, error) {
	if a.forwards == nil {
		return c, fmt.Errorf("转发模块未初始化")
	}
	cfg, err := a.forwards.Add(c)
	if err == nil {
		a.notifyForward(cfg.ID)
	}
	return cfg, err
}

func (a *App) UpdateForward(c ForwardConfig) error {
	if a.forwards == nil {
		return fmt.Errorf("转发模块未初始化")
	}
	return a.forwards.Update(c)
}

func (a *App) DeleteForward(id string) error {
	if a.forwards == nil {
		return fmt.Errorf("转发模块未初始化")
	}
	return a.forwards.Delete(id)
}

func (a *App) StartForward(id string) error {
	if a.forwards == nil {
		return fmt.Errorf("转发模块未初始化")
	}
	return a.forwards.Start(id)
}

func (a *App) StopForward(id string) error {
	if a.forwards == nil {
		return fmt.Errorf("转发模块未初始化")
	}
	return a.forwards.Stop(id)
}

func (a *App) StopAllForwards() {
	if a.forwards != nil {
		a.forwards.StopAll()
	}
}

func (a *App) EnsureForward(serverID, target, name, proto string) (ForwardView, error) {
	if a.forwards == nil {
		return ForwardView{}, fmt.Errorf("转发模块未初始化")
	}
	return a.forwards.Ensure(serverID, target, name, proto)
}

func (a *App) ResolveForwardID(ref string) (string, error) {
	if a.forwards == nil {
		return "", fmt.Errorf("转发模块未初始化")
	}
	return a.forwards.ResolveID(ref)
}
