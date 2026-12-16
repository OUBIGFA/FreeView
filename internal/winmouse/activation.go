//go:build windows

package winmouse

import (
	"slices"
	"sync/atomic"
	"syscall"
	"unsafe"
)

const (
	swShow               = 5
	swRestore            = 9
	inputKeyboard        = 1
	vkMenu               = 0x12
	keyeventfExtendedKey = 0x0001
	keyeventfKeyUp       = 0x0002
)

var (
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procBringWindowToTop    = user32.NewProc("BringWindowToTop")
	procAttachThreadInput   = user32.NewProc("AttachThreadInput")
	procSetActiveWindow     = user32.NewProc("SetActiveWindow")
	procSetFocus            = user32.NewProc("SetFocus")
	procIsWindow            = user32.NewProc("IsWindow")
	procIsIconic            = user32.NewProc("IsIconic")
	procShowWindow          = user32.NewProc("ShowWindow")
	procGetAsyncKeyState    = user32.NewProc("GetAsyncKeyState")
	procSendInput           = user32.NewProc("SendInput")
	procSwitchToThisWindow  = user32.NewProc("SwitchToThisWindow")
	pendingActivation       atomic.Pointer[activationRequest]
	msgActivate             = func() uint32 {
		name, _ := syscall.UTF16PtrFromString("FreeViewActivateOnOpen")
		r, _, _ := procRegisterMessage.Call(uintptr(unsafe.Pointer(name)))
		return uint32(r)
	}()
)

type kbdInput struct {
	kind uint32
	_    uint32
	vk   uint16
	scan uint16
	flag uint32
	time uint32
	_    uint32
	info uintptr
	_    [8]byte
}

var transientShellClasses = []string{
	"Shell_TrayWnd",
	"Shell_SecondaryTrayWnd",
	"NotifyIconOverflowWindow",
	"TopLevelWindowForOverflowXamlIsland",
	"TaskListThumbnailWnd",
	"Progman",
	"WorkerW",
	"Windows.UI.Core.CoreWindow",
	"XamlExplorerHostIslandWindow",
	"Xaml_WindowedPopupClass",
	"#32768",
	"ForegroundStaging",
}

type activationRequest struct{ foreground uintptr }

// RequestActivation completes a user-initiated open's native activation.
// Before the window shows it waits for WM_SHOWWINDOW; afterwards it
// posts once to that window's thread, which owns keyboard focus.
func RequestActivation() {
	foreground, _, _ := procGetForegroundWindow.Call()
	pendingActivation.Store(&activationRequest{foreground: foreground})
	if hwnd := attached.Load(); hwnd != 0 {
		if visible, _, _ := procIsWindowVisible.Call(hwnd); visible != 0 {
			postActivation(hwnd)
		}
	}
}

func postActivation(hwnd uintptr) {
	if request := pendingActivation.Swap(nil); request != nil {
		procPostMessage.Call(hwnd, uintptr(msgActivate), request.foreground, 0)
	}
}

func isWindowActiveCandidate(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	if alive, _, _ := procIsWindow.Call(hwnd); alive == 0 {
		return false
	}
	if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
		return false
	}
	if minimized, _, _ := procIsIconic.Call(hwnd); minimized != 0 {
		return false
	}
	return true
}

func isTransientShellClass(name string) bool {
	return slices.Contains(transientShellClasses, name)
}

func isTransientShellWindow(hwnd uintptr) bool {
	var buf [64]uint16
	n, _, _ := procGetClassName.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return false
	}
	return isTransientShellClass(syscall.UTF16ToString(buf[:n]))
}

// shouldActivate allows completing activation when the launching foreground
// is unchanged, had no window, dismissed itself (Start Menu, search, popup,
// quick launcher, installer), or was a Windows shell surface. When a live
// normal application window was captured and the user switched to another
// window before reveal, activation is skipped so focus is not stolen.
func shouldActivate(hwnd, current, captured uintptr) bool {
	if current == hwnd || current == captured || captured == 0 {
		return true
	}
	if !isWindowActiveCandidate(captured) {
		return true
	}
	return isTransientShellWindow(captured)
}

func trySetForeground(hwnd uintptr) bool {
	ok, _, _ := procSetForegroundWindow.Call(hwnd)
	if ok == 0 {
		return false
	}
	current, _, _ := procGetForegroundWindow.Call()
	return current == hwnd
}

func attachAndSetForeground(hwnd, current uintptr) bool {
	ownThread, _, _ := procGetWindowThreadPID.Call(hwnd, 0)
	frontThread, _, _ := procGetWindowThreadPID.Call(current, 0)
	if frontThread == 0 || frontThread == ownThread {
		return false
	}
	joined, _, _ := procAttachThreadInput.Call(ownThread, frontThread, 1)
	if joined == 0 {
		return false
	}
	defer procAttachThreadInput.Call(ownThread, frontThread, 0)
	procBringWindowToTop.Call(hwnd)
	ok := trySetForeground(hwnd)
	procSetActiveWindow.Call(hwnd)
	procSetFocus.Call(hwnd)
	return ok
}

func sendAltKey(flags uint32) {
	input := kbdInput{kind: inputKeyboard, vk: vkMenu, flag: flags}
	procSendInput.Call(1, uintptr(unsafe.Pointer(&input)), unsafe.Sizeof(input))
}

func altUnlockAndSetForeground(hwnd, current uintptr) bool {
	if state, _, _ := procGetAsyncKeyState.Call(vkMenu); state&0x8000 != 0 {
		return false
	}
	sendAltKey(keyeventfExtendedKey)
	defer sendAltKey(keyeventfExtendedKey | keyeventfKeyUp)
	procBringWindowToTop.Call(hwnd)
	if trySetForeground(hwnd) {
		return true
	}
	return attachAndSetForeground(hwnd, current)
}

func forceForeground(hwnd, current uintptr) {
	procBringWindowToTop.Call(hwnd)
	if trySetForeground(hwnd) {
		return
	}
	if current == 0 {
		current, _, _ = procGetForegroundWindow.Call()
	}
	if current == 0 || current == hwnd {
		return
	}
	if attachAndSetForeground(hwnd, current) {
		return
	}
	if altUnlockAndSetForeground(hwnd, current) {
		return
	}
	procSwitchToThisWindow.Call(hwnd, 1)
}

// activateWindow runs on the window's thread after nsgo has shown it.
// A delayed image must not take focus if the user has since switched
// apps. Windows can reject nsgo's plain SetForegroundWindow under its
// foreground lock timeout or after a transient launcher closes; escalate
// only for this explicit launch/open and restore keyboard focus.
func activateWindow(hwnd, foreground uintptr) {
	current, _, _ := procGetForegroundWindow.Call()
	if !shouldActivate(hwnd, current, foreground) {
		return
	}
	// A second launch's open event can arrive before nsgo's restore batch.
	if minimized, _, _ := procIsIconic.Call(hwnd); minimized != 0 {
		procShowWindow.Call(hwnd, swRestore)
	} else if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
		procShowWindow.Call(hwnd, swShow)
	}
	if current != hwnd {
		forceForeground(hwnd, current)
	}
	// Showing or raising an already-active window does not restore a
	// missing keyboard focus. Do this explicitly on its owning thread.
	procSetActiveWindow.Call(hwnd)
	procSetFocus.Call(hwnd)
}
