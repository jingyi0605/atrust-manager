package backend

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// ResourceItem 是「工作台」里展示的一项资源（由某个已拨号节点下发）。
type ResourceItem struct {
	ID       string `json:"id"`       // 稳定唯一标识
	NodeID   string `json:"nodeId"`   // 所属节点（实例）ID
	NodeName string `json:"nodeName"` // 所属节点名称
	Kind     string `json:"kind"`     // domain | ip | cidr | range
	Target   string `json:"target"`   // 原始目标：域名 / IP / CIDR / a ~ b
	Host     string `json:"host"`     // 可用于访问的主机（域名或 IP；网段为空）
	Protocol string `json:"protocol"` // tcp | udp | all
	PortMin  int    `json:"portMin"`  // 端口下限
	PortMax  int    `json:"portMax"`  // 端口上限
	Scheme   string `json:"scheme"`   // http | https（可打开时）
	URL      string `json:"url"`      // 浏览器可打开的地址（不可打开时为空）
	Openable bool   `json:"openable"` // 是否可在浏览器中打开
	Note     string `json:"note"`     // 不可打开的原因说明
}

// WorkbenchNode 是工作台里的一个「已拨号」节点摘要。
type WorkbenchNode struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Host          string `json:"host"`
	Phase         string `json:"phase"`
	VirtualIP     string `json:"virtualIp"`
	ResourceCount int    `json:"resourceCount"`
	OpenableCount int    `json:"openableCount"`
}

// WorkbenchView 是工作台聚合数据。
type WorkbenchView struct {
	Nodes           []WorkbenchNode `json:"nodes"`           // 仅包含已拨号（running）的节点
	Resources       []ResourceItem  `json:"resources"`       // 所有已拨号节点下发的资源
	ConnectingCount int             `json:"connectingCount"` // 正在连接/验证中的节点数
	ConfiguredCount int             `json:"configuredCount"` // 已配置节点总数
	GeneratedAt     int64           `json:"generatedAt"`
}

var webPorts = map[int]bool{
	80: true, 443: true, 3000: true, 5000: true, 8000: true, 8080: true,
	8088: true, 8443: true, 8888: true, 9000: true, 9090: true, 9443: true,
	10080: true, 10443: true,
}

// nonWebPorts 是明显不适合浏览器打开的常见服务端口。
var nonWebPorts = map[int]bool{
	21: true, 22: true, 23: true, 25: true, 53: true, 110: true, 143: true,
	389: true, 445: true, 465: true, 587: true, 993: true, 995: true,
	1433: true, 1521: true, 2049: true, 3306: true, 3389: true, 5432: true,
	5900: true, 6379: true, 9200: true, 11211: true, 27017: true,
}

// Workbench 汇总所有已拨号节点（phase == running）下发的资源，供工作台展示。
func (a *App) Workbench() WorkbenchView {
	a.mu.RLock()
	type nodeTmp struct {
		cfg  ServerConfig
		inst *Instance
	}
	nodes := make([]nodeTmp, 0, len(a.configs))
	configured := len(a.configs)
	for _, c := range a.configs {
		nodes = append(nodes, nodeTmp{cfg: c, inst: a.instances[c.ID]})
	}
	a.mu.RUnlock()

	out := WorkbenchView{Nodes: []WorkbenchNode{}, Resources: []ResourceItem{}, ConfiguredCount: configured}
	for _, n := range nodes {
		if n.inst == nil {
			continue
		}
		st := n.inst.State()
		if st.Phase != "running" {
			if st.Phase == "starting" || st.Phase == "need_captcha" || st.Phase == "need_sms" || st.Phase == "need_otp" || st.Phase == "reconnecting" {
				out.ConnectingCount++
			}
			continue
		}
		node := WorkbenchNode{ID: n.cfg.ID, Name: n.cfg.Name, Host: n.cfg.Host, Phase: st.Phase, VirtualIP: st.VirtualIP}
		for _, r := range n.inst.Routes() {
			item := makeResourceItem(n.cfg.ID, n.cfg.Name, r)
			if item.Openable {
				node.OpenableCount++
			}
			node.ResourceCount++
			out.Resources = append(out.Resources, item)
		}
		out.Nodes = append(out.Nodes, node)
	}

	sort.SliceStable(out.Nodes, func(i, j int) bool { return out.Nodes[i].Name < out.Nodes[j].Name })
	sort.SliceStable(out.Resources, func(i, j int) bool {
		x, y := out.Resources[i], out.Resources[j]
		if x.Openable != y.Openable {
			return x.Openable
		}
		if x.NodeName != y.NodeName {
			return x.NodeName < y.NodeName
		}
		if resourceKindOrder(x.Kind) != resourceKindOrder(y.Kind) {
			return resourceKindOrder(x.Kind) < resourceKindOrder(y.Kind)
		}
		if x.Target != y.Target {
			return x.Target < y.Target
		}
		return x.PortMin < y.PortMin
	})
	return out
}

