//go:build windows

package thumbs

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Exercise the actual upstream preview pane on a private desktop. No registry
// writes, current-desktop windows, Explorer restarts or real pointer input.
func TestBundledPreviewPaneOnPrivateDesktop(t *testing.T) {
	dir := os.Getenv("FREEVIEW_DESIGN_RUNTIME")
	if dir == "" {
		t.Skip("requires verified upstream runtime")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user := windows.NewLazySystemDLL("user32.dll")
	old, _, _ := user.NewProc("GetThreadDesktop").Call(uintptr(windows.GetCurrentThreadId()))
	name := windows.StringToUTF16Ptr("FreeView-preview-test")
	desk, _, err := user.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x10000000, 0)
	if desk == 0 {
		t.Fatal(err)
	}
	defer user.NewProc("CloseDesktop").Call(desk)
	if ok, _, err := user.NewProc("SetThreadDesktop").Call(desk); ok == 0 {
		t.Fatal(err)
	}
	defer user.NewProc("SetThreadDesktop").Call(old)
	hr, _, _ := coInitializeEx.Call(0, coinitApartment)
	if hr != 0 && hr != 1 {
		t.Fatal(hresult(hr))
	}
	defer coUninitialize.Call()
	class := windows.StringToUTF16Ptr("STATIC")
	parent, _, err := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0, 0x80000000, 0, 0, 256, 256, 0, 0, 0, 0)
	if parent == 0 {
		t.Fatal(err)
	}
	defer user.NewProc("DestroyWindow").Call(parent)
	user.NewProc("ShowWindow").Call(parent, 5)
	module, err := windows.LoadLibraryEx(filepath.Join(dir, "FreeViewDesign.dll"), 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		t.Fatal(err)
	}
	proc, err := windows.GetProcAddress(module, "DllGetClassObject")
	if err != nil {
		t.Fatal(err)
	}
	clsid := guid{0x59a93a62, 0xcb9e, 0x45b5, [8]byte{0x86, 0x2d, 0x1a, 0x91, 0xb0, 0x0a, 0x85, 0xfb}}
	iidFactory := guid{1, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidInit := guid{0xb824b49d, 0x22ac, 0x4161, [8]byte{0xac, 0x8a, 0x99, 0x16, 0xe8, 0xfa, 0x3f, 0x7f}}
	iidPreview := guid{0x8895b1c6, 0xb41f, 0x4c1c, [8]byte{0xa5, 0x62, 0x0d, 0x56, 0x42, 0x50, 0x83, 0x6f}}
	var factory, init, preview com
	hr, _, _ = syscall.SyscallN(proc, uintptr(unsafe.Pointer(&clsid)), uintptr(unsafe.Pointer(&iidFactory)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 {
		t.Fatal(hresult(hr))
	}
	defer call(factory, 2)
	if err = call(factory, 3, 0, uintptr(unsafe.Pointer(&iidInit)), uintptr(unsafe.Pointer(&init))); err != nil {
		t.Fatal(err)
	}
	defer call(init, 2)
	data := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><rect width="64" height="64" fill="red"/></svg>`)
	stream, _, _ := windows.NewLazySystemDLL("shlwapi.dll").NewProc("SHCreateMemStream").Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	if stream == 0 {
		t.Fatal("no stream")
	}
	defer call(com(unsafe.Pointer(stream)), 2)
	if err = call(init, 3, stream, 0); err != nil {
		t.Fatal(err)
	}
	if err = call(init, 0, uintptr(unsafe.Pointer(&iidPreview)), uintptr(unsafe.Pointer(&preview))); err != nil {
		t.Fatal(err)
	}
	defer call(preview, 2)
	rect := [4]int32{0, 0, 256, 256}
	if err = call(preview, 3, parent, uintptr(unsafe.Pointer(&rect))); err != nil {
		t.Fatal(err)
	}
	if err = call(preview, 5); err != nil {
		t.Fatal(err)
	}
	defer call(preview, 6)
	child, _, _ := user.NewProc("GetWindow").Call(parent, 5)
	if child == 0 {
		t.Fatal("preview pane did not create child window")
	}
	screen, _, _ := user.NewProc("GetDC").Call(child)
	defer user.NewProc("ReleaseDC").Call(child, screen)
	// Upstream implements WM_PAINT, not WM_PRINTCLIENT. Paint its real
	// private-desktop window before checking the surface's centre pixel.
	user.NewProc("RedrawWindow").Call(child, 0, 0, 0x101)
	pixel, _, _ := gdi32.NewProc("GetPixel").Call(screen, 128, 128)
	if pixel&255 < 220 || pixel>>8&255 > 40 || pixel>>16&255 > 40 {
		t.Fatalf("preview pane did not paint content: %06x", pixel)
	}
	if err = call(preview, 6); err != nil {
		t.Fatal(err)
	}
	if alive, _, _ := user.NewProc("IsWindow").Call(child); alive != 0 {
		t.Fatal("Unload left preview window alive")
	}
}
