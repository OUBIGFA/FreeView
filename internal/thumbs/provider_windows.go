//go:build windows

package thumbs

import (
	"errors"
	"image"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Provider calls the unmodified ai-psd-thumbnails COM server directly, without
// registering it. The caller runs this in a disposable worker process: PDFium
// owns process-global state and must not be unloaded while that state is live.
func Provider(path string, data []byte, size int) (*image.RGBA, error) {
	clsid := guid{0x90e3822e, 0x5f70, 0x40bf, [8]byte{0x88, 0x4e, 0x77, 0x54, 0x47, 0x97, 0xad, 0x41}}
	return providerWithClass(path, data, "", size, clsid)
}

var bundledThumbnail = guid{0xc86cfac4, 0x676a, 0x4c90, [8]byte{0xa1, 0x98, 0x9a, 0xac, 0xa4, 0x90, 0x3f, 0x12}}

// ProviderFile uses the same seekable stream adapter as Explorer, even when
// the user hasn't registered FreeView's Explorer extension.
func ProviderFile(path, file string, size int) (*image.RGBA, error) {
	if !filepath.IsAbs(file) {
		return nil, errors.New("invalid design preview path")
	}
	return providerWithClass(path, nil, file, size, bundledThumbnail)
}

func providerWithClass(path string, data []byte, file string, size int, clsid guid) (*image.RGBA, error) {
	if !filepath.IsAbs(path) || (file == "" && len(data) == 0) || int64(len(data)) > 2<<30 || size < 1 || size > maxSize {
		return nil, errors.New("invalid design preview input")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := coInitializeEx.Call(0, coinitApartment)
	if hr != 0 && hr != 1 {
		return nil, hresult(hr)
	}
	defer coUninitialize.Call()
	module, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return nil, err
	}
	// Deliberately keep the module mapped until the worker exits (see above).
	factoryProc, err := windows.GetProcAddress(module, "DllGetClassObject")
	if err != nil {
		return nil, err
	}
	iidFactory := guid{1, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidInit := guid{0xb824b49d, 0x22ac, 0x4161, [8]byte{0xac, 0x8a, 0x99, 0x16, 0xe8, 0xfa, 0x3f, 0x7f}}
	iidThumb := guid{0xe357fccd, 0xa995, 0x4576, [8]byte{0xb0, 0x1f, 0x23, 0x46, 0x30, 0x15, 0x4e, 0x96}}
	var factory, init, provider com
	hr, _, _ = syscall.SyscallN(factoryProc, uintptr(unsafe.Pointer(&clsid)), uintptr(unsafe.Pointer(&iidFactory)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 {
		return nil, hresult(hr)
	}
	defer call(factory, 2)
	if err = call(factory, 3, 0, uintptr(unsafe.Pointer(&iidInit)), uintptr(unsafe.Pointer(&init))); err != nil {
		return nil, err
	}
	defer call(init, 2)
	shell := windows.NewLazySystemDLL("shlwapi.dll")
	var stream com
	if file != "" {
		name, err := windows.UTF16PtrFromString(file)
		if err != nil {
			return nil, err
		}
		// STGM_READ | STGM_SHARE_DENY_NONE
		hr, _, _ = shell.NewProc("SHCreateStreamOnFileEx").Call(uintptr(unsafe.Pointer(name)), 0x40, 0, 0, 0, uintptr(unsafe.Pointer(&stream)))
		if int32(hr) < 0 {
			return nil, hresult(hr)
		}
	} else {
		ptr, _, _ := shell.NewProc("SHCreateMemStream").Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
		runtime.KeepAlive(data)
		stream = com(unsafe.Pointer(ptr))
	}
	if stream == nil {
		return nil, errors.New("cannot create design preview stream")
	}
	defer call(stream, 2)
	if err = call(init, 3, uintptr(stream), 0); err != nil {
		return nil, err
	}
	if err = call(init, 0, uintptr(unsafe.Pointer(&iidThumb)), uintptr(unsafe.Pointer(&provider))); err != nil {
		return nil, err
	}
	defer call(provider, 2)
	var bitmap uintptr
	var alpha uint32
	if err = call(provider, 3, uintptr(size), uintptr(unsafe.Pointer(&bitmap)), uintptr(unsafe.Pointer(&alpha))); err != nil {
		return nil, err
	}
	if bitmap == 0 {
		return nil, errors.New("design preview returned no bitmap")
	}
	defer deleteObject.Call(bitmap)
	// WTSAT_ARGB means an entirely transparent bitmap must stay transparent.
	return bitmapPixels(bitmap, alpha == 2)
}
