package backend

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const captchaFileName = "captcha.png"

var (
	reIP           = regexp.MustCompile(`Received IP:\s*([0-9.]+)`)
	reNode         = regexp.MustCompile(`Best node in group .*?:\s*([0-9.]+:[0-9]+)`)
	reSocks        = regexp.MustCompile(`SOCKS5 server listening on\s+(\S+)`)
	reHTTP         = regexp.MustCompile(`HTTP server listening on\s+(\S+)`)
	reCaptchaSaved = regexp.MustCompile(`Graph check code saved to\s+(.+)`)

	// 资源/路由（zju-connect --debug-dump 时由 parseResource 打印）
	reAddCIDR    = regexp.MustCompile(`Add CIDR:\s*(\S+)\s*\([^)]*\), Port range:\s*(\d+)\s*~\s*(\d+),\s*\[([^\]]+)\]`)
	reAddIPRange = regexp.MustCompile(`Add IP range:\s*(\S+)\s*~\s*(\S+),\s*Port range:\s*(\d+)\s*~\s*(\d+),\s*\[([^\]]+)\]`)
	reAddIP      = regexp.MustCompile(`Add IP:\s*(\S+?), Port range:\s*(\d+)\s*~\s*(\d+),\s*\[([^\]]+)\]`)
	reAddDomain  = regexp.MustCompile(`Add domain:\s*(\S+?), Port range:\s*(\d+)\s*~\s*(\d+),\s*\[([^\]]+)\]`)
)

// Instance 管理一个 zju-connect 子进程。
type Instance struct {
	mu        sync.RWMutex
	cfg       ServerConfig
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	logBuf    []string
	state     RuntimeState
	startedAt time.Time
	exePath   string
	dataDir   string
	onChange  func(id string)

	// 图形验证码
	captchaPath string // 最近一次 "Graph check code saved to <path>" 的路径
	captchaSeq  int    // 当前验证码图片序号

	// 节点下发的路由表
	routes []RouteEntry

	// 断线自动重连
	stopping    bool        // 用户主动 Stop，抑制自动重连
	gen         uint64      // 进程代际，每次成功拉起 +1，用于作废迟到的 waitLoop
	reconnectID uint64      // 每次排队/取消 +1，用于作废旧计时器回调
	timer       *time.Timer // 待执行的重连计时器（nil 表示无）
	attempt     int         // 连续未成功的重连次数
	pid         int         // 最近一次子进程 PID（用于清理进程树/占用端口）
	everRunning bool        // 本次连接是否曾进入 running（仅对曾连通的实例重连）
}

func NewInstance(cfg ServerConfig, exePath, dataDir string, onChange func(string)) *Instance {
	return &Instance{
		cfg: cfg, exePath: exePath, dataDir: dataDir,
		onChange: onChange,
		state:    RuntimeState{ID: cfg.ID, Phase: "stopped"},
	}
}

func (i *Instance) Config() ServerConfig {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.cfg
}

func (i *Instance) State() RuntimeState {
	i.mu.RLock()
	defer i.mu.RUnlock()
	s := i.state
	if s.Phase == "running" && !i.startedAt.IsZero() {
		s.UptimeSec = int64(time.Since(i.startedAt).Seconds())
	}
	return s
}

func (i *Instance) Log() []string {
	i.mu.RLock()
	defer i.mu.RUnlock()
	out := make([]string, len(i.logBuf))
	copy(out, i.logBuf)
	return out
}

func (i *Instance) Running() bool {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.cmd != nil && i.cmd.Process != nil
}

func (i *Instance) setPhase(p, msg string) {
	i.mu.Lock()
	i.state.Phase = p
	if msg != "" {
		i.state.Message = msg
	}
	i.mu.Unlock()
	if i.onChange != nil {
		i.onChange(i.cfg.ID)
	}
}

func (i *Instance) appendLog(line string) {
	i.mu.Lock()
	i.logBuf = append(i.logBuf, line)
	if len(i.logBuf) > 2000 {
		i.logBuf = i.logBuf[len(i.logBuf)-2000:]
	}
	i.mu.Unlock()
}

// totp 生成 6 位 TOTP。
func totp(secret string, t time.Time) (string, error) {
	s := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	s = strings.TrimRight(s, "=")
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(s)
	if err != nil {
		return "", err
	}
	counter := uint64(t.Unix() / 30)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	h := hmac.New(sha1.New, key)
	h.Write(buf[:])
	sum := h.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[off])&0x7f)<<24 |
		uint32(sum[off+1])<<16 |
		uint32(sum[off+2])<<8 |
		uint32(sum[off+3])
	return fmt.Sprintf("%06d", code%1000000), nil
}

