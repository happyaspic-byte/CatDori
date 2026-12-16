package worker

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func private(info os.FileInfo) bool {
	// Unix permission bits do not describe Windows ACLs. Use a worker
	// account's private profile; provisioning is responsible for its ACL.
	return info.IsDir()
}

func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP}
}

func disk(dir string) (uint64, uint64, bool) {
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0, false
	}
	var total, avail, free uint64
	err = windows.GetDiskFreeSpaceEx(path, &avail, &total, &free)
	return total, avail, err == nil
}

var kernel = windows.NewLazySystemDLL("kernel32.dll")

func systemTimes() (uint64, uint64, bool) {
	var idle, kernelTime, user uint64
	r, _, _ := kernel.NewProc("GetSystemTimes").Call(
		uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernelTime)), uintptr(unsafe.Pointer(&user)))
	return kernelTime + user, idle, r != 0
}

func resources(ctx context.Context, h *HostInfo) {
	before, idleBefore, ok := systemTimes()
	if !measureInterval(ctx) {
		return
	}
	if after, idleAfter, valid := systemTimes(); ok && valid {
		h.CPU = utilization(before, idleBefore, after, idleAfter)
	}
	var mem struct {
		Length, Load                                                                          uint32
		TotalPhys, AvailPhys, TotalPage, AvailPage, TotalVirtual, AvailVirtual, AvailExtended uint64
	}
	mem.Length = uint32(unsafe.Sizeof(mem))
	if r, _, _ := kernel.NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&mem))); r != 0 {
		h.RAMMB, h.FreeMB = int64(mem.TotalPhys>>20), int64(mem.AvailPhys>>20)
	}
}
