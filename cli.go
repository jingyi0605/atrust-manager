package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"atrust-manager/backend"
)

func shouldRunCLI(args []string) bool {
	rest, _, _, _ := extractGlobalFlags(args)
	return len(rest) > 0 && isCLICommand(rest[0])
}

func isCLICommand(arg string) bool {
	switch arg {
	case "server", "servers", "connect", "disconnect", "auth",
		"status", "logs", "routes", "workbench",
		"forward", "forwards", "test", "clash", "info",
		"daemon", "help", "-h", "--help":
		return true
	}
	return false
}

type cliClient struct {
	addr        string
	jsonOut     bool
	noAutostart bool
	httpClient  *http.Client
}

func (c *cliClient) ensureDaemon() error {
	if isControlRunning(c.addr) {
		return nil
	}
	if c.noAutostart {
		return fmt.Errorf("aTrust Manager daemon is not running on %s", c.addr)
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable: %w", err)
	}
	cmd := exec.Command(exe, "daemon", "--addr", c.addr)
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.Stdin = nil
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("auto-start daemon failed: %w", err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if isControlRunning(c.addr) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("daemon started but did not become ready on %s", c.addr)
}

func (c *cliClient) call(method string, out any, args ...any) error {
	if err := c.ensureDaemon(); err != nil {
		return err
	}
	if args == nil {
		args = []any{}
	}
	body, err := json.Marshal(args)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, "http://"+c.addr+"/__rpc/"+url.PathEscape(method), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request %s failed: %w", method, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  string          `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		if resp.StatusCode >= 400 {
			return errors.New(strings.TrimSpace(string(raw)))
		}
		return fmt.Errorf("decode response: %w", err)
	}
	if resp.StatusCode >= 400 || env.Error != "" {
		if env.Error != "" {
			return errors.New(env.Error)
		}
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if out != nil && len(env.Result) > 0 && string(env.Result) != "null" {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return fmt.Errorf("decode %s result: %w", method, err)
		}
	}
	return nil
}

func (c *cliClient) resolveServer(ref string) (string, error) {
	var id string
	if err := c.call("ResolveServerID", &id, ref); err != nil {
		return "", err
	}
	return id, nil
}

func (c *cliClient) resolveForward(ref string) (string, error) {
	var id string
	if err := c.call("ResolveForwardID", &id, ref); err != nil {
		return "", err
	}
	return id, nil
}

func (c *cliClient) printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func (c *cliClient) fail(err error) int {
	if c.jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"ok": false, "error": err.Error()})
	} else {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
	}
	return 1
}

// extractGlobalFlags strips --json, --addr, --no-autostart from anywhere in args
// so agents can write flags either before or after subcommands.
func extractGlobalFlags(args []string) (rest []string, addr string, jsonOut, noAutostart bool) {
	addr = controlAddrFromEnv()
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--json":
			jsonOut = true
		case a == "--no-autostart":
			noAutostart = true
		case a == "--addr" && i+1 < len(args):
			addr = args[i+1]
			i++
		case strings.HasPrefix(a, "--addr="):
			addr = strings.TrimPrefix(a, "--addr=")
		default:
			rest = append(rest, a)
		}
	}
	return rest, addr, jsonOut, noAutostart
}

func runCLI(rawArgs []string) int {
	args, addr, jsonOut, noAutostart := extractGlobalFlags(rawArgs)
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printCLIHelp()
		return 0
	}

	if args[0] == "daemon" {
		if isControlRunning(addr) {
			if jsonOut {
				fmt.Printf(`{"ok":true,"addr":%q,"alreadyRunning":true}`+"\n", addr)
			} else {
				fmt.Printf("aTrust Manager daemon already running on %s\n", addr)
			}
			return 0
		}
		if err := runDaemon(addr, nil); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		return 0
	}

	cli := &cliClient{
		addr:        addr,
		jsonOut:     jsonOut,
		noAutostart: noAutostart,
		httpClient:  &http.Client{Timeout: 35 * time.Second},
	}

	cmd, rest := args[0], args[1:]
	switch cmd {
	case "info":
		return cli.cmdInfo()
	case "server", "servers":
		return cli.cmdServer(rest)
	case "connect":
		return cli.cmdConnect(rest)
	case "disconnect":
		return cli.cmdDisconnect(rest)
	case "auth":
		return cli.cmdAuth(rest)
	case "status":
		return cli.cmdStatus(rest)
	case "logs":
		return cli.cmdLogs(rest)
	case "routes":
		return cli.cmdRoutes(rest)
	case "workbench":
		return cli.cmdWorkbench()
	case "forward", "forwards":
		return cli.cmdForward(rest)
	case "test":
		return cli.cmdTest(rest)
	case "clash":
		return cli.cmdClash(rest)
	default:
		return cli.fail(fmt.Errorf("unknown command %q (run 'atrust-manager help')", cmd))
	}
}