// Start 启动子进程（用户手动连接）。
func (i *Instance) Start() error {
	i.mu.Lock()
	if i.cmd != nil && i.cmd.Process != nil {
		i.mu.Unlock()
		return fmt.Errorf("已在运行")
	}
	// 手动连接：清除停止标志、重置退避、取消挂起的重连计时器
	i.stopping = false
	i.attempt = 0
	i.everRunning = false
	i.reconnectID++
	if i.timer != nil {
		i.timer.Stop()
		i.timer = nil
	}
	i.mu.Unlock()
	return i.startProcess()
}

// startProcess 构建参数并拉起子进程（供 Start 与自动重连复用）。
func (i *Instance) startProcess() error {
	cfg := i.Config()
	_ = os.MkdirAll(i.dataDir, 0o700)

	// 拉起子进程前先确保监听端口可用：清理上次遗留的 zju-connect（孤儿进程常占着端口），
	// 若被其它程序占用则返回明确错误，而不是让子进程直接 panic。
	if err := preparePorts(cfg); err != nil {
		return err
	}

	// 认证始终以「用户名+密码」为主认证，短信/OTP 作为零信任下发的第二因素
	authType := cfg.AuthType
	if authType == "" || authType == "auth/smsCheckCode" {
		authType = "auth/psw"
	}
	args := []string{
		"--protocol", "atrust",
		"--server", cfg.Host,
		"--port", fmt.Sprint(cfg.Port),
		"--login-domain", cfg.LoginDomain,
		"--auth-type", authType,
		"--socks-bind", fmt.Sprintf("127.0.0.1:%d", cfg.SocksPort),
		"--http-bind", fmt.Sprintf("127.0.0.1:%d", cfg.HTTPPort),
		"--client-data-file", filepath.Join(i.dataDir, "client_data.json"),
		"--graph-code-file", filepath.Join(i.dataDir, captchaFileName),
		"--debug-dump",
		"--tcp-tunnel-mode",
	}
	if cfg.KeepAliveURL != "" {
		args = append(args, "--keep-alive-url", cfg.KeepAliveURL)
	} else {
		args = append(args, "--disable-keep-alive")
	}
	args = append(args, "--username", cfg.Username, "--password", cfg.Password)
	if cfg.TOTPSecret != "" {
		// 提供 OTP 密钥时，zju-connect 会在需要 TOTP 时自动生成验证码
		args = append(args, "--totp-secret", cfg.TOTPSecret)
	}

	cmd := exec.Command(i.exePath, args...)
	cmd.Dir = i.dataDir
	hideWindow(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout

	if err := cmd.Start(); err != nil {
		return err
	}
	pid := cmd.Process.Pid
	// 加入本应用的 Windows Job：应用异常退出（崩溃/被强杀）时由系统回收子进程，
	// 避免 zju-connect 变成孤儿进程长期占用端口。失败不影响启动。
	_ = assignToJob(pid)

	i.mu.Lock()
	// 启动期间若已被 Stop，则丢弃刚拉起的进程，避免「连上又被拉起」
	if i.stopping {
		i.mu.Unlock()
		killTreeByPID(pid)
		return fmt.Errorf("已取消")
	}
	i.cmd = cmd
	i.stdin = stdin
	i.startedAt = time.Now()
	i.pid = pid
	i.gen++
	gen := i.gen
	i.routes = nil
	i.state = RuntimeState{ID: cfg.ID, Phase: "starting", Message: "正在登录…"}
	i.mu.Unlock()

	go i.readLoop(stdout)
	go i.waitLoop(cmd, gen)
	return nil
}

func (i *Instance) readLoop(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		i.appendLog(line)
		i.parseLine(line)
		if i.onChange != nil {
			i.onChange(i.cfg.ID)
		}
	}
}

