//go:build windows

package update

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	pCreateToolhelp32Snapshot = kernel32UpdateDLL.NewProc("CreateToolhelp32Snapshot")
	pProcess32FirstW          = kernel32UpdateDLL.NewProc("Process32FirstW")
	pProcess32NextW           = kernel32UpdateDLL.NewProc("Process32NextW")
	pOpenProcess              = kernel32UpdateDLL.NewProc("OpenProcess")
	pQueryFullProcessImageW   = kernel32UpdateDLL.NewProc("QueryFullProcessImageNameW")
)

type processEntry32W struct {
	Size, Usage, PID        uint32
	Heap                    uintptr
	Module, Threads, Parent uint32
	Priority                int32
	Flags                   uint32
	Name                    [260]uint16
}

// OtherInstancesRunning reports whether another process besides the current
// one is running an executable from the same directory as exePath.
func OtherInstancesRunning(exePath string) bool {
	if exePath == "" {
		return false
	}
	dir := canonicalDir(filepath.Dir(exePath))
	selfPID := uint32(os.Getpid())
	snapshot, _, _ := pCreateToolhelp32Snapshot.Call(2, 0)
	if snapshot == 0 || snapshot == ^uintptr(0) {
		return false
	}
	defer syscall.CloseHandle(syscall.Handle(snapshot))
	entry := processEntry32W{Size: uint32(unsafe.Sizeof(processEntry32W{}))}
	ok, _, _ := pProcess32FirstW.Call(snapshot, uintptr(unsafe.Pointer(&entry)))
	for ok != 0 {
		if entry.PID != 0 && entry.PID != selfPID {
			handle, _, _ := pOpenProcess.Call(0x1000, 0, uintptr(entry.PID))
			if handle != 0 {
				var buf [32768]uint16
				size := uint32(len(buf))
				queried, _, _ := pQueryFullProcessImageW.Call(handle, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
				syscall.CloseHandle(syscall.Handle(handle))
				if queried != 0 {
					imagePath := syscall.UTF16ToString(buf[:size])
					imgDir := canonicalDir(filepath.Dir(imagePath))
					rel, err := filepath.Rel(dir, filepath.Join(imgDir, filepath.Base(imagePath)))
					if err == nil && filepath.IsLocal(rel) && !strings.EqualFold(rel, "Uninstall.exe") && !strings.HasPrefix(strings.ToLower(rel), "unins") {
						return true
					}
				}
			}
		}
		ok, _, _ = pProcess32NextW.Call(snapshot, uintptr(unsafe.Pointer(&entry)))
	}
	return false
}

func canonicalDir(dir string) string {
	cleaned := filepath.Clean(dir)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil && resolved != "" {
		return filepath.Clean(resolved)
	}
	return cleaned
}