func printCLIHelp() {
	fmt.Print(`aTrust Manager CLI (Agent & Automation Control)

Usage:
  atrust-manager [global-flags] <command> [args...]

Global Flags (may appear anywhere):
  --json                 Output structured JSON
  --addr <host:port>     Control API address (default 127.0.0.1:18931, env ATRUST_ADDR)
  --no-autostart         Do not auto-start headless daemon if not running

Commands:
  info                                   Show version and zju-connect path
  daemon                                 Run headless control daemon

  server list                            List all configured servers and live status
  server add [flags]                     Add a server (--name --url --user --pass ...)
  server edit <name|id> [flags]          Edit an existing server
  server delete <name|id>                Delete a server
  server domains <url>                   Probe available login domains from server

  connect <name|id> [--wait] [--timeout 30]
                                         Connect to a server (--wait blocks until connected/auth/failed)
  disconnect <name|id> | --all           Disconnect one or all servers
  status [name|id]                       Show runtime status of one or all servers
  auth <name|id> [flags]                 Submit --sms / --otp / --captcha or export --captcha-image <file>
  logs <name|id> [--tail 50]             Show recent logs of a server
  routes [name|id]                       Show pushed routes and conflict flags
  workbench                              Show aggregated resources from connected servers

  forward list                           List all generic TCP port forwards (SSH/RDP/DB/etc.)
  forward add --server <name|id> --target <host:port> [--name ...] [--listen 127.0.0.1:0] [--proto tcp|ssh|rdp] [--auto-start] [--no-start]
                                         Create (and start) a generic TCP port forward
  forward edit <id|name> [flags]         Update an existing TCP port forward
  forward start <id|name>                Start a TCP port forward listener
  forward stop <id|name>                 Stop a TCP port forward listener
  forward delete <id|name>               Delete a TCP port forward

  test <telnet|ping|curl> [--server <name|id>] [--port 0] [--timeout 10] [--insecure] <target>
                                         Run connectivity test through a server's SOCKS5 proxy
  clash [--with-rules]                   Print generated Clash YAML config
`)
}

func parseServerURL(raw string) (host string, port int, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", 0, fmt.Errorf("服务器地址不能为空")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return "", 0, fmt.Errorf("服务器地址格式不正确: %s", raw)
	}
	p := 443
	if u.Scheme == "http" {
		p = 80
	}
	if ps := u.Port(); ps != "" {
		n, e := strconv.Atoi(ps)
		if e != nil || n <= 0 || n > 65535 {
			return "", 0, fmt.Errorf("端口无效: %s", ps)
		}
		p = n
	}
	return u.Hostname(), p, nil
}

func (c *cliClient) cmdInfo() int {
	var info backend.AppInfo
	if err := c.call("Info", &info); err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		c.printJSON(info)
		return 0
	}
	fmt.Printf("Version:        %s\n", info.Version)
	fmt.Printf("zju-connect:    %s\n", info.ZjuConnectPath)
	fmt.Printf("Control Addr:   %s\n", c.addr)
	fmt.Printf("Next Port:      %d\n", info.PortRangeStart)
	return 0
}

func (c *cliClient) cmdServer(args []string) int {
	if len(args) == 0 {
		return c.cmdServerList()
	}
	switch args[0] {
	case "list", "ls":
		return c.cmdServerList()
	case "add":
		return c.cmdServerAdd(args[1:])
	case "edit", "update":
		return c.cmdServerEdit(args[1:])
	case "delete", "rm", "remove":
		return c.cmdServerDelete(args[1:])
	case "domains":
		return c.cmdServerDomains(args[1:])
	default:
		return c.fail(fmt.Errorf("unknown server subcommand %q (expected list|add|edit|delete|domains)", args[0]))
	}
}

func (c *cliClient) cmdServerList() int {
	var list []backend.View
	if err := c.call("ListServers", &list); err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		c.printJSON(list)
		return 0
	}
	if len(list) == 0 {
		fmt.Println("No servers configured.")
		return 0
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tADDRESS\tDOMAIN\tPHASE\tSOCKS5\tHTTP\tVIRTUAL_IP\tMESSAGE")
	for _, v := range list {
		cfg, rt := v.Config, v.Runtime
		vip := rt.VirtualIP
		if vip == "" {
			vip = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s:%d\t%s\t%s\t127.0.0.1:%d\t127.0.0.1:%d\t%s\t%s\n",
			cfg.ID, cfg.Name, cfg.Host, cfg.Port, cfg.LoginDomain, rt.Phase,
			cfg.SocksPort, cfg.HTTPPort, vip, rt.Message)
	}
	_ = tw.Flush()
	return 0
}

