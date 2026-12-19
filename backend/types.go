package backend

// ServerConfig 是用户配置的 aTrust 服务器。
type ServerConfig struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	LoginDomain  string `json:"loginDomain"`
	AuthType     string `json:"authType"`  // 传给 zju-connect 的认证类型（密码登录）
	LoginMode    string `json:"loginMode"` // psw | psw_totp | psw_sms（仅本 UI 使用，决定准备哪种第二因素）
	Username     string `json:"username"`
	Password     string `json:"password"`
	TOTPSecret   string `json:"totpSecret"`
	Phone        string `json:"phone"`
	SocksPort    int    `json:"socksPort"`
	HTTPPort     int    `json:"httpPort"`
	AutoConnect  bool   `json:"autoConnect"`
	KeepAliveURL string `json:"keepAliveUrl"`
	Enabled      bool   `json:"enabled"`

	// 断线自动重连
	AutoReconnect        bool `json:"autoReconnect"`
	ReconnectDelaySec    int  `json:"reconnectDelaySec"`    // 0 视为默认 10
	MaxReconnectAttempts int  `json:"maxReconnectAttempts"` // 0 视为默认 10
}

// RuntimeState 是运行时状态（不持久化）。
type RuntimeState struct {
	ID          string   `json:"id"`
	Phase       string   `json:"phase"` // stopped|starting|need_captcha|need_sms|need_otp|running|failed|reconnecting
	Message     string   `json:"message"`
	VirtualIP   string   `json:"virtualIp"`
	SocksOnline bool     `json:"socksOnline"`
	HTTPOnline  bool     `json:"httpOnline"`
	Routes      []string `json:"routes"`
	UptimeSec   int64    `json:"uptimeSec"`
	CaptchaSeq  int      `json:"captchaSeq"` // 验证码图片序号，每次出现新图 +1（供前端判断是否刷新）
	Node        string   `json:"node"`       // 当前拨通的节点（Best node in group ...: host:port）

	// SmsSkipAvailable 表示当前这次短信二次认证是否提供「最近一段时间不再短信认证」选项。
	// zju-connect 在短信二次认证时会输出
	// "Tips: Add prefix '$' to sms code to skip secondary authentication"，
	// 据此判断该选项可用；提交时在验证码前加 '$' 即表示跳过二次认证。
	SmsSkipAvailable bool `json:"smsSkipAvailable"`
}

// TestResult 是一次网络测试（telnet/ping/curl）的结果。
type TestResult struct {
	Target    string   `json:"target"`    // 归一化后的目标地址（host 或 host:port）
	Success   bool     `json:"success"`   // 测试是否成功
	ElapsedMs int64    `json:"elapsedMs"` // 总耗时（毫秒）
	Detail    string   `json:"detail"`    // 人类可读的简要结果
	Raw       string   `json:"raw"`       // 原始输出（可能被截断）
	ViaHost   string   `json:"viaHost"`   // 实际使用的 SOCKS5 上游（实例 socks 监听地址，空=直连）
	ViaNode   string   `json:"viaNode"`   // 该实例当前拨通的节点
	Server    string   `json:"server"`    // 实例名称（便于展示）
	Steps     []string `json:"steps"`     // 详细过程（每一步的中文说明）
}

// TestRequest 描述一次网络测试请求。
type TestRequest struct {
	Kind     string `json:"kind"`     // telnet | ping | curl
	Target   string `json:"target"`   // host / host:port / URL
	ServerID string `json:"serverId"` // 走哪个实例的 SOCKS5（空=直连，不走拨号节点）
	Port     int    `json:"port"`     // 目标端口（telnet 必填；ping/curl 可选）
	Timeout  int    `json:"timeout"`  // 超时秒数（0=默认）
	Insecure bool   `json:"insecure"` // curl 是否跳过 TLS 证书校验
}

// View 是给前端的聚合视图。
type View struct {
	Config  ServerConfig `json:"config"`
	Runtime RuntimeState `json:"runtime"`
}

// AppInfo 全局信息。
type AppInfo struct {
	ZjuConnectPath string `json:"zjuConnectPath"`
	Version        string `json:"version"`
	PortRangeStart int    `json:"portRangeStart"`
}

// CaptchaImage 是返回给前端的图形验证码图片。
type CaptchaImage struct {
	Seq    int    `json:"seq"`    // 图片序号，每次出现新图 +1
	Mime   string `json:"mime"`   // image/png、image/jpeg 等
	Base64 string `json:"base64"` // 原始图片字节的 base64
	Width  int    `json:"width"`  // 自然宽度（像素）
	Height int    `json:"height"` // 自然高度（像素）
}

// AuthInfoItem 是服务端返回的一种认证方式（来自 zju-connect --auth-info）。
type AuthInfoItem struct {
	LoginDomain string `json:"loginDomain"`
	AuthType    string `json:"authType"`
	AuthName    string `json:"authName"`
	LoginURL    string `json:"loginUrl"`
}

// AuthInfoResult 是实时探测到的登录域/认证方式集合。
type AuthInfoResult struct {
	Domains []string       `json:"domains"` // 去重后的登录域列表
	Items   []AuthInfoItem `json:"items"`   // 完整信息
}

// RouteEntry 是某节点下发的一条路由/资源。
type RouteEntry struct {
	Type     string `json:"type"`     // cidr | ip | range | domain
	Target   string `json:"target"`   // 显示值：CIDR / IP / a ~ b / 域名
	PortMin  int    `json:"portMin"`  // 端口下限
	PortMax  int    `json:"portMax"`  // 端口上限
	Protocol string `json:"protocol"` // tcp | udp | all
}

// RouteView 是带冲突标记的路由条目。
type RouteView struct {
	Type         string   `json:"type"`
	Target       string   `json:"target"`
	PortMin      int      `json:"portMin"`
	PortMax      int      `json:"portMax"`
	Protocol     string   `json:"protocol"`
	Conflict     bool     `json:"conflict"`
	ConflictWith []string `json:"conflictWith,omitempty"` // 与之冲突的其它节点名称
}

// NodeRoutes 是单个节点（实例）的路由表。
type NodeRoutes struct {
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	Host          string      `json:"host"`
	Phase         string      `json:"phase"`
	Routes        []RouteView `json:"routes"`
	ConflictCount int         `json:"conflictCount"`
}
