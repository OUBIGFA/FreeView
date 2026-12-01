//go:build windows

package winmouse

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

// Test activation with real Win32 windows on a private desktop. The
// user's desktop is never switched and no physical input is generated.
func TestActivationRestoresKeyboardFocus(t *testing.T) {
	onActivationDesktop(t, func(hwnd uintptr) {
		user32.NewProc("SetFocus").Call(0)
		activateWindow(hwnd, 0)
		active, _, _ := user32.NewProc("GetActiveWindow").Call()
		focus, _, _ := user32.NewProc("GetFocus").Call()
		if active != hwnd || focus != hwnd {
			t.Fatalf("active=%d focus=%d, want window %d for both", active, focus, hwnd)
		}
	})
}

func TestActivationDoesNotFollowAChangedForeground(t *testing.T) {
	onActivationDesktop(t, func(hwnd uintptr) {
		user32.NewProc("SetFocus").Call(0)
		// A private desktop has no foreground. A nonzero captured window
		// therefore represents a request whose foreground has since changed.
		activateWindow(hwnd, hwnd)
		focus, _, _ := user32.NewProc("GetFocus").Call()
		if focus != 0 {
			t.Fatal("an outdated open request took the keyboard focus")
		}
	})
}

func TestActivationRestoresMinimizedWindow(t *testing.T) {
	onActivationDesktop(t, func(hwnd uintptr) {
		user32.NewProc("ShowWindow").Call(hwnd, 6)
		activateWindow(hwnd, 0)
		minimized, _, _ := user32.NewProc("IsIconic").Call(hwnd)
		focus, _, _ := user32.NewProc("GetFocus").Call()
		if minimized != 0 || focus != hwnd {
			t.Fatalf("minimized=%d focus=%d, want restored window %d", minimized, focus, hwnd)
		}
	})
}

func onActivationDesktop(t *testing.T, run func(uintptr)) {
	t.Helper()
	// Win32 may create thread-owned helper windows during activation.
	// Let Go retire this test's OS thread when its goroutine exits, so a
	// later test never reuses a thread that cannot change desktops.
	runtime.LockOSThread()
	tid, _, _ := kernel32.NewProc("GetCurrentThreadId").Call()
	previous, _, _ := user32.NewProc("GetThreadDesktop").Call(tid)
	name, _ := syscall.UTF16PtrFromString(fmt.Sprintf("FreeView-activation-%d-%d", os.Getpid(), tid))
	desk, _, err := user32.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x10000000, 0)
	if desk == 0 {
		t.Fatal(err)
	}
	defer user32.NewProc("CloseDesktop").Call(desk)
	if ok, _, err := user32.NewProc("SetThreadDesktop").Call(desk); ok == 0 {
		t.Fatal(err)
	}
	defer user32.NewProc("SetThreadDesktop").Call(previous)
	class, _ := syscall.UTF16PtrFromString("STATIC")
	hwnd, _, err := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0,
		0x80000000, 0, 0, 200, 100, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer user32.NewProc("DestroyWindow").Call(hwnd)
	user32.NewProc("ShowWindow").Call(hwnd, 5)
	run(hwnd)
}
