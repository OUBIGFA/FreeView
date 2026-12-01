//go:build windows

package winmouse

import (
	"sync/atomic"
	"syscall"
	"unsafe"
)

var (
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procAttachThreadInput   = user32.NewProc("AttachThreadInput")
	procSetActiveWindow     = user32.NewProc("SetActiveWindow")
	procSetFocus            = user32.NewProc("SetFocus")
	pendingActivation       atomic.Pointer[activationRequest]
	msgActivate             = func() uint32 {
		name, _ := syscall.UTF16PtrFromString("FreeViewActivateOnOpen")
		r, _, _ := procRegisterMessage.Call(uintptr(unsafe.Pointer(name)))
		return uint32(r)
	}()
)

type activationRequest struct{ foreground uintptr }

// RequestActivation completes a user-initiated open's native activation.
// Before Attach it waits for the first image's window; afterwards it
// posts once to that window's thread, which owns keyboard focus.
func RequestActivation() {
	foreground, _, _ := procGetForegroundWindow.Call()
	pendingActivation.Store(&activationRequest{foreground: foreground})
	if hwnd := attached.Load(); hwnd != 0 {
		postActivation(hwnd)
	}
}

func postActivation(hwnd uintptr) {
	if request := pendingActivation.Swap(nil); request != nil {
		procPostMessage.Call(hwnd, uintptr(msgActivate), request.foreground, 0)
	}
}

// activateWindow runs on the window's thread after nsgo has shown it.
// A delayed image must not take focus if the user has since switched
// apps. Windows can reject nsgo's plain SetForegroundWindow; share the
// unchanged foreground queue only for this explicit open, then detach.
func activateWindow(hwnd, foreground uintptr) {
	current, _, _ := procGetForegroundWindow.Call()
	if current != foreground && current != hwnd {
		return
	}
	// A second launch's open event can arrive before nsgo's restore batch.
	if minimized, _, _ := user32.NewProc("IsIconic").Call(hwnd); minimized != 0 {
		user32.NewProc("ShowWindow").Call(hwnd, 9) // SW_RESTORE
	}
	if current != hwnd {
		ok, _, _ := procSetForegroundWindow.Call(hwnd)
		if ok == 0 && current != 0 {
			ownThread, _, _ := procGetWindowThreadPID.Call(hwnd, 0)
			frontThread, _, _ := procGetWindowThreadPID.Call(current, 0)
			if frontThread != 0 && frontThread != ownThread {
				if joined, _, _ := procAttachThreadInput.Call(ownThread, frontThread, 1); joined != 0 {
					defer procAttachThreadInput.Call(ownThread, frontThread, 0)
					procSetForegroundWindow.Call(hwnd)
				}
			}
		}
	}
	// Showing or raising an already-active window does not restore a
	// missing keyboard focus. Do this explicitly on its owning thread.
	procSetActiveWindow.Call(hwnd)
	procSetFocus.Call(hwnd)
}
