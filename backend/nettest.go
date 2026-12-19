package backend

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// maxRawOutput 限制回传给前端的原始输出大小。
const maxRawOutput = 4000

// TestNetwork 是前端「测试」模块的统一入口：telnet / ping / curl。
// 当 req.ServerID 非空时，所有探测流量都经由该实例对外提供的 SOCKS5 代理发出
// （即“走哪个节点”），因此可以在隧道内测试内网目标。
func (a *App) TestNetwork(req TestRequest) (TestResult, error) {
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		return TestResult{}, fmt.Errorf("请选择测试类型")
	}

	res := TestResult{Server: "直连（不走拨号节点）"}
	var socksAddr, viaNode string
	if strings.TrimSpace(req.ServerID) != "" {
		inst := a.instance(req.ServerID)
		if inst == nil {
			return TestResult{}, fmt.Errorf("实例不存在")
		}
		st := inst.State()
		cfg := inst.Config()
		socksAddr = fmt.Sprintf("127.0.0.1:%d", cfg.SocksPort)
		viaNode = st.Node
		res.Server = cfg.Name
	}
	res.ViaHost = socksAddr
	res.ViaNode = viaNode

	timeout := req.Timeout
	if timeout <= 0 {
		if kind == "ping" {
			timeout = 5
		} else {
			timeout = 10
		}
	}
	deadline := time.Duration(timeout) * time.Second
	start := time.Now()

	switch kind {
	case "telnet":
		a.testTelnet(&res, req, socksAddr, deadline)
	case "ping":
		a.testPing(&res, req, socksAddr, deadline)
	case "curl":
		a.testCurl(&res, req, socksAddr, deadline)
	default:
		return TestResult{}, fmt.Errorf("未知测试类型: %s", req.Kind)
	}
	res.ElapsedMs = time.Since(start).Milliseconds()
	if len(res.Raw) > maxRawOutput {
		res.Raw = res.Raw[:maxRawOutput] + "\n…（已截断）"
	}
	return res, nil
}

// ---------- telnet：TCP 连接建立测试 ----------

func (a *App) testTelnet(res *TestResult, req TestRequest, socksAddr string, deadline time.Duration) {
	host, port, err := normalizeHostPort(req.Target, req.Port, 0)
	if err != nil {
		res.Detail = err.Error()
		res.Steps = append(res.Steps, "解析目标失败: "+err.Error())
		return
	}
	res.Target = net.JoinHostPort(host, strconv.Itoa(port))
	via := "直连"
	if socksAddr != "" {
		via = "SOCKS5 " + socksAddr
	}
	res.Steps = append(res.Steps, fmt.Sprintf("拨号 %s → %s", via, res.Target))
	t0 := time.Now()
	conn, err := dialTCP(net.JoinHostPort(host, strconv.Itoa(port)), socksAddr, deadline)
	d := time.Since(t0)
	if err != nil {
		res.Detail = fmt.Sprintf("连接失败：%v（耗时 %dms）", err, d.Milliseconds())
		res.Steps = append(res.Steps, res.Detail)
		return
	}
	local := conn.LocalAddr().String()
	_ = conn.Close()
	res.Success = true
	res.Detail = fmt.Sprintf("TCP 连接成功，耗时 %dms", d.Milliseconds())
	res.Steps = append(res.Steps,
		fmt.Sprintf("TCP 握手完成，本地地址 %s", local),
		fmt.Sprintf("耗时 %dms", d.Milliseconds()),
	)
}

// ---------- ping：IP 层可达性探测 ----------

// testPing：TCP 隧道模式下 ICMP 无法走隧道，因此用 TCP 探测来近似判断目标可达。
func (a *App) testPing(res *TestResult, req TestRequest, socksAddr string, deadline time.Duration) {
	host, port, err := normalizeHostPort(req.Target, req.Port, 443)
	if err != nil {
		res.Detail = err.Error()
		res.Steps = append(res.Steps, "解析目标失败: "+err.Error())
		return
	}
	portGiven := req.Port > 0 || strings.Count(req.Target, ":") > 0 || strings.Contains(req.Target, "://")
	res.Target = host
	via := "直连"
	if socksAddr != "" {
		via = "SOCKS5 " + socksAddr
	}
	if !portGiven && socksAddr != "" {
		res.Steps = append(res.Steps, "说明：TCP 隧道（--tcp-tunnel-mode）不转发 ICMP/UDP，Ping 以 TCP 探测近似实现。")
	}

	// 多端口探测：先试指定/默认端口，再试常见的 80/443，任一成功即视为可达。
	probePorts := []int{port}
	if !portGiven {
		for _, p := range []int{80, 443, 22} {
			if p != port {
				probePorts = append(probePorts, p)
			}
		}
	}

	res.Steps = append(res.Steps, fmt.Sprintf("经 %s 探测 %s", via, host))
	var lastErr error
	var fastest time.Duration = -1
	openPort := 0
	for _, p := range probePorts {
		addr := net.JoinHostPort(host, strconv.Itoa(p))
		t0 := time.Now()
		conn, err := dialTCP(addr, socksAddr, deadline)
		d := time.Since(t0)
		if err == nil {
			_ = conn.Close()
			openPort = p
			fastest = d
			res.Steps = append(res.Steps, fmt.Sprintf("tcp/%d → 通（%dms）", p, d.Milliseconds()))
			break
		}
		lastErr = err
		res.Steps = append(res.Steps, fmt.Sprintf("tcp/%d → 不通（%v）", p, err))
	}
	if openPort > 0 {
		res.Success = true
		res.Detail = fmt.Sprintf("可达：tcp/%d 连通，往返 %dms", openPort, fastest.Milliseconds())
	} else {
		res.Detail = "不可达"
		if lastErr != nil {
			res.Detail = "不可达：" + lastErr.Error()
		}
	}
}