func (i *Instance) parseLine(line string) {
	i.mu.Lock()
	defer i.mu.Unlock()

	switch {
	case strings.Contains(line, "VPN client started"):
		i.state.Phase = "running"
		i.state.Message = "已连接"
		i.everRunning = true
		i.attempt = 0 // 登录成功，重置退避计数
	case strings.Contains(line, "SOCKS5 server listening"):
		i.state.SocksOnline = true
	case strings.Contains(line, "HTTP server listening"):
		i.state.HTTPOnline = true
	case reCaptchaSaved.MatchString(line):
		if m := reCaptchaSaved.FindStringSubmatch(line); m != nil {
			i.captchaPath = strings.TrimSpace(m[1])
		}
		i.captchaSeq++
		i.state.Phase = "need_captcha"
		i.state.CaptchaSeq = i.captchaSeq
		i.state.Message = "需要输入图形验证码（点选）"
	case strings.Contains(strings.ToLower(line), "please enter the graph check code"):
		// 注意：zju-connect 用 log.Print 输出该提示（无换行），会与下一行日志粘连，
		// 例如 "Please enter the graph check code JSON: Perform POST /passport/v1/psw"。
		// 因此不能据此判定「出现了新验证码」，否则会把已提交、正在登录的状态误判回 need_captcha。
		// 仅在确实处于「等待输入验证码」之外的稳定态时作为兜底；序号自增一律以「Graph check code saved to」为准。
		if i.state.Phase != "need_captcha" && i.state.Phase != "starting" && i.state.Phase != "running" {
			i.state.Phase = "need_captcha"
			i.state.Message = "需要输入图形验证码（点选）"
		}
	case strings.Contains(strings.ToLower(line), "please enter the totp token") ||
		strings.Contains(strings.ToLower(line), "please enter the radius token"):
		i.state.Phase = "need_otp"
		i.state.Message = "需要输入动态验证码"
	case strings.Contains(strings.ToLower(line), "skip secondary authentication"):
		// zju-connect 在短信二次认证且服务端允许跳过时会打印：
		//   Tips: Add prefix '$' to sms code to skip secondary authentication
		// 这是「最近一段时间不再短信认证」选项可用的信号，进入 need_sms 并标记可用。
		// 该提示以换行结尾，是短信二次认证流程中最早可稳定识别的标志（后面的
		// "Please enter the SMS verification code:" 提示无换行，会与下一行日志粘连）。
		i.state.Phase = "need_sms"
		i.state.SmsSkipAvailable = true
		i.state.Message = "需要输入短信验证码（可勾选不再短信认证）"
	case strings.Contains(strings.ToLower(line), "sms verification code"):
		// 兜底：仅在没有更明确状态时进入 need_sms。短信提示无换行，提交后才会与
		// 后续日志拼成一行到达，此时 phase 已是 starting，不能把它误判回 need_sms。
		if i.state.Phase != "starting" && i.state.Phase != "running" {
			i.state.Phase = "need_sms"
			i.state.Message = "需要输入短信验证码"
		}
	}
	i.maybeParseRoute(line)
	if m := reIP.FindStringSubmatch(line); m != nil {
		i.state.VirtualIP = m[1]
	}
	if reNode.MatchString(line) {
		node := reNode.FindStringSubmatch(line)[1]
		i.state.Node = node
		i.state.Message = "已选节点 " + node
	}
	low := strings.ToLower(line)
	// 端口占用 / 子进程 panic：给出明确提示，并撤销先前「listening」造成的在线误判。
	if strings.Contains(low, "bind: only one usage") ||
		strings.Contains(low, "address already in use") ||
		strings.Contains(low, "listen failed") ||
		strings.HasPrefix(strings.TrimSpace(low), "panic:") {
		i.state.Phase = "failed"
		if strings.Contains(low, "bind: only one usage") || strings.Contains(low, "address already in use") || strings.Contains(low, "listen failed") {
			i.state.Message = "端口被占用（可能有上次未退出的 zju-connect 进程），请重试或稍候：" + strings.TrimSpace(line)
		} else {
			i.state.Message = strings.TrimSpace(line)
		}
		i.state.SocksOnline = false
		i.state.HTTPOnline = false
	}
	if strings.Contains(low, "login error") || strings.Contains(low, "vpn client setup error") {
		i.state.Phase = "failed"
		i.state.Message = line
	}
}

