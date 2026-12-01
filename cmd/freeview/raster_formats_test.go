package main

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/OUBIGFA/FreeView/internal/settings"
	"github.com/blezek/tga"
	"github.com/xfmoulet/qoi"
	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
)

// All still formats must use prepared display pixels, retain original size,
// reuse the same decoded result on return, and restore detail at 100%.
func TestStillFormatsShareDisplayPipeline(t *testing.T) {
	m := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
	for y := range 1200 {
		for x := range 1600 {
			m.SetRGBA(x, y, color.RGBA{40, 120, 200, 255})
		}
	}
	encoders := map[string]func(*bytes.Buffer) error{
		"png":  func(b *bytes.Buffer) error { return png.Encode(b, m) },
		"bmp":  func(b *bytes.Buffer) error { return bmp.Encode(b, m) },
		"tiff": func(b *bytes.Buffer) error { return tiff.Encode(b, m, nil) },
		"gif":  func(b *bytes.Buffer) error { return gif.Encode(b, m, nil) },
		"tga":  func(b *bytes.Buffer) error { return tga.Encode(b, m) },
		"qoi":  func(b *bytes.Buffer) error { return qoi.Encode(b, m) },
	}
	for ext, encode := range encoders {
		t.Run(ext, func(t *testing.T) {
			var b bytes.Buffer
			if err := encode(&b); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "a."+ext)
			for _, name := range []string{"a.", "b."} {
				if err := os.WriteFile(filepath.Join(dir, name+ext), b.Bytes(), 0600); err != nil {
					t.Fatal(err)
				}
			}
			app, v := inspectViewer(t)
			app.DropFiles("id:viewport", fileURI(path))
			app.WaitUntil(3*time.Second, func() bool { return v.img.Get().item.Path == path && v.rasters[v.front.Get()].cancel == nil })
			var first *image.RGBA
			app.Post(func() {
				first = v.slots[v.front.Get()].Get().Pixels
				if first == nil || first.Rect.Dx() > 800 || first.Rect.Dy() > 600 {
					t.Error("still image retained full-size display pixels")
				}
				if p := v.cache[path]; p.Pixels != nil || p.Width != 1600 || p.Height != 1200 {
					t.Error("file cache holds expanded pixels or lost original dimensions")
				}
				v.show(1)
			})
			app.Settle()
			app.WaitUntil(3*time.Second, func() bool { return v.img.Get().item.Name == "b."+ext && v.rasters[v.front.Get()].cancel == nil })
			app.Post(func() {
				v.show(0)
				if v.img.Get().item.Path != path || v.slots[v.front.Get()].Get().Pixels != first {
					t.Error("return did not reuse prepared pixels")
				}
				v.run(settings.ZoomOriginal, nil)
			})
			app.Settle()
			app.WaitUntil(3*time.Second, func() bool {
				p := v.slots[v.front.Get()].Get().Pixels
				return p != nil && p.Rect.Dx() == 1600 && p.Rect.Dy() == 1200
			})
		})
	}
}
