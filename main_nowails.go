//go:build nowails

package main

import (
	"flag"
	"log"
	"os"
	"os/exec"
	"path/filepath"
)

func findChromium() string {
	candidates := []string{
		"/usr/lib/chromium/chromium",
		"/usr/bin/chromium",
		"/usr/bin/chromium-browser",
		"/usr/bin/google-chrome",
		"/usr/bin/google-chrome-stable",
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

func openAppWindow(appURL string) error {
	exe := findChromium()
	if exe == "" {
		return exec.Command("xdg-open", appURL).Start()
	}
	home, _ := os.UserHomeDir()
	profileDir := filepath.Join(home, ".atrust-manager", "ui-profile")
	_ = os.MkdirAll(profileDir, 0o700)
	args := []string{
		"--app=" + appURL,
		"--window-size=1200,780",
		"--class=aTrustManager",
		"--user-data-dir=" + profileDir,
		"--no-sandbox",
		"--test-type",
		"--disable-dev-shm-usage",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-features=Translate",
		"--hide-crash-restore-bubble",
	}
	cmd := exec.Command(exe, args...)
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Start()
}

func main() {
	if len(os.Args) > 1 && shouldRunCLI(os.Args[1:]) {
		os.Exit(runCLI(os.Args[1:]))
	}

	addr := flag.String("addr", controlAddrFromEnv(), "local listen address")
	noWindow := flag.Bool("no-window", false, "run backend server without opening GUI window")
	flag.Parse()

	appURL := "http://" + *addr
	if isControlRunning(*addr) {
		if !*noWindow {
			if err := openAppWindow(appURL); err != nil {
				log.Fatalf("open window failed: %v", err)
			}
		}
		return
	}

	err := runDaemon(*addr, func(url string) {
		if !*noWindow {
			if e := openAppWindow(url); e != nil {
				log.Printf("warning: open window failed: %v", e)
			}
		}
	})
	if err != nil {
		log.Fatal(err)
	}
}
