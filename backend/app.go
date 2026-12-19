package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// App 是暴露给前端的门面。
type App struct {
	mu        sync.RWMutex
	eventMu   sync.RWMutex
	store     *Store
	instances map[string]*Instance
	configs   []ServerConfig
	exePath   string
	dataDir   string
	portNext  int
	ctx       context.Context
	eventEmit func(name string, data ...any)
	forwards  *ForwardManager
}

func defaultExeName() string {
	if runtime.GOOS == "windows" {
		return "zju-connect.exe"
	}
	return "zju-connect"
}

// SetEventEmitter registers an optional event sink used by the local HTTP/SSE control server.
func (a *App) SetEventEmitter(fn func(name string, data ...any)) {
	a.eventMu.Lock()
	a.eventEmit = fn
	a.eventMu.Unlock()
}

func NewApp() *App {
	home, _ := os.UserHomeDir()
	base := filepath.Join(home, ".atrust-manager")
	app := &App{
		store:     NewStore(base, "local-machine"),
		instances: map[string]*Instance{},
		exePath:   resolveExe(),
		dataDir:   filepath.Join(base, "profiles"),
		portNext:  11080,
	}
	app.forwards = NewForwardManager(base, app.resolveServerSOCKS, app.notifyForward)
	return app
}

func (a *App) resolveServerSOCKS(serverID string) (string, string, string, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, c := range a.configs {
		if c.ID == serverID {
			phase := "stopped"
			if inst := a.instances[c.ID]; inst != nil {
				phase = inst.State().Phase
			}
			return fmt.Sprintf("127.0.0.1:%d", c.SocksPort), c.Name, phase, nil
		}
	}
	return "", "", "", fmt.Errorf("未找到所属服务器（ID: %s）", serverID)
}

func resolveExe() string {
	exeName := defaultExeName()
	if p, err := os.Executable(); err == nil {
		dir := filepath.Dir(p)
		cand := filepath.Join(dir, exeName)
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	if p, err := exec.LookPath(exeName); err == nil {
		return p
	}
	return exeName
}

func (a *App) startup() {
	list, err := a.store.Load()
	if err == nil {
		a.mu.Lock()
		a.configs = list
		for _, c := range list {
			if c.SocksPort >= a.portNext {
				a.portNext = c.SocksPort + 100
			}
			a.instances[c.ID] = NewInstance(c, a.exePath, filepath.Join(a.dataDir, c.ID), a.notify)
		}
		a.mu.Unlock()
	}
	// 自动连接
	for _, c := range list {
		if c.AutoConnect && c.Enabled {
			_ = a.Connect(c.ID)
		}
	}
	// 加载并自动启动 TCP 端口转发
	if a.forwards != nil {
		a.forwards.LoadAndAutoStart()
	}
	// 健康巡检
	go func() {
		t := time.NewTicker(5 * time.Second)
		for range t.C {
			a.mu.RLock()
			ids := make([]string, 0, len(a.instances))
			for id := range a.instances {
				ids = append(ids, id)
			}
			a.mu.RUnlock()
			for _, id := range ids {
				inst := a.instance(id)
				if inst == nil || !inst.Running() {
					continue
				}
				inst.ProbePorts()
			}
		}
	}()
}

func (a *App) emitEvent(name string, data ...any) {
	a.eventMu.RLock()
	fn := a.eventEmit
	ctx := a.ctx
	a.eventMu.RUnlock()
	if fn != nil {
		fn(name, data...)
	}
	emitRuntimeEvent(ctx, name, data...)
}

func (a *App) notify(id string) {
	a.emitEvent("state", id)
}

func (a *App) notifyForward(id string) {
	a.emitEvent("forward", id)
}

// ResolveServerID resolves a server by exact ID, exact Name, or case-insensitive Name.
func (a *App) ResolveServerID(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", fmt.Errorf("请指定服务器名称或 ID")
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, c := range a.configs {
		if c.ID == ref {
			return c.ID, nil
		}
	}
	for _, c := range a.configs {
		if c.Name == ref {
			return c.ID, nil
		}
	}
	for _, c := range a.configs {
		if strings.EqualFold(c.Name, ref) {
			return c.ID, nil
		}
	}
	return "", fmt.Errorf("未找到服务器 %q", ref)
}

func (a *App) instance(id string) *Instance {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.instances[id]
}

func (a *App) saveLocked() {
	list := make([]ServerConfig, len(a.configs))
	copy(list, a.configs)
	_ = a.store.Save(list)
}

// ---------- 对外 API ----------

func (a *App) Info() AppInfo {
	return AppInfo{ZjuConnectPath: a.exePath, Version: "1.0.0", PortRangeStart: a.portNext}
}

func (a *App) ListServers() []View {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]View, 0, len(a.configs))
	for _, c := range a.configs {
		rt := RuntimeState{ID: c.ID, Phase: "stopped"}
		if inst := a.instances[c.ID]; inst != nil {
			rt = inst.State()
		}
		cc := c
		cc.Password = ""
		cc.TOTPSecret = ""
		out = append(out, View{Config: cc, Runtime: rt})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Config.Name < out[j].Config.Name })
	return out
}

