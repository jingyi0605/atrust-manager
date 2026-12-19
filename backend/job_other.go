//go:build !windows

package backend

// assignToJob 在非 Windows 平台为空实现（子进程清理依赖 Stop/killTree）。
func assignToJob(pid int) error { return nil }