func resourceKindOrder(kind string) int {
	switch kind {
	case "domain":
		return 0
	case "ip":
		return 1
	case "cidr":
		return 2
	case "range":
		return 3
	}
	return 9
}

func makeResourceItem(nodeID, nodeName string, r RouteEntry) ResourceItem {
	host := strings.TrimSpace(r.Target)
	scheme, _, u, openable, note := buildResourceURL(r.Type, r.Target, r.PortMin, r.PortMax)
	if r.Type == "domain" || r.Type == "ip" {
		host = stripHostDecorations(r.Target)
	} else {
		host = ""
	}
	return ResourceItem{
		ID:       fmt.Sprintf("%s|%s|%s|%d-%d|%s", nodeID, r.Type, r.Target, r.PortMin, r.PortMax, r.Protocol),
		NodeID:   nodeID,
		NodeName: nodeName,
		Kind:     r.Type,
		Target:   r.Target,
		Host:     host,
		Protocol: r.Protocol,
		PortMin:  r.PortMin,
		PortMax:  r.PortMax,
		Scheme:   scheme,
		URL:      u,
		Openable: openable,
		Note:     note,
	}
}

func stripHostDecorations(target string) string {
	h := strings.TrimSpace(target)
	h = strings.TrimPrefix(h, "*.")
	h = strings.TrimPrefix(h, ".")
	h = strings.TrimSuffix(h, ".")
	return h
}

// buildResourceURL 依据资源类型与端口范围推导可打开的浏览器地址。
func buildResourceURL(kind, target string, portMin, portMax int) (scheme string, port int, rawURL string, openable bool, note string) {
	switch kind {
	case "domain", "ip":
		// handled below
	default:
		return "", 0, "", false, "网段资源，包含多个地址，无法直接在浏览器打开"
	}
	host := stripHostDecorations(target)
	if host == "" {
		return "", 0, "", false, "无效地址"
	}

	p, ok := pickWebPort(portMin, portMax)
	if !ok {
		if kind == "domain" {
			return "", 0, "", false, fmt.Sprintf("端口 %s 非 Web 服务，建议使用专用客户端访问", portRangeLabel(portMin, portMax))
		}
		return "", 0, "", false, fmt.Sprintf("端口 %s 非 Web 服务，建议使用专用客户端访问", portRangeLabel(portMin, portMax))
	}
	useTLS := p == 443 || p == 8443 || p == 9443 || p == 10443
	if useTLS {
		scheme = "https"
	} else {
		scheme = "http"
	}
	port = p
	rawURL = scheme + "://" + host
	if p != 80 && p != 443 {
		rawURL += ":" + strconv.Itoa(p)
	}
	return scheme, port, rawURL, true, ""
}

// pickWebPort 在端口范围内挑选一个适合浏览器访问的端口。
func pickWebPort(portMin, portMax int) (int, bool) {
	// 常见 Web 端口，按优先级排列（优先 https）
	preferred := []int{443, 80, 8443, 9443, 8080, 8000, 3000, 5000, 8888, 9000, 9090, 8088, 10080, 10443}
	for _, p := range preferred {
		if portMin <= p && p <= portMax {
			return p, true
		}
	}
	// 单一高位端口，且不属于明显的非 Web 服务端口时，按 HTTP 处理
	if portMin == portMax && portMin >= 1024 && !nonWebPorts[portMin] {
		return portMin, true
	}
	return 0, false
}

