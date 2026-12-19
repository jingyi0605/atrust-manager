//go:build windows

package backend

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	jobOnce   sync.Once
	jobHandle windows.Handle
	jobErr    error
)

// ensureJob 惰性创建一个带 KILL_ON_JOB_CLOSE 的 Job 对象。
// 句柄在进程生命周期内保持打开；当本进程退出（含崩溃/被强杀）时句柄关闭，
// 系统会自动结束所有已加入该 Job 的子进程，从而杜绝 zju-connect 孤儿进程占用端口。
func ensureJob() (windows.Handle, error) {
	jobOnce.Do(func() {
		h, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			jobErr = err
			return
		}
		info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
		info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		_, e := windows.SetInformationJobObject(
			h,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)),
			uint32(unsafe.Sizeof(info)),
		)
		if e != nil {
			jobErr = e
			windows.CloseHandle(h)
			return
		}
		jobHandle = h
	})
	return jobHandle, jobErr
}

// assignToJob 把子进程加入本应用的 Job。失败时静默降级（不影响启动）。
func assignToJob(pid int) error {
	if pid <= 0 {
		return nil
	}
	h, err := ensureJob()
	if err != nil {
		return err
	}
	ph, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(ph)
	return windows.AssignProcessToJobObject(h, ph)
}