// ---------- curl：HTTP(S) 请求测试 ----------

func (a *App) testCurl(res *TestResult, req TestRequest, socksAddr string, deadline time.Duration) {
	target := strings.TrimSpace(req.Target)
	if target == "" {
		res.Detail = "请填写目标地址"
		res.Steps = append(res.Steps, "目标为空")
		return
	}
	if !strings.Contains(target, "://") {
		if req.Port > 0 {
			target = fmt.Sprintf("https://%s:%d/", target, req.Port)
		} else {
			target = "https://" + target + "/"
		}
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		res.Detail = "目标地址格式不正确: " + target
		res.Steps = append(res.Steps, res.Detail)
		return
	}
	res.Target = target

	via := "直连"
	if socksAddr != "" {
		via = "SOCKS5 " + socksAddr
	}
	res.Steps = append(res.Steps, fmt.Sprintf("经 %s 请求 %s", via, target))

	dialer := &net.Dialer{Timeout: deadline}
	var socksDial func(ctx context.Context, network, addr string) (net.Conn, error)
	if socksAddr != "" {
		socksDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialTCP(addr, socksAddr, deadline)
		}
	} else {
		socksDial = dialer.DialContext
	}

	transport := &http.Transport{
		Proxy:                  nil,
		DialContext:            socksDial,
		TLSClientConfig:        &tls.Config{InsecureSkipVerify: req.Insecure},
		TLSHandshakeTimeout:    deadline,
		ResponseHeaderTimeout:  deadline,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 64 * 1024,
	}
	client := &http.Client{Transport: transport, Timeout: deadline}

	var tlsMs, firstByteMs int64 = -1, -1
	t0 := time.Now()
	trace := &httptrace.ClientTrace{
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if err == nil {
				tlsMs = time.Since(t0).Milliseconds()
			}
		},
		GotFirstResponseByte: func() {
			firstByteMs = time.Since(t0).Milliseconds()
		},
	}
	httpReq, _ := http.NewRequestWithContext(httptrace.WithClientTrace(context.Background(), trace), http.MethodGet, target, nil)
	httpReq.Header.Set("User-Agent", "atrust-manager/1.0 (+nettest)")
	httpReq.Header.Set("Accept", "*/*")

	resp, err := client.Do(httpReq)
	total := time.Since(t0)
	if err != nil {
		res.Detail = fmt.Sprintf("请求失败：%v（耗时 %dms）", err, total.Milliseconds())
		res.Steps = append(res.Steps, res.Detail)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))

	res.Success = resp.StatusCode >= 200 && resp.StatusCode < 400
	res.Detail = fmt.Sprintf("HTTP %d %s，耗时 %dms", resp.StatusCode, http.StatusText(resp.StatusCode), total.Milliseconds())
	if tlsMs >= 0 {
		res.Steps = append(res.Steps, fmt.Sprintf("TLS 握手完成（%dms）", tlsMs))
	}
	if firstByteMs >= 0 {
		res.Steps = append(res.Steps, fmt.Sprintf("首字节约 %dms", firstByteMs))
	}
	res.Steps = append(res.Steps,
		fmt.Sprintf("状态码 %d %s", resp.StatusCode, http.StatusText(resp.StatusCode)),
		fmt.Sprintf("总耗时 %dms", total.Milliseconds()),
	)
	var sb strings.Builder
	fmt.Fprintf(&sb, "HTTP/1.1 %d %s\n", resp.StatusCode, http.StatusText(resp.StatusCode))
	for _, k := range []string{"Content-Type", "Content-Length", "Server"} {
		if v := resp.Header.Get(k); v != "" {
			fmt.Fprintf(&sb, "%s: %s\n", k, v)
		}
	}
	if len(body) > 0 {
		snippet := string(body)
		if len(snippet) > 800 {
			snippet = snippet[:800] + "…"
		}
		sb.WriteString("\n" + strings.TrimSpace(snippet))
	}
	res.Raw = sb.String()
}

// ---------- 工具函数 ----------