func (a *App) AddServer(c ServerConfig) (ServerConfig, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Host) == "" {
		return c, fmt.Errorf("名称和服务器地址不能为空")
	}
	for _, x := range a.configs {
		if x.Name == c.Name {
			return c, fmt.Errorf("名称 %q 已存在", c.Name)
		}
	}
	if c.Port == 0 {
		c.Port = 443
	}
	if c.LoginDomain == "" {
		c.LoginDomain = "local"
	}
	if c.AuthType == "" {
		c.AuthType = "auth/psw"
	}
	if c.LoginMode == "" {
		c.LoginMode = "psw"
	}
	if c.LoginMode != "psw_totp" {
		c.TOTPSecret = ""
	}
	if c.SocksPort == 0 {
		c.SocksPort = a.nextPort()
	}
	if c.HTTPPort == 0 {
		c.HTTPPort = c.SocksPort + 1
	}
	c.ID = newID()
	c.Enabled = true
	a.configs = append(a.configs, c)
	a.instances[c.ID] = NewInstance(c, a.exePath, filepath.Join(a.dataDir, c.ID), a.notify)
	a.saveLocked()
	return c, nil
}

func (a *App) UpdateServer(c ServerConfig) error {
	var oldInst *Instance
	a.mu.Lock()
	found := false
	for idx := range a.configs {
		if a.configs[idx].ID != c.ID {
			continue
		}
		found = true
		old := a.configs[idx]
		if c.Password == "" {
			c.Password = old.Password
		}
		if c.TOTPSecret == "" {
			c.TOTPSecret = old.TOTPSecret
		}
		if c.LoginMode == "" {
			c.LoginMode = "psw"
		}
		if c.LoginMode != "psw_totp" {
			c.TOTPSecret = ""
		}
		a.configs[idx] = c
		if inst := a.instances[c.ID]; inst != nil {
			oldInst = inst
			a.instances[c.ID] = NewInstance(c, a.exePath, filepath.Join(a.dataDir, c.ID), a.notify)
		}
		a.saveLocked()
		break
	}
	a.mu.Unlock()
	if !found {
		return fmt.Errorf("未找到该服务器")
	}
	if oldInst != nil {
		oldInst.Stop()
	}
	return nil
}

func (a *App) DeleteServer(id string) error {
	a.mu.Lock()
	oldInst := a.instances[id]
	if oldInst != nil {
		delete(a.instances, id)
	}
	for idx := range a.configs {
		if a.configs[idx].ID == id {
			a.configs = append(a.configs[:idx], a.configs[idx+1:]...)
			a.saveLocked()
			break
		}
	}
	a.mu.Unlock()
	if oldInst != nil {
		oldInst.Stop()
	}
	return nil
}

func (a *App) Connect(id string) error {
	inst := a.instance(id)
	if inst == nil {
		return fmt.Errorf("实例不存在")
	}
	return inst.Start()
}

func (a *App) Disconnect(id string) {
	if inst := a.instance(id); inst != nil {
		inst.Stop()
	}
}

func (a *App) DisconnectAll() {
	a.mu.RLock()
	ids := make([]string, 0, len(a.instances))
	for id := range a.instances {
		ids = append(ids, id)
	}
	a.mu.RUnlock()
	for _, id := range ids {
		a.Disconnect(id)
	}
}

func (a *App) AnswerCode(id, code string) error {
	inst := a.instance(id)
	if inst == nil {
		return fmt.Errorf("实例不存在")
	}
	return inst.Answer(code)
}

// AnswerSMSCode 提交短信验证码。
// skipSecondaryAuth=true 表示勾选了「最近一段时间不再短信认证」，本次将跳过二次认证
// （后端会在验证码前加 '$' 后回写给 zju-connect）。
func (a *App) AnswerSMSCode(id, code string, skipSecondaryAuth bool) error {
	inst := a.instance(id)
	if inst == nil {
		return fmt.Errorf("实例不存在")
	}
	return inst.AnswerSMS(code, skipSecondaryAuth)
}

