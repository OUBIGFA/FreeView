package main

import (
	"image"
	"os"
	"path/filepath"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/OUBIGFA/FreeView/internal/picture"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

// Start the ordinary file path before nsgo initializes DirectWrite and D3D.
// No scope or monitor exists yet. Hand the result to the normal selection
// exactly once. A forwarded launch never waits for the worker to exit.
type launchPicture struct {
	path    string
	slots   chan struct{}
	ready   chan struct{}
	pic     picture.Picture
	err     error
	request rasterRequest
	pixels  *image.RGBA
}

func prepareLaunch(path string, cfg settings.Config, width, height float64) *launchPicture {
	l := &launchPicture{path: path, ready: make(chan struct{}), slots: make(chan struct{}, 2)}
	l.slots <- struct{}{}
	go func() {
		defer close(l.ready)
		defer func() { <-l.slots }()
		data, err := os.ReadFile(path)
		if err != nil {
			l.err = err
			return
		}
		l.pic, l.err = picture.Prepare(data, filepath.Base(path))
		if l.err != nil || !rasterPicture(l.pic) || animatedPicture(l.pic) ||
			cfg.ColorManagement && needsTransform(l.pic.Data) {
			return // playback and monitor conversion need the live viewer
		}
		r := fittedRequest(l.pic, cfg, width, height)
		// Avoid a second GPU capability probe before the window is ready.
		// A large original or a different DPI is handled by scheduleRaster.
		if max(r.w, r.h) > minSafeDisplayBitmapSide || width <= 0 || height <= 0 {
			return
		}
		l.request = r
		l.pixels, l.err = picture.DecodeDisplay(l.pic, r.w, r.h)
	}()
	return l
}

// Seed the same decoded slot a normal read would use. The original bytes
// remain in the file cache for zoom, clipboard and export.
func (v *viewer) adoptLaunch(l *launchPicture) {
	if l.pixels == nil || l.request.manage != v.cfg.Get().ColorManagement {
		return
	}
	src := core.ImageSource{Data: l.pic.Data, Pixels: l.pic.Pixels}
	k := v.spareSlot(src)
	v.clearSlot(k)
	v.slotSource[k] = src
	v.rasters[k].request = l.request
	v.slots[k].Set(core.ImageSource{Pixels: l.pixels})
	v.ready[k] = true
	v.slotBytes[k] = int64(len(l.pixels.Pix)) * 2
}