// normalizeHostPort 把目标解析成 host/port。defPort 在未给出端口时使用。
func normalizeHostPort(target string, port int, defPort int) (string, int, error) {
	t := strings.TrimSpace(target)
	if t == "" {
		return "", 0, errors.New("请填写目标地址")
	}
	if strings.Contains(t, "://") {
		u, err := url.Parse(t)
		if err != nil || u.Hostname() == "" {
			return "", 0, fmt.Errorf("目标地址格式不正确: %s", t)
		}
		p := port
		if p <= 0 {
			if ps := u.Port(); ps != "" {
				p, _ = strconv.Atoi(ps)
			}
		}
		if p <= 0 {
			if u.Scheme == "https" || u.Scheme == "wss" {
				p = 443
			} else {
				p = 80
			}
		}
		return u.Hostname(), p, nil
	}
	host, p, err := net.SplitHostPort(t)
	if err == nil {
		pp, _ := strconv.Atoi(p)
		if port > 0 {
			pp = port
		}
		return host, pp, nil
	}
	// 没有端口
	if port > 0 {
		return t, port, nil
	}
	if defPort <= 0 {
		return "", 0, fmt.Errorf("请为 %s 指定端口（host:port）", t)
	}
	// IPv6 字面量
	if strings.Contains(t, ":") && !strings.Contains(t, "]") {
		return t, defPort, nil
	}
	return t, defPort, nil
}

// dialTCP 建立到 target 的 TCP 连接；socksAddr 非空时经由该 SOCKS5 代理（无认证/用户名password）。
func dialTCP(target, socksAddr string, timeout time.Duration) (net.Conn, error) {
	if socksAddr == "" {
		return net.DialTimeout("tcp", target, timeout)
	}
	return dialViaSOCKS5(socksAddr, target, timeout)
}

// dialViaSOCKS5 手写一个最小的 SOCKS5 CONNECT 客户端（仅 TCP，域名远端解析），
// 用于“经节点测试内网目标”。兼容 zju-connect 提供的标准 SOCKS5。
func dialViaSOCKS5(proxyAddr, target string, timeout time.Duration) (net.Conn, error) {
	conn, err := net.DialTimeout("tcp", proxyAddr, timeout)
	if err != nil {
		return nil, fmt.Errorf("无法连接代理 %s: %w", proxyAddr, err)
	}
	if timeout > 0 {
		_ = conn.SetDeadline(time.Now().Add(timeout))
	}

	// 1) 握手：无认证
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	sel := make([]byte, 2)
	if _, err := io.ReadFull(conn, sel); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("SOCKS5 握手失败: %w", err)
	}
	if sel[0] != 0x05 || sel[1] != 0x00 {
		_ = conn.Close()
		return nil, fmt.Errorf("SOCKS5 代理拒绝无认证方式: %v", sel)
	}

	host, portStr, err := net.SplitHostPort(target)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("目标地址无效 %s: %w", target, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("目标端口无效 %s: %w", portStr, err)
	}

	// 2) CONNECT 请求：域名交给代理远端解析（等价 socks5h）
	req := []byte{0x05, 0x01, 0x00}
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			req = append(req, 0x01)
			req = append(req, v4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else if len(host) <= 255 {
		req = append(req, 0x03, byte(len(host)))
		req = append(req, []byte(host)...)
	} else {
		_ = conn.Close()
		return nil, errors.New("域名过长")
	}
	pb := make([]byte, 2)
	binary.BigEndian.PutUint16(pb, uint16(port))
	req = append(req, pb...)
	if _, err := conn.Write(req); err != nil {
		_ = conn.Close()
		return nil, err
	}

	// 3) 读取应答
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("SOCKS5 应答失败: %w", err)
	}
	if hdr[0] != 0x05 {
		_ = conn.Close()
		return nil, fmt.Errorf("SOCKS5 版本错误: %d", hdr[0])
	}
	if hdr[1] != 0x00 {
		_ = conn.Close()
		return nil, fmt.Errorf("SOCKS5 连接被拒绝: %s", socksReplyText(hdr[1]))
	}
	var addrLen int
	switch hdr[3] {
	case 0x01:
		addrLen = 4
	case 0x04:
		addrLen = 16
	case 0x03:
		l := make([]byte, 1)
		if _, err := io.ReadFull(conn, l); err != nil {
			_ = conn.Close()
			return nil, err
		}
		addrLen = int(l[0])
	default:
		_ = conn.Close()
		return nil, fmt.Errorf("SOCKS5 未知地址类型: %d", hdr[3])
	}
	if _, err := io.ReadFull(conn, make([]byte, addrLen+2)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

func socksReplyText(code byte) string {
	switch code {
	case 0x01:
		return "一般性失败"
	case 0x02:
		return "规则不允许"
	case 0x03:
		return "网络不可达"
	case 0x04:
		return "主机不可达"
	case 0x05:
		return "连接被拒绝"
	case 0x06:
		return "TTL 过期"
	case 0x07:
		return "不支持的命令"
	case 0x08:
		return "不支持的地址类型"
	default:
		return fmt.Sprintf("错误码 0x%02x", code)
	}
}

// 确保 bytes 被使用（部分构建标签下可能未直接引用）。
var _ = bytes.MinRead