func (c *cliClient) cmdServerAdd(args []string) int {
	fs := flag.NewFlagSet("server add", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	name := fs.String("name", "", "server display name")
	rawURL := fs.String("url", "", "server URL or host:port")
	host := fs.String("host", "", "server hostname")
	port := fs.Int("port", 0, "server port")
	domain := fs.String("domain", "local", "login domain")
	mode := fs.String("mode", "psw", "login mode: psw|psw_totp|psw_sms")
	user := fs.String("user", "", "username")
	pass := fs.String("pass", "", "password")
	totp := fs.String("totp", "", "TOTP base32 secret")
	keepAlive := fs.String("keep-alive", "", "keep-alive internal URL")
	socksPort := fs.Int("socks-port", 0, "SOCKS5 port (0=auto)")
	httpPort := fs.Int("http-port", 0, "HTTP port (0=auto)")
	autoConnect := fs.Bool("auto-connect", false, "auto connect on startup")
	autoReconnect := fs.Bool("auto-reconnect", false, "auto reconnect on disconnect")
	reconnectDelay := fs.Int("reconnect-delay", 10, "reconnect base delay seconds")
	reconnectMax := fs.Int("reconnect-max", 10, "max reconnect attempts")
	if err := fs.Parse(args); err != nil {
		return c.fail(err)
	}

	h, p := strings.TrimSpace(*host), *port
	if *rawURL != "" {
		var err error
		h, p, err = parseServerURL(*rawURL)
		if err != nil {
			return c.fail(err)
		}
		if *port > 0 {
			p = *port
		}
	}
	if h == "" {
		return c.fail(errors.New("missing --url or --host"))
	}
	if p <= 0 {
		p = 443
	}
	if strings.TrimSpace(*name) == "" {
		*name = h
	}

	cfg := backend.ServerConfig{
		Name:                 strings.TrimSpace(*name),
		Host:                 h,
		Port:                 p,
		LoginDomain:          strings.TrimSpace(*domain),
		AuthType:             "auth/psw",
		LoginMode:            strings.TrimSpace(*mode),
		Username:             strings.TrimSpace(*user),
		Password:             *pass,
		TOTPSecret:           strings.TrimSpace(*totp),
		SocksPort:            *socksPort,
		HTTPPort:             *httpPort,
		AutoConnect:          *autoConnect,
		AutoReconnect:        *autoReconnect,
		ReconnectDelaySec:    *reconnectDelay,
		MaxReconnectAttempts: *reconnectMax,
		KeepAliveURL:         strings.TrimSpace(*keepAlive),
		Enabled:              true,
	}
	var added backend.ServerConfig
	if err := c.call("AddServer", &added, cfg); err != nil {
		return c.fail(err)
	}
	added.Password = ""
	added.TOTPSecret = ""
	if c.jsonOut {
		c.printJSON(added)
		return 0
	}
	fmt.Printf("Added server %q (id=%s, %s:%d, socks=127.0.0.1:%d, http=127.0.0.1:%d)\n",
		added.Name, added.ID, added.Host, added.Port, added.SocksPort, added.HTTPPort)
	return 0
}

func (c *cliClient) cmdServerEdit(args []string) int {
	if len(args) == 0 {
		return c.fail(errors.New("usage: server edit <name|id> [--name ...] [--url ...] [--domain ...] [--user ...] [--pass ...]"))
	}
	ref := args[0]
	id, err := c.resolveServer(ref)
	if err != nil {
		return c.fail(err)
	}
	var list []backend.View
	if err := c.call("ListServers", &list); err != nil {
		return c.fail(err)
	}
	var cur backend.ServerConfig
	found := false
	for _, v := range list {
		if v.Config.ID == id {
			cur = v.Config
			found = true
			break
		}
	}
	if !found {
		return c.fail(fmt.Errorf("server %q not found", ref))
	}

	fs := flag.NewFlagSet("server edit", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	name := fs.String("name", "", "")
	rawURL := fs.String("url", "", "")
	host := fs.String("host", "", "")
	port := fs.Int("port", 0, "")
	domain := fs.String("domain", "", "")
	mode := fs.String("mode", "", "")
	user := fs.String("user", "", "")
	pass := fs.String("pass", "", "")
	totp := fs.String("totp", "", "")
	keepAlive := fs.String("keep-alive", "", "")
	socksPort := fs.Int("socks-port", 0, "")
	httpPort := fs.Int("http-port", 0, "")
	autoConnect := fs.Bool("auto-connect", false, "")
	autoReconnect := fs.Bool("auto-reconnect", false, "")
	reconnectDelay := fs.Int("reconnect-delay", 0, "")
	reconnectMax := fs.Int("reconnect-max", 0, "")
	if err := fs.Parse(args[1:]); err != nil {
		return c.fail(err)
	}

	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })

	if setFlags["name"] {
		cur.Name = strings.TrimSpace(*name)
	}
	if setFlags["url"] {
		h, p, err := parseServerURL(*rawURL)
		if err != nil {
			return c.fail(err)
		}
		cur.Host, cur.Port = h, p
	}
	if setFlags["host"] {
		cur.Host = strings.TrimSpace(*host)
	}
	if setFlags["port"] {
		cur.Port = *port
	}
	if setFlags["domain"] {
		cur.LoginDomain = strings.TrimSpace(*domain)
	}
	if setFlags["mode"] {
		cur.LoginMode = strings.TrimSpace(*mode)
	}
	if setFlags["user"] {
		cur.Username = strings.TrimSpace(*user)
	}
	if setFlags["pass"] {
		cur.Password = *pass
	}
	if setFlags["totp"] {
		cur.TOTPSecret = strings.TrimSpace(*totp)
	}
	if setFlags["keep-alive"] {
		cur.KeepAliveURL = strings.TrimSpace(*keepAlive)
	}
	if setFlags["socks-port"] {
		cur.SocksPort = *socksPort
	}
	if setFlags["http-port"] {
		cur.HTTPPort = *httpPort
	}
	if setFlags["auto-connect"] {
		cur.AutoConnect = *autoConnect
	}
	if setFlags["auto-reconnect"] {
		cur.AutoReconnect = *autoReconnect
	}
	if setFlags["reconnect-delay"] {
		cur.ReconnectDelaySec = *reconnectDelay
	}
	if setFlags["reconnect-max"] {
		cur.MaxReconnectAttempts = *reconnectMax
	}

	if err := c.call("UpdateServer", nil, cur); err != nil {
		return c.fail(err)
	}
	cur.Password = ""
	cur.TOTPSecret = ""
	if c.jsonOut {
		c.printJSON(cur)
		return 0
	}
	fmt.Printf("Updated server %q (id=%s)\n", cur.Name, cur.ID)
	return 0
}

