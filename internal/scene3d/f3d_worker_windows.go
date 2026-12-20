//go:build windows

package scene3d

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

var (
	ucrtbaseDLL      = windows.NewLazySystemDLL("ucrtbase.dll")
	procOpenOSF      = ucrtbaseDLL.NewProc("_open_osfhandle")
	procDup2         = ucrtbaseDLL.NewProc("_dup2")
	procCloseCRT     = ucrtbaseDLL.NewProc("_close")
)

// RunF3DWorker enters the isolated F3D rendering worker process.
// It duplicates stdout for framed binary IPC and redirects OS/CRT stdout to NUL
// so third-party C++ readers (VTK, OpenUSD, Assimp, OCCT) cannot corrupt frames.
func RunF3DWorker() error {
	ipcOut, cleanup, err := isolateStdoutForIPC()
	if err != nil {
		return err
	}
	defer cleanup()
	return serveF3DWorker(os.Stdin, ipcOut)
}

func isolateStdoutForIPC() (*os.File, func(), error) {
	curProc := windows.CurrentProcess()
	origHandle := windows.Handle(os.Stdout.Fd())
	var dupHandle windows.Handle
	if err := windows.DuplicateHandle(curProc, origHandle, curProc, &dupHandle, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		return nil, nil, err
	}
	ipcOut := os.NewFile(uintptr(dupHandle), "f3d-ipc-out")

	nul, err := os.OpenFile("NUL", os.O_WRONLY, 0)
	if err == nil {
		_ = windows.SetStdHandle(windows.STD_OUTPUT_HANDLE, windows.Handle(nul.Fd()))
		// Also redirect C runtime fd 1 to NUL for printf/std::cout inside native DLLs.
		var crtHandle windows.Handle
		if dupErr := windows.DuplicateHandle(curProc, windows.Handle(nul.Fd()), curProc, &crtHandle, 0, false, windows.DUPLICATE_SAME_ACCESS); dupErr == nil {
			fd, _, _ := procOpenOSF.Call(uintptr(crtHandle), 0)
			if int32(fd) >= 0 {
				_, _, _ = procDup2.Call(fd, 1)
				_, _, _ = procCloseCRT.Call(fd)
			} else {
				_ = windows.CloseHandle(crtHandle)
			}
		}
	}
	cleanup := func() {
		_ = ipcOut.Close()
		if nul != nil {
			_ = nul.Close()
		}
	}
	return ipcOut, cleanup, nil
}

func hideF3DWorker(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