func (i *Instance) waitLoop(cmd *exec.Cmd, gen uint64) {
	err := cmd.Wait()

	i.mu.Lock()
	if gen != i.gen {
		// 过期：该进程已被 Stop 或新进程取代，不再改动任何状态
		i.mu.Unlock()
		return
	}
	pid := i.pid
	i.cmd = nil
	i.stdin = nil
	i.state.SocksOnline = false
	i.state.HTTPOnline = false
	stopping := i.stopping
	everRunning := i.everRunning
	if stopping {
		i.state.Phase = "stopped"
		i.state.Message = "已断开"
		i.mu.Unlock()
		if i.onChange != nil {
			i.onChange(i.cfg.ID)
		}
		return
	}
	// 非主动退出
	i.state.Phase = "failed"
	if err != nil && i.state.Message == "" {
		i.state.Message = err.Error()
	}
	autoReconnect := i.cfg.AutoReconnect
	i.mu.Unlock()
	if i.onChange != nil {
		i.onChange(i.cfg.ID)
	}

	// 先清扫旧进程树，避免孤儿进程占用端口导致重连 bind 失败
	killTreeByPID(pid)

	// 仅对「曾经连通过」的实例自动重连：登录阶段失败（密码/域错误）不重连，防止账号锁定
	if autoReconnect && everRunning {
		i.scheduleReconnect(gen)
	}
}

// backoffDelay 计算下次重连延迟：base, 2*base, 4*base ... 最大 300s。
func (i *Instance) backoffDelay() time.Duration {
	base := i.cfg.ReconnectDelaySec
	if base <= 0 {
		base = 10
	}
	d := time.Duration(base) * time.Second
	maxDelay := 300 * time.Second
	for n := 0; n < i.attempt; n++ {
		d *= 2
		if d >= maxDelay {
			return maxDelay
		}
	}
	if d > maxDelay {
		d = maxDelay
	}
	return d
}

// scheduleReconnect 安排一次延迟重连（可被 Stop 取消）。
func (i *Instance) scheduleReconnect(parentGen uint64) {
	i.mu.Lock()
	if i.stopping || parentGen != i.gen {
		i.mu.Unlock()
		return
	}
	max := i.cfg.MaxReconnectAttempts
	if max <= 0 {
		max = 10
	}
	if i.attempt >= max {
		i.state.Phase = "failed"
		i.state.Message = fmt.Sprintf("自动重连失败 %d 次，已停止", max)
		i.mu.Unlock()
		if i.onChange != nil {
			i.onChange(i.cfg.ID)
		}
		return
	}
	delay := i.backoffDelay()
	i.reconnectID++
	rid := i.reconnectID
	i.state.Phase = "reconnecting"
	i.state.Message = fmt.Sprintf("连接断开，%d 秒后重连（第 %d/%d 次）", int(delay/time.Second), i.attempt+1, max)
	i.timer = time.AfterFunc(delay, func() { i.doReconnect(parentGen, rid) })
	i.mu.Unlock()
	if i.onChange != nil {
		i.onChange(i.cfg.ID)
	}
}

// doReconnect 执行一次重连；rid/parentGen 用于作废过期回调。
func (i *Instance) doReconnect(parentGen uint64, rid uint64) {
	i.mu.Lock()
	if rid != i.reconnectID || i.stopping || parentGen != i.gen {
		i.mu.Unlock()
		return
	}
	i.timer = nil
	i.attempt++
	i.mu.Unlock()

	// 端口守卫（SOCKS+HTTP）统一在 startProcess 内处理，这里不再单独等待。

	i.mu.Lock()
	if i.stopping {
		i.mu.Unlock()
		return
	}
	i.mu.Unlock()

	if err := i.startProcess(); err != nil {
		i.mu.Lock()
		if i.gen == parentGen { // 期间未被替换
			i.state.Phase = "failed"
			i.state.Message = "重连启动失败: " + err.Error()
			gen := i.gen
			i.mu.Unlock()
			if i.onChange != nil {
				i.onChange(i.cfg.ID)
			}
			i.scheduleReconnect(gen)
			return
		}
		i.mu.Unlock()
	}
}

// CaptchaImage 读取当前验证码图片并返回 base64 + 自然尺寸。
func (i *Instance) CaptchaImage() (CaptchaImage, error) {
	i.mu.RLock()
	path := i.captchaPath
	seq := i.captchaSeq
	i.mu.RUnlock()
	if path == "" {
		path = filepath.Join(i.dataDir, captchaFileName)
	}

	var data []byte
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		data, err = os.ReadFile(path)
		if err == nil && len(data) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		return CaptchaImage{}, fmt.Errorf("读取验证码图片失败: %w", err)
	}
	if len(data) == 0 {
		return CaptchaImage{}, fmt.Errorf("验证码图片为空")
	}

	w, h := decodeImageSize(data)
	return CaptchaImage{
		Seq:    seq,
		Mime:   http.DetectContentType(data),
		Base64: base64.StdEncoding.EncodeToString(data),
		Width:  w,
		Height: h,
	}, nil
}

func decodeImageSize(data []byte) (int, int) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

