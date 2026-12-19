package backend

import (
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNormalizeHostPort(t *testing.T) {
	cases := []struct {
		target  string
		port    int
		defPort int
		wantH   string
		wantP   int
		wantErr bool
	}{
		{"192.168.1.1:22", 0, 0, "192.168.1.1", 22, false},
		{"192.168.1.1", 0, 443, "192.168.1.1", 443, false},
		{"192.168.1.1", 0, 0, "", 0, true},
		{"https://a.example.com/x", 0, 0, "a.example.com", 443, false},
		{"http://a.example.com:8080/x", 0, 0, "a.example.com", 8080, false},
		{"1.2.3.4:80", 8443, 0, "1.2.3.4", 8443, false},
	}
	for _, c := range cases {
		h, p, err := normalizeHostPort(c.target, c.port, c.defPort)
		if c.wantErr {
			if err == nil {
				t.Fatalf("%q: expected error", c.target)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%q: unexpected error %v", c.target, err)
		}
		if h != c.wantH || p != c.wantP {
			t.Fatalf("%q: got %s:%d want %s:%d", c.target, h, p, c.wantH, c.wantP)
		}
	}
}

func TestSOCKS5DialAndTelnet(t *testing.T) {
	// 目标：本地 echo 服务
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			c.Write([]byte("hello"))
			c.Close()
		}
	}()

	socksAddr, stop := startFakeSOCKS5(t)
	defer stop()

	conn, err := dialViaSOCKS5(socksAddr, echo.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatalf("dialViaSOCKS5: %v", err)
	}
	buf := make([]byte, 5)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	conn.Close()
	if string(buf) != "hello" {
		t.Fatalf("got %q", buf)
	}

	// 通过 TestNetwork（telnet）经由同一 socks 代理连接 echo 服务
	app := &App{instances: map[string]*Instance{}}
	inst := NewInstance(ServerConfig{ID: "s1", Name: "测试节点", SocksPort: portOf(t, socksAddr)}, "", "", nil)
	inst.state = RuntimeState{ID: "s1", Phase: "running", Node: "10.0.0.1:443"}
	app.instances["s1"] = inst

	res, err := app.TestNetwork(TestRequest{Kind: "telnet", Target: echo.Addr().String(), ServerID: "s1"})
	if err != nil {
		t.Fatalf("TestNetwork telnet: %v", err)
	}
	if !res.Success {
		t.Fatalf("telnet should succeed: %+v", res)
	}
	if res.ViaNode != "10.0.0.1:443" {
		t.Fatalf("viaNode got %q", res.ViaNode)
	}
}

func TestCurlDirectAndViaSOCKS(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok-body"))
	}))
	defer srv.Close()

	app := &App{instances: map[string]*Instance{}}

	// 直连
	res, err := app.TestNetwork(TestRequest{Kind: "curl", Target: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Success || res.Detail == "" || !strings.Contains(res.Raw, "200") {
		t.Fatalf("direct curl unexpected: %+v", res)
	}

	// 经 fake SOCKS5（真实转发到 httptest）
	socksAddr, stop := startFakeSOCKS5(t)
	defer stop()
	inst := NewInstance(ServerConfig{ID: "s2", Name: "n2", SocksPort: portOf(t, socksAddr)}, "", "", nil)
	inst.state = RuntimeState{ID: "s2", Phase: "running"}
	app.instances["s2"] = inst

	res2, err := app.TestNetwork(TestRequest{Kind: "curl", Target: srv.URL, ServerID: "s2", Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	if !res2.Success {
		t.Fatalf("socks curl unexpected: %+v", res2)
	}
	if res2.ViaHost == "" {
		t.Fatalf("viaHost empty")
	}
}

func TestCurlHTTPSErrorStatus(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	app := &App{instances: map[string]*Instance{}}
	res, err := app.TestNetwork(TestRequest{Kind: "curl", Target: srv.URL, Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Success {
		t.Fatalf("403 should be marked unsuccessful: %+v", res)
	}
	if !strings.Contains(res.Detail, "403") {
		t.Fatalf("detail should contain 403: %q", res.Detail)
	}
	_ = tls.VersionTLS12
}

func TestUnknownKind(t *testing.T) {
	app := &App{instances: map[string]*Instance{}}
	if _, err := app.TestNetwork(TestRequest{Kind: "dig", Target: "x"}); err == nil {
		t.Fatal("expected error for unknown kind")
	}
}

// ---------- helpers ----------

func portOf(t *testing.T, addr string) int {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(p)
	return n
}

// startFakeSOCKS5 启动一个最小的、真正转发连接的无认证 SOCKS5 代理。
func startFakeSOCKS5(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	stop := func() { ln.Close(); wg.Wait() }
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go handleFakeSOCKS5(c)
		}
	}()
	return ln.Addr().String(), stop
}

func handleFakeSOCKS5(c net.Conn) {
	defer c.Close()
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(c, hdr); err != nil || hdr[0] != 0x05 {
		return
	}
	n := make([]byte, int(hdr[1]))
	if _, err := io.ReadFull(c, n); err != nil {
		return
	}
	if _, err := c.Write([]byte{0x05, 0x00}); err != nil {
		return
	}
	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil || req[1] != 0x01 {
		return
	}
	var host string
	switch req[3] {
	case 0x01:
		b := make([]byte, 4)
		io.ReadFull(c, b)
		host = net.IP(b).String()
	case 0x04:
		b := make([]byte, 16)
		io.ReadFull(c, b)
		host = net.IP(b).String()
	case 0x03:
		l := make([]byte, 1)
		io.ReadFull(c, l)
		b := make([]byte, int(l[0]))
		io.ReadFull(c, b)
		host = string(b)
	default:
		return
	}
	pb := make([]byte, 2)
	io.ReadFull(c, pb)
	port := binary.BigEndian.Uint16(pb)
	target := net.JoinHostPort(host, strconv.Itoa(int(port)))

	up, err := net.DialTimeout("tcp", target, 3*time.Second)
	if err != nil {
		c.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer up.Close()
	if _, err := c.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { io.Copy(up, c); done <- struct{}{} }()
	go func() { io.Copy(c, up); done <- struct{}{} }()
	<-done
}