func portRangeLabel(portMin, portMax int) string {
	if portMin == portMax {
		return strconv.Itoa(portMin)
	}
	return fmt.Sprintf("%d-%d", portMin, portMax)
}

// OpenResource 用浏览器打开一项资源。useProxy 为 true 时，会为浏览器指定该节点的
// HTTP 代理（127.0.0.1:<httpPort>），从而让流量真正经过零信任隧道。
func (a *App) OpenResource(rawURL, serverID string, useProxy bool) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("无效的资源地址")
	}

	proxy := ""
	if useProxy {
		if strings.TrimSpace(serverID) == "" {
			return fmt.Errorf("缺少节点信息，无法经代理打开")
		}
		inst := a.instance(serverID)
		if inst == nil {
			return fmt.Errorf("节点不存在")
		}
		st := inst.State()
		if st.Phase != "running" {
			return fmt.Errorf("节点「%s」未连接，无法经代理打开", inst.Config().Name)
		}
		port := inst.Config().HTTPPort
		if port <= 0 {
			return fmt.Errorf("节点「%s」未提供 HTTP 代理端口", inst.Config().Name)
		}
		proxy = fmt.Sprintf("http://127.0.0.1:%d", port)
	}

	return a.launchBrowser(rawURL, proxy)
}

// findChromiumBrowser 查找可用的 Chromium 内核浏览器（支持 --proxy-server）。
func findChromiumBrowser() string {
	var candidates []string
	if runtime.GOOS == "windows" {
		candidates = []string{
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files\BraveSoftware\Brave-Browser\Application\brave.exe`,
			`C:\Program Files (x86)\BraveSoftware\Brave-Browser\Application\brave.exe`,
		}
	} else {
		candidates = []string{
			"/usr/lib/chromium/chromium",
			"/usr/bin/chromium",
			"/usr/bin/chromium-browser",
			"/usr/bin/google-chrome",
			"/usr/bin/google-chrome-stable",
			"/usr/bin/brave-browser",
		}
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	// 兜底：从 PATH 中查找
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "msedge", "chrome", "brave"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// launchBrowser 打开浏览器。proxy 非空时，使用独立用户目录的 Chromium 实例并指定代理。
func (a *App) launchBrowser(rawURL, proxy string) error {
	if proxy != "" {
		exe := findChromiumBrowser()
		if exe == "" {
			return fmt.Errorf("未找到 Edge / Chrome / Chromium 浏览器，无法经节点代理打开；可关闭「经节点代理打开」后重试")
		}
		profileDir := filepath.Join(os.TempDir(), "atrust-manager-browser")
		_ = os.MkdirAll(profileDir, 0o700)
		args := []string{
			"--proxy-server=" + proxy,
			"--user-data-dir=" + profileDir,
			"--no-first-run",
			"--no-default-browser-check",
			"--new-window",
		}
		if runtime.GOOS == "linux" {
			args = append(args, "--no-sandbox", "--disable-dev-shm-usage", "--test-type")
		}
		args = append(args, rawURL)
		cmd := exec.Command(exe, args...)
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("启动浏览器失败：%w", err)
		}
		return nil
	}

	// 直接打开：优先用 Wails 运行时交给系统默认浏览器
	if a != nil && openBrowserRuntime(a.ctx, rawURL) {
		return nil
	}
	switch runtime.GOOS {
	case "windows":
		if err := exec.Command("cmd", "/c", "start", "", rawURL).Start(); err != nil {
			return fmt.Errorf("打开浏览器失败：%w", err)
		}
		return nil
	case "darwin":
		return exec.Command("open", rawURL).Start()
	default:
		if exe := findChromiumBrowser(); exe != "" {
			args := []string{"--no-sandbox", "--disable-dev-shm-usage", "--test-type", "--no-first-run", "--no-default-browser-check", rawURL}
			if err := exec.Command(exe, args...).Start(); err == nil {
				return nil
			}
		}
		return exec.Command("xdg-open", rawURL).Start()
	}
}