// maybeParseRoute 解析 zju-connect --debug-dump 打印的资源/路由行（调用方需持有 i.mu）。
func (i *Instance) maybeParseRoute(line string) {
	if strings.Contains(line, "Parsing resource") {
		i.routes = nil
		return
	}
	if m := reAddCIDR.FindStringSubmatch(line); m != nil {
		i.addRoute(RouteEntry{Type: "cidr", Target: m[1], PortMin: atoiOr0(m[2]), PortMax: atoiOr0(m[3]), Protocol: m[4]})
		return
	}
	if m := reAddIPRange.FindStringSubmatch(line); m != nil {
		i.addRoute(RouteEntry{Type: "range", Target: m[1] + " ~ " + m[2], PortMin: atoiOr0(m[3]), PortMax: atoiOr0(m[4]), Protocol: m[5]})
		return
	}
	if m := reAddIP.FindStringSubmatch(line); m != nil {
		i.addRoute(RouteEntry{Type: "ip", Target: m[1], PortMin: atoiOr0(m[2]), PortMax: atoiOr0(m[3]), Protocol: m[4]})
		return
	}
	if m := reAddDomain.FindStringSubmatch(line); m != nil {
		i.addRoute(RouteEntry{Type: "domain", Target: m[1], PortMin: atoiOr0(m[2]), PortMax: atoiOr0(m[3]), Protocol: m[4]})
		return
	}
}

func (i *Instance) addRoute(e RouteEntry) {
	for _, r := range i.routes {
		if r.Type == e.Type && r.Target == e.Target && r.PortMin == e.PortMin && r.PortMax == e.PortMax && r.Protocol == e.Protocol {
			return
		}
	}
	i.routes = append(i.routes, e)
}

// Routes 返回该节点当前路由表的副本。
func (i *Instance) Routes() []RouteEntry {
	i.mu.RLock()
	defer i.mu.RUnlock()
	out := make([]RouteEntry, len(i.routes))
	copy(out, i.routes)
	return out
}

func atoiOr0(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// Answer 把验证码写回子进程。
func (i *Instance) Answer(text string) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.stdin == nil {
		return fmt.Errorf("进程未运行")
	}
	_, err := io.WriteString(i.stdin, text+"\n")
	if err == nil {
		i.state.Phase = "starting"
		i.state.Message = "已提交，等待结果…"
	}
	return err
}

// AnswerSMS 回写短信验证码。
// skipSecondaryAuth=true 表示勾选了「最近一段时间不再短信认证」，需要在验证码前
// 加 '$'（zju-connect 约定：带 '$' 前缀的验证码会以 skipSecondaryAuth=1 提交，
// 服务端据此在该账号/设备上免除一段时间的短信二次认证）。
func (i *Instance) AnswerSMS(code string, skipSecondaryAuth bool) error {
	code = strings.TrimSpace(code)
	if skipSecondaryAuth && !strings.HasPrefix(code, "$") {
		code = "$" + code
	}
	return i.Answer(code)
}

// Stop 优雅停止（用户主动断开，会取消自动重连）。
func (i *Instance) Stop() {
	i.mu.Lock()
	i.stopping = true
	i.everRunning = false
	i.attempt = 0
	i.reconnectID++ // 作废挂起的重连计时器回调
	if i.timer != nil {
		i.timer.Stop()
		i.timer = nil
	}
	cmd := i.cmd
	pid := i.pid
	i.gen++ // 作废当前进程的 waitLoop，避免其把状态改回 failed 或触发重连
	i.cmd = nil
	i.stdin = nil
	i.state.Phase = "stopped"
	i.state.Message = "已断开"
	i.state.SocksOnline = false
	i.state.HTTPOnline = false
	i.state.SmsSkipAvailable = false
	i.mu.Unlock()

	if pid > 0 {
		killTreeByPID(pid)
	}
	if cmd != nil && cmd.Process != nil {
		killTree(cmd)
	}
	if i.onChange != nil {
		i.onChange(i.cfg.ID)
	}
}

// killTreeByPID 按 PID 结束整棵进程树（Windows 用 taskkill /T）。
func killTreeByPID(pid int) {
	if pid <= 0 {
		return
	}
	if runtime.GOOS == "windows" {
		_ = exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(pid)).Run()
		return
	}
	killProcessGroup(pid)
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

