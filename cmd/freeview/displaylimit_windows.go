//go:build windows

package main

import (
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

var (
	d3d11DLL          = syscall.NewLazyDLL("d3d11.dll")
	d3d11CreateDevice = d3d11DLL.NewProc("D3D11CreateDevice")

	displayLimitOnce  sync.Once
	displayLimitCache atomic.Int32
)

func init() {
	displayLimitCache.Store(defaultMaxDisplayBitmapSide)
}

func displayBitmapLimit() int {
	return int(displayLimitCache.Load())
}

// resolveDisplayBitmapLimit probes the active Direct3D 11 feature level once
// from a background worker when a decode request exceeds the FL 9_1 floor.
func resolveDisplayBitmapLimit(w, h int) int {
	if w <= minSafeDisplayBitmapSide && h <= minSafeDisplayBitmapSide {
		return displayBitmapLimit()
	}
	displayLimitOnce.Do(func() {
		displayLimitCache.Store(int32(queryDisplayBitmapLimit()))
	})
	return displayBitmapLimit()
}

func queryDisplayBitmapLimit() int {
	if err := d3d11CreateDevice.Find(); err != nil {
		return defaultMaxDisplayBitmapSide
	}
	const (
		d3dDriverHardware = 1
		d3dDriverWARP     = 5
		d3dBGRASupport    = 0x20
		d3dSDKVersion     = 7
	)
	for _, driver := range []uintptr{d3dDriverHardware, d3dDriverWARP} {
		var level uint32
		hr, _, _ := d3d11CreateDevice.Call(0, driver, 0, d3dBGRASupport, 0, 0, d3dSDKVersion,
			0, uintptr(unsafe.Pointer(&level)), 0)
		if int32(hr) >= 0 && level != 0 {
			return maxBitmapSideForFeatureLevel(level)
		}
	}
	return defaultMaxDisplayBitmapSide
}
