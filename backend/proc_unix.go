//go:build !windows

package backend

import (
	"os/exec"
	"syscall"
)

func setSysProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killProcessGroup(pid int) {
	if pid > 0 {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
}

func killTreeWindows(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		killProcessGroup(cmd.Process.Pid)
		_ = cmd.Process.Kill()
	}
}