// GetCaptchaImage 返回该实例当前的图形验证码图片（base64 + 自然尺寸）。
func (a *App) GetCaptchaImage(id string) (CaptchaImage, error) {
	inst := a.instance(id)
	if inst == nil {
		return CaptchaImage{}, fmt.Errorf("实例不存在")
	}
	return inst.CaptchaImage()
}

// FetchAuthInfo 调用 zju-connect --auth-info 实时探测目标服务器可用的登录域/认证方式。
func (a *App) FetchAuthInfo(host string, port int) (AuthInfoResult, error) {
	host = strings.TrimSpace(host)
	// 容错：允许传入带协议/路径的完整地址，自动剥离成裸主机名
	lowHost := strings.ToLower(host)
	switch {
	case strings.HasPrefix(lowHost, "https://"):
		host = host[len("https://"):]
	case strings.HasPrefix(lowHost, "http://"):
		host = host[len("http://"):]
	}
	if i := strings.IndexAny(host, "/?#"); i >= 0 {
		host = host[:i]
	}
	// 允许主机名自带端口，如 host:443（拆分后作为 --server 的裸主机）
	if h, p, err := net.SplitHostPort(host); err == nil {
		host = h
		if port <= 0 {
			if n, e := strconv.Atoi(p); e == nil {
				port = n
			}
		}
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return AuthInfoResult{}, fmt.Errorf("请先填写服务器地址")
	}
	if port <= 0 {
		port = 443
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	args := []string{
		"--protocol", "atrust",
		"--server", host,
		"--port", strconv.Itoa(port),
		"--auth-info",
	}
	cmd := exec.CommandContext(ctx, a.exePath, args...)
	hideWindow(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return AuthInfoResult{}, fmt.Errorf("获取登录域超时，请检查服务器地址/端口与网络")
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return AuthInfoResult{}, fmt.Errorf("获取登录域失败: %s", msg)
	}

	out := strings.TrimSpace(stdout.String())
	var items []AuthInfoItem
	if e := json.Unmarshal([]byte(out), &items); e != nil {
		// 容错：只保留最后一个 JSON 数组
		if idx := strings.Index(out, "["); idx >= 0 {
			if e2 := json.Unmarshal([]byte(out[idx:]), &items); e2 == nil {
				e = nil
			}
		}
		if e != nil {
			if out == "" {
				return AuthInfoResult{}, fmt.Errorf("服务端未返回登录域信息")
			}
			return AuthInfoResult{}, fmt.Errorf("解析登录域信息失败: %v", e)
		}
	}

	res := AuthInfoResult{Items: items}
	seen := make(map[string]bool, len(items))
	for _, it := range items {
		d := strings.TrimSpace(it.LoginDomain)
		if d != "" && !seen[d] {
			seen[d] = true
			res.Domains = append(res.Domains, d)
		}
	}
	return res, nil
}

func (a *App) Logs(id string) []string {
	inst := a.instance(id)
	if inst == nil {
		return nil
	}
	return inst.Log()
}

func (a *App) State(id string) RuntimeState {
	inst := a.instance(id)
	if inst == nil {
		return RuntimeState{ID: id, Phase: "stopped"}
	}
	return inst.State()
}

// ClashConfig 生成 Clash 配置。
func (a *App) ClashConfig(withRules bool) string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var sb strings.Builder
	sb.WriteString("proxies:\n")
	names := []string{}
	for _, c := range a.configs {
		if !c.Enabled {
			continue
		}
		names = append(names, c.Name)
		sb.WriteString(fmt.Sprintf("  - name: %q\n    type: socks5\n    server: 127.0.0.1\n    port: %d\n    udp: true\n", c.Name, c.SocksPort))
	}
	if len(names) == 0 {
		sb.WriteString("  []\n")
	}
	sb.WriteString("\nproxy-groups:\n")
	sb.WriteString("  - name: ATRUST\n    type: select\n    proxies:\n")
	for _, n := range names {
		sb.WriteString(fmt.Sprintf("      - %q\n", n))
	}
	sb.WriteString("      - DIRECT\n")
	if withRules {
		sb.WriteString("\nrules:\n")
		for _, n := range names {
			sb.WriteString(fmt.Sprintf("  # 按需为 %s 添加 IP-CIDR 规则\n", n))
		}
		sb.WriteString("  - MATCH,DIRECT\n")
	}
	return sb.String()
}

func (a *App) nextPort() int {
	p := a.portNext
	a.portNext += 100
	return p
}

func newID() string {
	b := make([]byte, 8)
	_, _ = randRead(b)
	return fmt.Sprintf("%x", b)
}

func OpenDataDir(dir string) error {
	if runtime.GOOS == "windows" {
		return exec.Command("explorer", dir).Start()
	}
	return exec.Command("xdg-open", dir).Start()
}

var _ = strconv.Itoa