func (c *cliClient) cmdServerDelete(args []string) int {
	if len(args) == 0 {
		return c.fail(errors.New("usage: server delete <name|id>"))
	}
	id, err := c.resolveServer(args[0])
	if err != nil {
		return c.fail(err)
	}
	if err := c.call("DeleteServer", nil, id); err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		c.printJSON(map[string]any{"ok": true, "deletedId": id})
		return 0
	}
	fmt.Printf("Deleted server %s\n", id)
	return 0
}

func (c *cliClient) cmdServerDomains(args []string) int {
	if len(args) == 0 {
		return c.fail(errors.New("usage: server domains <url>"))
	}
	h, p, err := parseServerURL(args[0])
	if err != nil {
		return c.fail(err)
	}
	var res backend.AuthInfoResult
	if err := c.call("FetchAuthInfo", &res, h, p); err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		c.printJSON(res)
		return 0
	}
	if len(res.Domains) == 0 {
		fmt.Println("No login domains returned.")
		return 0
	}
	for _, d := range res.Domains {
		fmt.Println(d)
	}
	return 0
}

func (c *cliClient) cmdConnect(args []string) int {
	if len(args) == 0 {
		return c.fail(errors.New("usage: connect <name|id> [--wait] [--timeout 30]"))
	}
	ref := args[0]
	fs := flag.NewFlagSet("connect", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	wait := fs.Bool("wait", false, "wait until connected, auth required, or failed")
	timeoutSec := fs.Int("timeout", 30, "wait timeout seconds")
	if err := fs.Parse(args[1:]); err != nil {
		return c.fail(err)
	}
	id, err := c.resolveServer(ref)
	if err != nil {
		return c.fail(err)
	}
	if err := c.call("Connect", nil, id); err != nil {
		return c.fail(err)
	}

	var st backend.RuntimeState
	if !*wait {
		_ = c.call("State", &st, id)
		if c.jsonOut {
			c.printJSON(st)
			return 0
		}
		fmt.Printf("Connecting %s (id=%s): phase=%s %s\n", ref, id, st.Phase, st.Message)
		return 0
	}

	deadline := time.Now().Add(time.Duration(*timeoutSec) * time.Second)
	for {
		if err := c.call("State", &st, id); err != nil {
			return c.fail(err)
		}
		switch st.Phase {
		case "running":
			if c.jsonOut {
				c.printJSON(st)
			} else {
				fmt.Printf("Connected %s (ip=%s, node=%s)\n", ref, st.VirtualIP, st.Node)
			}
			return 0
		case "need_sms", "need_otp", "need_captcha":
			if c.jsonOut {
				c.printJSON(st)
			} else {
				fmt.Printf("Authentication required (%s): %s\n", st.Phase, st.Message)
			}
			return 2
		case "failed", "stopped":
			if c.jsonOut {
				c.printJSON(st)
			} else {
				fmt.Fprintf(os.Stderr, "Connect failed (%s): %s\n", st.Phase, st.Message)
			}
			return 1
		}
		if time.Now().After(deadline) {
			return c.fail(fmt.Errorf("timed out waiting for %s (phase=%s, message=%s)", ref, st.Phase, st.Message))
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func (c *cliClient) cmdDisconnect(args []string) int {
	fs := flag.NewFlagSet("disconnect", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	all := fs.Bool("all", false, "disconnect all servers")
	if err := fs.Parse(args); err != nil {
		return c.fail(err)
	}
	if *all {
		if err := c.call("DisconnectAll", nil); err != nil {
			return c.fail(err)
		}
		if c.jsonOut {
			c.printJSON(map[string]any{"ok": true, "disconnected": "all"})
			return 0
		}
		fmt.Println("Disconnected all servers.")
		return 0
	}
	if fs.NArg() == 0 {
		return c.fail(errors.New("usage: disconnect <name|id> | disconnect --all"))
	}
	id, err := c.resolveServer(fs.Arg(0))
	if err != nil {
		return c.fail(err)
	}
	if err := c.call("Disconnect", nil, id); err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		c.printJSON(map[string]any{"ok": true, "disconnectedId": id})
		return 0
	}
	fmt.Printf("Disconnected %s\n", id)
	return 0
}

func (c *cliClient) cmdAuth(args []string) int {
	if len(args) == 0 {
		return c.fail(errors.New("usage: auth <name|id> [--sms <code> [--skip-secondary]] [--otp <code>] [--captcha <json>] [--captcha-image <outPath>]"))
	}
	ref := args[0]
	fs := flag.NewFlagSet("auth", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sms := fs.String("sms", "", "SMS verification code")
	skip := fs.Bool("skip-secondary", false, "skip secondary SMS auth")
	otp := fs.String("otp", "", "TOTP/Radius code")
	captcha := fs.String("captcha", "", "graph captcha JSON payload")
	captchaImg := fs.String("captcha-image", "", "save current captcha image to file path")
	if err := fs.Parse(args[1:]); err != nil {
		return c.fail(err)
	}
	id, err := c.resolveServer(ref)
	if err != nil {
		return c.fail(err)
	}

	if *captchaImg != "" {
		var img backend.CaptchaImage
		if err := c.call("GetCaptchaImage", &img, id); err != nil {
			return c.fail(err)
		}
		raw, err := base64.StdEncoding.DecodeString(img.Base64)
		if err != nil {
			return c.fail(err)
		}
		if err := os.WriteFile(*captchaImg, raw, 0o600); err != nil {
			return c.fail(err)
		}
		if c.jsonOut {
			c.printJSON(map[string]any{
				"ok": true, "seq": img.Seq, "mime": img.Mime,
				"width": img.Width, "height": img.Height, "path": *captchaImg,
			})
			return 0
		}
		fmt.Printf("Saved captcha image to %s (%dx%d, seq=%d)\n", *captchaImg, img.Width, img.Height, img.Seq)
		return 0
	}

	switch {
	case *sms != "":
		if err := c.call("AnswerSMSCode", nil, id, *sms, *skip); err != nil {
			return c.fail(err)
		}
	case *otp != "":
		if err := c.call("AnswerCode", nil, id, *otp); err != nil {
			return c.fail(err)
		}
	case *captcha != "":
		if err := c.call("AnswerCode", nil, id, *captcha); err != nil {
			return c.fail(err)
		}
	default:
		return c.fail(errors.New("specify one of --sms, --otp, --captcha, or --captcha-image"))
	}

	var st backend.RuntimeState
	_ = c.call("State", &st, id)
	if c.jsonOut {
		c.printJSON(st)
		return 0
	}
	fmt.Printf("Submitted auth for %s: phase=%s %s\n", ref, st.Phase, st.Message)
	return 0
}

func (c *cliClient) cmdStatus(args []string) int {
	if len(args) == 0 {
		return c.cmdServerList()
	}
	id, err := c.resolveServer(args[0])
	if err != nil {
		return c.fail(err)
	}
	var st backend.RuntimeState
	if err := c.call("State", &st, id); err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		c.printJSON(st)
		return 0
	}
	fmt.Printf("ID:       %s\nPhase:    %s\nMessage:  %s\nNode:     %s\nIP:       %s\nSOCKS5:   %v\nHTTP:     %v\nUptime:   %ds\n",
		st.ID, st.Phase, st.Message, st.Node, st.VirtualIP, st.SocksOnline, st.HTTPOnline, st.UptimeSec)
	return 0
}

func (c *cliClient) cmdLogs(args []string) int {
	if len(args) == 0 {
		return c.fail(errors.New("usage: logs <name|id> [--tail 50]"))
	}
	ref := args[0]
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	tail := fs.Int("tail", 50, "last N lines (0=all)")
	if err := fs.Parse(args[1:]); err != nil {
		return c.fail(err)
	}
	id, err := c.resolveServer(ref)
	if err != nil {
		return c.fail(err)
	}
	var lines []string
	if err := c.call("Logs", &lines, id); err != nil {
		return c.fail(err)
	}
	if *tail > 0 && len(lines) > *tail {
		lines = lines[len(lines)-*tail:]
	}
	if c.jsonOut {
		c.printJSON(lines)
		return 0
	}
	for _, l := range lines {
		fmt.Println(l)
	}
	return 0
}

func (c *cliClient) cmdRoutes(args []string) int {
	var all []backend.NodeRoutes
	if err := c.call("RouteTable", &all); err != nil {
		return c.fail(err)
	}
	if len(args) > 0 {
		id, err := c.resolveServer(args[0])
		if err != nil {
			return c.fail(err)
		}
		filtered := make([]backend.NodeRoutes, 0, 1)
		for _, nr := range all {
			if nr.ID == id {
				filtered = append(filtered, nr)
			}
		}
		all = filtered
	}
	if c.jsonOut {
		c.printJSON(all)
		return 0
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "SERVER\tTYPE\tTARGET\tPROTO\tPORTS\tCONFLICT")
	for _, nr := range all {
		for _, r := range nr.Routes {
			ports := fmt.Sprintf("%d-%d", r.PortMin, r.PortMax)
			if r.PortMin == r.PortMax {
				ports = strconv.Itoa(r.PortMin)
			}
			conf := ""
			if r.Conflict {
				conf = "yes (" + strings.Join(r.ConflictWith, ",") + ")"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", nr.Name, r.Type, r.Target, r.Protocol, ports, conf)
		}
	}
	_ = tw.Flush()
	return 0
}

func (c *cliClient) cmdWorkbench() int {
	var wb backend.WorkbenchView
	if err := c.call("Workbench", &wb); err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		c.printJSON(wb)
		return 0
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "NODE\tKIND\tTARGET\tPROTO\tPORTS\tOPENABLE\tURL/NOTE")
	for _, r := range wb.Resources {
		ports := fmt.Sprintf("%d-%d", r.PortMin, r.PortMax)
		if r.PortMin == r.PortMax {
			ports = strconv.Itoa(r.PortMin)
		}
		info := r.URL
		if info == "" {
			info = r.Note
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%v\t%s\n", r.NodeName, r.Kind, r.Target, r.Protocol, ports, r.Openable, info)
	}
	_ = tw.Flush()
	return 0
}

func (c *cliClient) cmdForward(args []string) int {
	if len(args) == 0 {
		return c.cmdForwardList()
	}
	switch args[0] {
	case "list", "ls":
		return c.cmdForwardList()
	case "add":
		return c.cmdForwardAdd(args[1:])
	case "edit", "update":
		return c.cmdForwardEdit(args[1:])
	case "start":
		return c.cmdForwardToggle(args[1:], true)
	case "stop":
		return c.cmdForwardToggle(args[1:], false)
	case "delete", "rm", "remove":
		return c.cmdForwardDelete(args[1:])
	default:
		return c.fail(fmt.Errorf("unknown forward subcommand %q (expected list|add|edit|start|stop|delete)", args[0]))
	}
}

func (c *cliClient) cmdForwardList() int {
	var list []backend.ForwardView
	if err := c.call("ListForwards", &list); err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		c.printJSON(list)
		return 0
	}
	if len(list) == 0 {
		fmt.Println("No TCP forwards configured.")
		return 0
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tPROTO\tLISTEN\tTARGET\tSERVER\tSTATE\tCONNS\tERROR")
	for _, v := range list {
		cfg, rt := v.Config, v.Runtime
		state := "stopped"
		if rt.Running {
			state = "running"
		}
		srv := rt.ServerName
		if srv == "" {
			srv = cfg.ServerID
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s(%s)\t%s\t%d/%d\t%s\n",
			cfg.ID, cfg.Name, cfg.Protocol, rt.ListenAddr, cfg.Target, srv, rt.ServerPhase,
			state, rt.ActiveConns, rt.TotalConns, rt.LastError)
	}
	_ = tw.Flush()
	return 0
}

func parseListenSpec(spec string) (string, int, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "127.0.0.1", 0, nil
	}
	if p, err := strconv.Atoi(spec); err == nil {
		return "127.0.0.1", p, nil
	}
	h, ps, err := net.SplitHostPort(spec)
	if err != nil {
		return "", 0, fmt.Errorf("invalid --listen %q (use host:port or port)", spec)
	}
	p, err := strconv.Atoi(ps)
	if err != nil || p < 0 || p > 65535 {
		return "", 0, fmt.Errorf("invalid listen port %q", ps)
	}
	if h == "" {
		h = "127.0.0.1"
	}
	return h, p, nil
}

func (c *cliClient) cmdForwardAdd(args []string) int {
	fs := flag.NewFlagSet("forward add", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	serverRef := fs.String("server", "", "server name or ID")
	target := fs.String("target", "", "remote target host:port (e.g. 10.0.0.5:22 or 10.0.0.5:3389)")
	name := fs.String("name", "", "display name")
	listen := fs.String("listen", "127.0.0.1:0", "local listen host:port or port (0=auto)")
	proto := fs.String("proto", "", "protocol label: tcp|ssh|rdp|mysql|postgres|redis|vnc")
	autoStart := fs.Bool("auto-start", true, "auto-start on app startup")
	noStart := fs.Bool("no-start", false, "do not start listener immediately")
	if err := fs.Parse(args); err != nil {
		return c.fail(err)
	}
	if strings.TrimSpace(*serverRef) == "" || strings.TrimSpace(*target) == "" {
		return c.fail(errors.New("usage: forward add --server <name|id> --target <host:port> [--listen 127.0.0.1:0] [--name ...] [--proto ssh|rdp|tcp]"))
	}
	serverID, err := c.resolveServer(*serverRef)
	if err != nil {
		return c.fail(err)
	}
	lh, lp, err := parseListenSpec(*listen)
	if err != nil {
		return c.fail(err)
	}
	var added backend.ForwardConfig
	if err := c.call("AddForward", &added, backend.ForwardConfig{
		Name:       strings.TrimSpace(*name),
		ServerID:   serverID,
		ListenHost: lh,
		ListenPort: lp,
		Target:     strings.TrimSpace(*target),
		Protocol:   strings.TrimSpace(*proto),
		AutoStart:  *autoStart,
		Enabled:    true,
	}); err != nil {
		return c.fail(err)
	}
	if !*noStart {
		if err := c.call("StartForward", nil, added.ID); err != nil {
			return c.fail(err)
		}
	}
	var list []backend.ForwardView
	_ = c.call("ListForwards", &list)
	for _, v := range list {
		if v.Config.ID == added.ID {
			if c.jsonOut {
				c.printJSON(v)
				return 0
			}
			fmt.Printf("Forward %q (id=%s): %s -> %s via %s (running=%v)\n",
				v.Config.Name, v.Config.ID, v.Runtime.ListenAddr, v.Config.Target, v.Runtime.ServerName, v.Runtime.Running)
			return 0
		}
	}
	if c.jsonOut {
		c.printJSON(added)
	}
	return 0
}

func (c *cliClient) cmdForwardEdit(args []string) int {
	if len(args) == 0 {
		return c.fail(errors.New("usage: forward edit <id|name> [--server ...] [--target ...] [--listen ...] [--name ...] [--proto ...]"))
	}
	id, err := c.resolveForward(args[0])
	if err != nil {
		return c.fail(err)
	}
	var list []backend.ForwardView
	if err := c.call("ListForwards", &list); err != nil {
		return c.fail(err)
	}
	var cur backend.ForwardConfig
	found := false
	for _, v := range list {
		if v.Config.ID == id {
			cur = v.Config
			found = true
			break
		}
	}
	if !found {
		return c.fail(fmt.Errorf("forward %q not found", args[0]))
	}

	fs := flag.NewFlagSet("forward edit", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	serverRef := fs.String("server", "", "")
	target := fs.String("target", "", "")
	name := fs.String("name", "", "")
	listen := fs.String("listen", "", "")
	proto := fs.String("proto", "", "")
	autoStart := fs.Bool("auto-start", false, "")
	if err := fs.Parse(args[1:]); err != nil {
		return c.fail(err)
	}
	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })

	if setFlags["server"] {
		sid, err := c.resolveServer(*serverRef)
		if err != nil {
			return c.fail(err)
		}
		cur.ServerID = sid
	}
	if setFlags["target"] {
		cur.Target = strings.TrimSpace(*target)
	}
	if setFlags["name"] {
		cur.Name = strings.TrimSpace(*name)
	}
	if setFlags["listen"] {
		lh, lp, err := parseListenSpec(*listen)
		if err != nil {
			return c.fail(err)
		}
		cur.ListenHost, cur.ListenPort = lh, lp
	}
	if setFlags["proto"] {
		cur.Protocol = strings.TrimSpace(*proto)
	}
	if setFlags["auto-start"] {
		cur.AutoStart = *autoStart
	}

	if err := c.call("UpdateForward", nil, cur); err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		c.printJSON(cur)
		return 0
	}
	fmt.Printf("Updated forward %q (id=%s)\n", cur.Name, cur.ID)
	return 0
}

func (c *cliClient) cmdForwardToggle(args []string, start bool) int {
	if len(args) == 0 {
		if start {
			return c.fail(errors.New("usage: forward start <id|name>"))
		}
		return c.fail(errors.New("usage: forward stop <id|name>"))
	}
	id, err := c.resolveForward(args[0])
	if err != nil {
		return c.fail(err)
	}
	method := "StopForward"
	verb := "Stopped"
	if start {
		method = "StartForward"
		verb = "Started"
	}
	if err := c.call(method, nil, id); err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		c.printJSON(map[string]any{"ok": true, "id": id, "running": start})
		return 0
	}
	fmt.Printf("%s forward %s\n", verb, id)
	return 0
}

func (c *cliClient) cmdForwardDelete(args []string) int {
	if len(args) == 0 {
		return c.fail(errors.New("usage: forward delete <id|name>"))
	}
	id, err := c.resolveForward(args[0])
	if err != nil {
		return c.fail(err)
	}
	if err := c.call("DeleteForward", nil, id); err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		c.printJSON(map[string]any{"ok": true, "deletedId": id})
		return 0
	}
	fmt.Printf("Deleted forward %s\n", id)
	return 0
}

func (c *cliClient) cmdTest(args []string) int {
	if len(args) == 0 {
		return c.fail(errors.New("usage: test <telnet|ping|curl> [--server <name|id>] [--port 0] [--timeout 10] [--insecure] <target>"))
	}
	kind := args[0]
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	serverRef := fs.String("server", "", "server name or ID")
	port := fs.Int("port", 0, "target port")
	timeout := fs.Int("timeout", 10, "timeout seconds")
	insecure := fs.Bool("insecure", true, "skip TLS verification for curl")
	if err := fs.Parse(args[1:]); err != nil {
		return c.fail(err)
	}
	if fs.NArg() == 0 {
		return c.fail(errors.New("missing target argument"))
	}
	var serverID string
	if *serverRef != "" {
		var err error
		serverID, err = c.resolveServer(*serverRef)
		if err != nil {
			return c.fail(err)
		}
	}
	var res backend.TestResult
	if err := c.call("TestNetwork", &res, backend.TestRequest{
		Kind:     kind,
		Target:   fs.Arg(0),
		ServerID: serverID,
		Port:     *port,
		Timeout:  *timeout,
		Insecure: *insecure,
	}); err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		c.printJSON(res)
	} else {
		fmt.Printf("[%s] %s (%dms) via %s\n", map[bool]string{true: "OK", false: "FAIL"}[res.Success], res.Detail, res.ElapsedMs, res.Server)
		for _, s := range res.Steps {
			fmt.Println("  >", s)
		}
		if res.Raw != "" {
			fmt.Println(res.Raw)
		}
	}
	if !res.Success {
		return 1
	}
	return 0
}

func (c *cliClient) cmdClash(args []string) int {
	fs := flag.NewFlagSet("clash", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	withRules := fs.Bool("with-rules", false, "include rule skeleton")
	if err := fs.Parse(args); err != nil {
		return c.fail(err)
	}
	var yaml string
	if err := c.call("ClashConfig", &yaml, *withRules); err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		c.printJSON(map[string]any{"yaml": yaml})
		return 0
	}
	fmt.Print(yaml)
	return 0
}