// preparePorts 在拉起子进程前确保 SOCKS/HTTP 监听端口可用。
func preparePorts(cfg ServerConfig) error {
	if err := freePortFor(cfg.SocksPort, 2500*time.Millisecond); err != nil {
		return fmt.Errorf("SOCKS 端口 %d 无法使用：%w", cfg.SocksPort, err)
	}
	if cfg.HTTPPort > 0 && cfg.HTTPPort != cfg.SocksPort {
		if err := freePortFor(cfg.HTTPPort, 2500*time.Millisecond); err != nil {
			return fmt.Errorf("HTTP 端口 %d 无法使用：%w", cfg.HTTPPort, err)
		}
	}
	return nil
}

// freePortFor 确保 127.0.0.1:port 可用。
//   - 端口空闲：立即返回 nil；
//   - 被 zju-connect.exe 占用（通常是上次遗留的孤儿进程，端口为本实例独占）：结束其进程树后返回；
//   - 被其它程序占用：不擅自杀进程，返回 *portBusyError 让上层给出明确提示。
func freePortFor(port int, wait time.Duration) error {
	if port <= 0 {
		return nil
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if !probe(addr) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	pid, image := portOwner(port)
	if pid <= 0 {
		// 查不到占用者，交由子进程自行尝试（保持原有行为）
		return nil
	}
	if !strings.EqualFold(image, "zju-connect.exe") && !strings.EqualFold(image, "zju-connect") {
		return &portBusyError{Port: port, PID: pid, Image: image}
	}
	// 是本程序管理的 zju-connect（端口独占），结束整树后等待释放
	killTreeByPID(pid)
	stop := time.Now().Add(2 * time.Second)
	for time.Now().Before(stop) {
		if !probe(addr) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return &portBusyError{Port: port, PID: pid, Image: image}
}

// portBusyError 表示端口被非 zju-connect 程序占用。
type portBusyError struct {
	Port  int
	PID   int
	Image string
}

func (e *portBusyError) Error() string {
	if e.Image != "" {
		return fmt.Sprintf("端口 %d 已被其它程序占用（%s，PID %d），请更换端口或关闭该程序", e.Port, e.Image, e.PID)
	}
	return fmt.Sprintf("端口 %d 已被其它程序占用，请更换端口或关闭该程序", e.Port)
}

// portOwner 返回监听指定端口（TCP LISTENING）的进程 PID 与镜像名。
func portOwner(port int) (int, string) {
	if runtime.GOOS != "windows" {
		return 0, ""
	}
	out, err := exec.Command("netstat", "-ano", "-p", "tcp").Output()
	if err != nil {
		return 0, ""
	}
	needle := fmt.Sprintf(":%d", port)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		if !strings.HasSuffix(strings.TrimSpace(fields[1]), needle) {
			continue
		}
		if !strings.EqualFold(fields[len(fields)-2], "LISTENING") {
			continue
		}
		pid, err := strconv.Atoi(fields[len(fields)-1])
		if err != nil || pid <= 0 {
			continue
		}
		return pid, processImage(pid)
	}
	return 0, ""
}

// processImage 通过 tasklist 查询 PID 对应的镜像名（如 zju-connect.exe）。
func processImage(pid int) string {
	if runtime.GOOS != "windows" || pid <= 0 {
		return ""
	}
	out, err := exec.Command("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/FO", "CSV", "/NH").Output()
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(out))
	if line == "" || strings.HasPrefix(strings.ToLower(line), "info:") {
		return ""
	}
	// 形如 "zju-connect.exe","7764","RDP-Tcp#1","2","21,468 K"
	if strings.HasPrefix(line, "\"") {
		rest := line[1:]
		if j := strings.Index(rest, "\""); j >= 0 {
			return rest[:j]
		}
	}
	return ""
}

// probe 检查端口是否可连。
func probe(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 800*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func (i *Instance) ProbePorts() {
	cfg := i.Config()
	socks := probe(fmt.Sprintf("127.0.0.1:%d", cfg.SocksPort))
	httpO := probe(fmt.Sprintf("127.0.0.1:%d", cfg.HTTPPort))
	i.mu.Lock()
	i.state.SocksOnline = socks
	i.state.HTTPOnline = httpO
	i.mu.Unlock()
}

func hideWindow(cmd *exec.Cmd) {
	setSysProcAttr(cmd)
}

func killTree(cmd *exec.Cmd) {
	if runtime.GOOS == "windows" {
		killTreeWindows(cmd)
		return
	}
	if cmd != nil && cmd.Process != nil {
		killProcessGroup(cmd.Process.Pid)
		_ = cmd.Process.Kill()
	}
}
