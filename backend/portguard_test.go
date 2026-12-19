package backend

import (
	"net"
	"testing"
	"time"
)

// 占用端口的其它程序（不是 zju-connect）不应被擅自杀掉，而应返回 portBusyError。
func TestFreePortForForeignKeyKept(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	err = freePortFor(port, 300*time.Millisecond)
	if err == nil {
		t.Fatalf("expected portBusyError for foreign owner, got nil")
	}
	if _, ok := err.(*portBusyError); !ok {
		t.Fatalf("expected *portBusyError, got %T: %v", err, err)
	}
	// 端口仍应处于监听状态（没有被误杀）
	c, derr := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if derr != nil {
		t.Fatalf("foreign listener should still be alive: %v", derr)
	}
	_ = c.Close()
}

// 空闲端口应直接通过。
func TestFreePortForFree(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if err := freePortFor(port, 300*time.Millisecond); err != nil {
		t.Fatalf("free port should pass, got %v", err)
	}
}

// bind 失败日志应把状态标为 failed，并撤销 earlier 的在线标志。
func TestParseLineBindFailure(t *testing.T) {
	i := NewInstance(ServerConfig{ID: "s1", Name: "n1"}, "x", t.TempDir(), nil)
	i.mu.Lock()
	i.state.SocksOnline = true
	i.state.HTTPOnline = true
	i.mu.Unlock()

	i.parseLine(`2026/11/13 17:34:08 HTTP listen failed: listen tcp 127.0.0.1:11081: bind: Only one usage of each socket address (protocol/network address/port) is normally permitted.`)

	st := i.State()
	if st.Phase != "failed" {
		t.Fatalf("phase = %q, want failed", st.Phase)
	}
	if st.SocksOnline || st.HTTPOnline {
		t.Fatalf("online flags should be cleared, got socks=%v http=%v", st.SocksOnline, st.HTTPOnline)
	}
	if st.Message == "" {
		t.Fatalf("expected non-empty failure message")
	}
}

// panic 行也应识别为失败。
func TestParseLinePanic(t *testing.T) {
	i := NewInstance(ServerConfig{ID: "s1"}, "x", t.TempDir(), nil)
	i.parseLine(`panic: SOCKS5 listen failed: listen tcp 127.0.0.1:11080: bind: Only one usage of each socket address`)
	if st := i.State(); st.Phase != "failed" {
		t.Fatalf("phase = %q, want failed", st.Phase)
	}
}
