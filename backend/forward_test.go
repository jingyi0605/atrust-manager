package backend

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"
)

func TestForwardManagerTCPProxyViaSOCKS5(t *testing.T) {
	// 1. Start a local TCP echo server simulating an internal SSH/RDP service.
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	// 2. Start a minimal local SOCKS5 server (reusing helper from nettest_test.go).
	socksAddr, closeSocks := startFakeSOCKS5(t)
	defer closeSocks()

	// 3. Create ForwardManager backed by temp dir.
	dir := t.TempDir()
	fm := NewForwardManager(dir, func(serverID string) (string, string, string, error) {
		return socksAddr, "corp-vpn", "running", nil
	}, nil)
	defer fm.StopAll()

	// 4. EnsureForward creates and starts the TCP forward.
	view, err := fm.Ensure("srv1", echoLn.Addr().String(), "ssh-box", "ssh")
	if err != nil {
		t.Fatalf("Ensure failed: %v", err)
	}
	if !view.Runtime.Running {
		t.Fatalf("expected forward to be running")
	}
	if view.Config.Protocol != "ssh" {
		t.Fatalf("expected protocol ssh, got %s", view.Config.Protocol)
	}

	// Idempotency check: calling Ensure again returns the same forward ID.
	view2, err := fm.Ensure("srv1", echoLn.Addr().String(), "ssh-box", "ssh")
	if err != nil {
		t.Fatalf("second Ensure failed: %v", err)
	}
	if view2.Config.ID != view.Config.ID {
		t.Fatalf("expected same forward ID %s, got %s", view.Config.ID, view2.Config.ID)
	}

	// 5. Connect directly as a raw TCP client and verify bidirectional data transfer.
	conn, err := net.DialTimeout("tcp", view.Runtime.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial forward %s failed: %v", view.Runtime.ListenAddr, err)
	}
	payload := []byte("SSH-2.0-OpenSSH_9.6\r\n")
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read failed: %v", err)
	}
	_ = conn.Close()
	if !bytes.Equal(buf, payload) {
		t.Fatalf("echo mismatch: got %q, want %q", buf, payload)
	}

	// 6. Verify Stop closes the listener and Delete removes it.
	if err := fm.Stop(view.Config.ID); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if err := fm.Delete(view.Config.ID); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if got := fm.List(); len(got) != 0 {
		t.Fatalf("expected 0 forwards after delete, got %d", len(got))
	}
}

func TestAppUpdateDeleteServerWithEventEmitterNoDeadlock(t *testing.T) {
	dir := t.TempDir()
	app := &App{
		store:     NewStore(dir, "test-machine"),
		instances: map[string]*Instance{},
		exePath:   defaultExeName(),
		dataDir:   dir,
		portNext:  21080,
	}
	app.forwards = NewForwardManager(dir, app.resolveServerSOCKS, app.notifyForward)
	app.SetEventEmitter(func(name string, data ...any) {
		// Simulate control server subscriber querying ListServers on event notification.
		_ = app.ListServers()
	})

	added, err := app.AddServer(ServerConfig{Name: "srv1", Host: "127.0.0.1", Port: 4430, Username: "u"})
	if err != nil {
		t.Fatalf("AddServer failed: %v", err)
	}
	added.LoginDomain = "corp"
	if err := app.UpdateServer(added); err != nil {
		t.Fatalf("UpdateServer failed: %v", err)
	}
	if err := app.DeleteServer(added.ID); err != nil {
		t.Fatalf("DeleteServer failed: %v", err)
	}
}
