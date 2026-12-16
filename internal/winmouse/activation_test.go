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

func TestActivationFollowsDismissedLauncherWindow(t *testing.T) {
	onActivationDesktop(t, func(hwnd uintptr) {
		class, _ := syscall.UTF16PtrFromString("STATIC")
		launcher, _, err := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0,
			0x80000000, 0, 0, 120, 80, 0, 0, 0, 0)
		if launcher == 0 {
			t.Fatal(err)
		}
		user32.NewProc("ShowWindow").Call(launcher, swShow)
		user32.NewProc("DestroyWindow").Call(launcher)
		user32.NewProc("SetFocus").Call(0)

		activateWindow(hwnd, launcher)
		focus, _, _ := user32.NewProc("GetFocus").Call()
		if focus != hwnd {
			t.Fatalf("focus=%d, want %d after dismissed launcher", focus, hwnd)
		}
	})
}

func TestActivationFollowsHiddenLauncherWindow(t *testing.T) {
	onActivationDesktop(t, func(hwnd uintptr) {
		class, _ := syscall.UTF16PtrFromString("STATIC")
		launcher, _, err := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0,
			0x80000000, 0, 0, 120, 80, 0, 0, 0, 0)
		if launcher == 0 {
			t.Fatal(err)
		}
		defer user32.NewProc("DestroyWindow").Call(launcher)
		user32.NewProc("SetFocus").Call(0)

		activateWindow(hwnd, launcher)
		focus, _, _ := user32.NewProc("GetFocus").Call()
		if focus != hwnd {
			t.Fatalf("focus=%d, want %d after hidden launcher", focus, hwnd)
		}
	})
}

func TestTransientShellClasses(t *testing.T) {
	for _, cls := range []string{"Shell_TrayWnd", "Progman", "WorkerW", "Windows.UI.Core.CoreWindow", "Xaml_WindowedPopupClass", "#32768"} {
		if !isTransientShellClass(cls) {
			t.Fatalf("%q should be classified as transient shell", cls)
		}
	}
	for _, cls := range []string{"CabinetWClass", "Chrome_WidgetWin_1", "STATIC", "NsgoWindow"} {
		if isTransientShellClass(cls) {
			t.Fatalf("%q should not be classified as transient shell", cls)
		}
	}
}

func TestKeyboardInputLayoutSize(t *testing.T) {
	want := uintptr(40)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		want = 28
	}
	if got := unsafe.Sizeof(kbdInput{}); got != want {
		t.Fatalf("sizeof(kbdInput) = %d, want %d", got, want)
	}
}

func TestAttachHandleActivatesOnFirstShow(t *testing.T) {
	onActivationDesktop(t, func(visible uintptr) {
		class, _ := syscall.UTF16PtrFromString("STATIC")
		hidden, _, err := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0,
			0x80000000, 0, 0, 200, 100, 0, 0, 0, 0)
		if hidden == 0 {
			t.Fatal(err)
		}
		defer user32.NewProc("DestroyWindow").Call(hidden)

		prevAttached := attached.Swap(0)
		prevOriginal := original.Swap(0)
		prevReport := report
		pendingActivation.Store(nil)
		defer func() {
			if orig := original.Load(); orig != 0 {
				procSetWindowLongPtr.Call(hidden, gwlpWndProc, orig)
			}
			attached.Store(prevAttached)
			original.Store(prevOriginal)
			report = prevReport
			pendingActivation.Store(nil)
		}()

		RequestActivation()
		if err := AttachHandle(hidden, func(Button) {}); err != nil {
			t.Fatalf("AttachHandle: %v", err)
		}
		if pendingActivation.Load() == nil {
			t.Fatal("pending activation was consumed while window was still hidden")
		}

		user32.NewProc("SetFocus").Call(0)
		procShowWindow.Call(hidden, swShow)
		// Clear focus again to prove the queued msgActivate from WM_SHOWWINDOW restores it.
		user32.NewProc("SetFocus").Call(0)
		var message struct {
			hwnd    uintptr
			msg     uint32
			wParam  uintptr
			lParam  uintptr
			time    uint32
			pt      [2]int32
			private uint32
		}
		peek := user32.NewProc("PeekMessageW")
		dispatch := user32.NewProc("DispatchMessageW")
		for range 32 {
			ok, _, _ := peek.Call(uintptr(unsafe.Pointer(&message)), hidden, 0, 0, 1)
			if ok == 0 {
				break
			}
			dispatch.Call(uintptr(unsafe.Pointer(&message)))
		}
		active, _, _ := user32.NewProc("GetActiveWindow").Call()
		focus, _, _ := user32.NewProc("GetFocus").Call()
		if active != hidden || focus != hidden {
			t.Fatalf("active=%d focus=%d, want %d after WM_SHOWWINDOW activation", active, focus, hidden)
		}
		_ = visible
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
