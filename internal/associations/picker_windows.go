package associations

import (
	"errors"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	ole32           = windows.NewLazySystemDLL("ole32.dll")
	createInstance  = ole32.NewProc("CoCreateInstance")
	allowForeground = ole32.NewProc("CoAllowSetForegroundWindow")
)

// Chromium's base/win/default_apps_util.cc uses this undocumented interface
// to show the system's per-extension chooser without opening a sample file.
// Keep the Windows Settings link available if the interface is absent.
type openWithLauncher struct{ vtable *[4]uintptr }

func newLauncher() (*openWithLauncher, error) {
	class, err := windows.GUIDFromString(readDefault(registry.LOCAL_MACHINE,
		`SOFTWARE\Microsoft\Windows\CurrentVersion\OpenWith`, "OpenWithLauncher"))
	if err != nil {
		return nil, err
	}
	iid := windows.GUID{Data1: 0x6a283fe2, Data2: 0xecfa, Data3: 0x4599, Data4: [8]byte{0x91, 0xc4, 0xe8, 0x09, 0x57, 0x13, 0x7b, 0x26}}
	var launcher *openWithLauncher
	hr, _, _ := createInstance.Call(uintptr(unsafe.Pointer(&class)), 0, windows.CLSCTX_LOCAL_SERVER,
		uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&launcher)))
	if int32(hr) < 0 {
		return nil, syscall.Errno(uint32(hr))
	}
	return launcher, nil
}

func (l *openWithLauncher) release() {
	syscall.SyscallN(l.vtable[2], uintptr(unsafe.Pointer(l)))
}

func (l *openWithLauncher) choose(owner uintptr, ext *uint16) error {
	// Best effort, as in Chromium. Windows can still display the picker
	// even if it does not give the COM server foreground rights.
	allowForeground.Call(uintptr(unsafe.Pointer(l)), 0)
	const defaultForExtension = 0x2004
	hr, _, _ := syscall.SyscallN(l.vtable[3], uintptr(unsafe.Pointer(l)), owner, uintptr(unsafe.Pointer(ext)), defaultForExtension)
	if int32(hr) < 0 {
		return syscall.Errno(uint32(hr))
	}
	return nil
}

func freeViewHandler(id, registeredID string) bool {
	return id != "" && (strings.EqualFold(id, registeredID) || strings.EqualFold(id, `Applications\FreeView.exe`))
}

// ChooseDefault waits for the user's choice on a worker thread. A successful
// Launch alone does not mean that the user selected FreeView.
func ChooseDefault(owner uintptr, ext string) (bool, error) {
	if len(ext) < 2 || ext[0] != '.' || strings.ContainsAny(ext[1:], `./\:`) {
		return false, errors.ErrUnsupported
	}
	name, err := windows.UTF16PtrFromString(ext)
	if err != nil {
		return false, err
	}
	registeredID := readDefault(registry.CURRENT_USER, capabilities+`\FileAssociations`, ext)
	isDefault := func() bool { return freeViewHandler(queryString(ext, assocProgID), registeredID) }
	if isDefault() {
		return true, nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err != nil && err != syscall.Errno(windows.S_FALSE) {
		return false, err
	}
	defer windows.CoUninitialize()
	launcher, err := newLauncher()
	if err != nil {
		return false, err
	}
	defer launcher.release()
	if err := launcher.choose(owner, name); err != nil {
		if err == syscall.Errno(0x800704c7) { // HRESULT_FROM_WIN32(ERROR_CANCELLED)
			return false, nil
		}
		return false, err
	}
	// Shell association notifications can arrive just after the dialog closes.
	for range 5 {
		if isDefault() {
			return true, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return isDefault(), nil
}
