//go:build windows

package picture

import (
	"image"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Only the application-local decoder is eligible. Development builds without
// the installer resources use the same WIC and Go paths as other formats.
var webpDecoder = sync.OnceValue(func() *windows.LazyProc {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	proc := windows.NewLazyDLL(filepath.Join(filepath.Dir(exe), "FreeViewWebP.dll")).NewProc("DecodeWebP")
	if proc.Find() != nil {
		return nil
	}
	return proc
})

func decodeWebP(data []byte, w, h int) *image.RGBA {
	proc := webpDecoder()
	if proc == nil || len(data) == 0 {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	ok, _, _ := proc.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)),
		uintptr(unsafe.Pointer(&img.Pix[0])), uintptr(len(img.Pix)), uintptr(w), uintptr(h))
	if ok == 0 {
		return nil
	}
	return img
}
