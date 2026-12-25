package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/OUBIGFA/FreeView/internal/settings"
)

// Use a real JPEG larger than the viewport. Returning encoded bytes to nsgo
// would allocate the full image and fail these display-size assertions.
func photoFile(t *testing.T, dir, name string) string {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, 2400, 1600))
	for y := range 1600 {
		for x := range 2400 {
			m.SetRGBA(x, y, color.RGBA{180, 90, 90, 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// The ICC tag is synthetic, so the expected increase in the P3 red channel
// is independent of the decoder and requires no copyrighted photo fixture.
func TestJPEGColorPolicySurvivesCacheAndSettings(t *testing.T) {
	dir := t.TempDir()
	path := photoFile(t, dir, "a.jpg")
	photoFile(t, dir, "b.jpg")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	profile := synthProfile("FreeView test P3", [3][3]float64{{0.5151, 0.2412, -0.0011}, {0.2920, 0.6922, 0.0419}, {0.1571, 0.0666, 0.7841}}, 2.2)
	payload := append([]byte("ICC_PROFILE\x00\x01\x01"), profile...)
	segment := binary.BigEndian.AppendUint16([]byte{0xff, 0xe2}, uint16(len(payload)+2))
	tagged := append(append(append([]byte{}, data[:2]...), segment...), payload...)
	if err := os.WriteFile(path, append(tagged, data[2:]...), 0o600); err != nil {
		t.Fatal(err)
	}
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(path))
	app.WaitUntil(2*time.Second, func() bool { return v.img.Get().item.Path == path })
	app.Post(func() {
		p := v.slots[v.front.Get()].Get().Pixels
		if p == nil || p.RGBAAt(10, 10).R <= 190 {
			t.Error("fitted JPEG missed P3 conversion")
		}
		v.show(1)
	})
	app.Settle()
	app.WaitUntil(2*time.Second, func() bool { return v.img.Get().item.Name == "b.jpg" })
	app.Post(func() { v.update(func(c *settings.Config) { c.ColorManagement = false }); v.show(0) })
	app.Settle()
	app.WaitUntil(2*time.Second, func() bool {
		p := v.slots[v.front.Get()].Get().Pixels
		return v.img.Get().item.Path == path && p != nil && p.RGBAAt(10, 10).R < 185
	})
	app.Post(func() { v.update(func(c *settings.Config) { c.ColorManagement = true }) })
	app.Settle()
	app.WaitUntil(2*time.Second, func() bool {
		p := v.slots[v.front.Get()].Get().Pixels
		return p != nil && p.RGBAAt(10, 10).R > 190
	})
}

func TestJPEGOrientationAndResizeRequestEnoughPixels(t *testing.T) {
	path := photoFile(t, t.TempDir(), "rotated.jpg")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// EXIF IFD0: one SHORT Orientation=6 (90 degrees clockwise).
	exif := []byte{'E', 'x', 'i', 'f', 0, 0, 'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, 6, 0, 0, 0, 0, 0, 0, 0}
	segment := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(exif)+2))
	data = append(append(append(append([]byte{}, data[:2]...), segment...), exif...), data[2:]...)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(path))
	app.WaitUntil(2*time.Second, func() bool { return v.img.Get().item.Path == path })
	app.Post(func() {
		p := v.slots[v.front.Get()].Get().Pixels
		if p == nil {
			t.Fatal("rotated JPEG has no pixels")
		}
		if v.rotate.Get() != 90 || p.Rect.Dx() != 600 || p.Rect.Dy() != 400 {
			t.Errorf("incorrect rotated fit: pixels=%v rotation=%d", p.Bounds(), v.rotate.Get())
		}
		v.viewport.Set(core.Size{Width: 1200, Height: 900})
	})
	app.Settle()
	app.WaitUntil(2*time.Second, func() bool {
		p := v.slots[v.front.Get()].Get().Pixels
		return p != nil && p.Rect.Dx() == 900 && p.Rect.Dy() == 600
	})
}

func TestJPEGObsoleteRefinementCannotReplaceNewSelection(t *testing.T) {
	dir := t.TempDir()
	a := photoFile(t, dir, "a.jpg")
	photoFile(t, dir, "b.jpg")
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(a))
	app.WaitUntil(2*time.Second, func() bool { return v.img.Get().item.Path == a })
	app.Post(func() { v.run(settings.ZoomOriginal, nil); v.show(1) })
	app.Settle()
	app.WaitUntil(2*time.Second, func() bool { return v.img.Get().item.Name == "b.jpg" })
	// Advance the delayed zoom callback after leaving its image.
	app.Advance(time.Second)
	app.Post(func() {
		p := v.slots[v.front.Get()].Get().Pixels
		if v.img.Get().item.Name != "b.jpg" || p == nil || p.Rect.Dx() > 850 {
			t.Error("old full-size refinement replaced the next picture")
		}
	})
	app.Settle()
}

func TestJPEGDisplaySizeAndOriginalZoom(t *testing.T) {
	path := photoFile(t, t.TempDir(), "large.jpg")
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(path))
	// No synthetic native load events: the actual decoder must deliver pixels.
	app.WaitUntil(2*time.Second, func() bool { return v.img.Get().item.Path == path })
	app.Post(func() {
		p := v.slots[v.front.Get()].Get().Pixels
		if p == nil || p.Rect.Dx() > 850 || p.Rect.Dy() > 650 {
			t.Error("fit view retained full-size pixels")
		}
		if v.img.Get().pic.Width != 2400 || v.img.Get().pic.Height != 1600 {
			t.Error("fit decoding lost original dimensions")
		}
		v.run(settings.ZoomOriginal, nil)
	})
	app.Settle()
	app.WaitUntil(3*time.Second, func() bool {
		p := v.slots[v.front.Get()].Get().Pixels
		return p != nil && p.Rect.Dx() == 2400 && p.Rect.Dy() == 1600
	})
	app.Post(func() {
		if p := v.slots[v.front.Get()].Get().Pixels.RGBAAt(100, 100); p.R < 175 || p.R > 185 || p.A != 255 {
			t.Errorf("decoded colors changed: %v", p)
		}
	})
	app.Settle()
}

func TestJPEGNavigationReusesPreparedPixels(t *testing.T) {
	dir := t.TempDir()
	a := photoFile(t, dir, "a.jpg")
	photoFile(t, dir, "b.jpg")
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(a))
	app.WaitUntil(2*time.Second, func() bool { return v.img.Get().item.Path == a })
	var first *image.RGBA
	app.Post(func() { first = v.slots[v.front.Get()].Get().Pixels; v.show(1) })
	app.Settle()
	app.WaitUntil(2*time.Second, func() bool { return v.img.Get().item.Name == "b.jpg" })
	app.Post(func() {
		v.show(0)
		if v.img.Get().item.Path != a || v.slots[v.front.Get()].Get().Pixels != first || first == nil {
			t.Error("cached JPEG did not immediately reuse the prepared pixels")
		}
	})
	app.Settle()
}

func TestJPEGInvalidICCStillDisplaysPixels(t *testing.T) {
	path := photoFile(t, t.TempDir(), "bad-profile.jpg")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	payload := append([]byte("ICC_PROFILE\x00\x01\x01"), bytes.Repeat([]byte{0x42}, 128)...)
	segment := binary.BigEndian.AppendUint16([]byte{0xff, 0xe2}, uint16(len(payload)+2))
	data = append(append(append(append([]byte{}, data[:2]...), segment...), payload...), data[2:]...)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(path))
	app.WaitUntil(2*time.Second, func() bool { return v.img.Get().item.Path == path })
	app.Post(func() {
		if v.img.Get().err != nil || v.slots[v.front.Get()].Get().Pixels == nil {
			t.Error("invalid optional ICC prevented displaying a valid JPEG")
		}
	})
	app.Settle()
}

func TestJPEGArchiveAndClipboardKeepOriginalResolution(t *testing.T) {
	dir := t.TempDir()
	path := photoFile(t, dir, "photo.jpg")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	zw := zip.NewWriter(&packed)
	entry, err := zw.Create("photo.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "photos.zip")
	if err := os.WriteFile(archive, packed.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(archive))
	app.WaitUntil(2*time.Second, func() bool { return v.img.Get().item.Name == "photo.jpg" })
	app.Key("ctrl+c")
	app.WaitUntil(3*time.Second, func() bool { return len(app.ClipboardImage) > 0 })
	img, _, err := image.DecodeConfig(bytes.NewReader(app.ClipboardImage))
	if err != nil {
		t.Fatal(err)
	}
	if img.Width != 2400 || img.Height != 1600 {
		t.Errorf("clipboard copied fitted preview: %dx%d", img.Width, img.Height)
	}
	app.Post(func() {
		p := v.slots[v.front.Get()].Get().Pixels
		if p == nil || p.Rect.Dx() > 850 {
			t.Error("clipboard replaced the fitted display with a full-size image")
		}
	})
	app.Settle()
}

func TestClampBitmapSizeAndFeatureLevels(t *testing.T) {
	cases := []struct {
		w, h, limit int
		wantW, wantH int
	}{
		{2400, 1600, 16384, 2400, 1600},
		{16384, 7654, 16384, 16384, 7654},
		{16498, 7654, 16384, 16384, 7601},
		{7654, 16498, 16384, 7601, 16384},
		{32768, 1000, 16384, 16384, 500},
		{1200, 30000, 16384, 655, 16384},
		{20000, 1, 16384, 16384, 1},
		{16498, 7654, 8192, 8192, 3801},
	}
	for _, tc := range cases {
		gotW, gotH := clampBitmapSize(tc.w, tc.h, tc.limit)
		if gotW != tc.wantW || gotH != tc.wantH {
			t.Errorf("clampBitmapSize(%d, %d, %d) = %dx%d, want %dx%d", tc.w, tc.h, tc.limit, gotW, gotH, tc.wantW, tc.wantH)
		}
		if !fitsDisplayBitmap(gotW, gotH, tc.limit) {
			t.Errorf("clamped %dx%d still exceeds limit %d", gotW, gotH, tc.limit)
		}
	}
	if fitsDisplayBitmap(16498, 7654, 16384) {
		t.Error("fitsDisplayBitmap accepted width above limit")
	}
	levelCases := []struct {
		level uint32
		want  int
	}{
		{0xc100, 16384},
		{0xb000, 16384},
		{0xa100, 8192},
		{0xa000, 8192},
		{0x9300, 4096},
		{0x9100, 2048},
	}
	for _, tc := range levelCases {
		if got := maxBitmapSideForFeatureLevel(tc.level); got != tc.want {
			t.Errorf("maxBitmapSideForFeatureLevel(0x%X) = %d, want %d", tc.level, got, tc.want)
		}
	}
}

func oversizedPNGFile(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetRGBA(x, y, color.RGBA{40, 120, 210, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOversizedPNGDisplaysWithinBitmapLimit(t *testing.T) {
	dir := t.TempDir()
	wide := oversizedPNGFile(t, dir, "wide.png", 16498, 16)
	tall := oversizedPNGFile(t, dir, "tall.png", 16, 16498)

	app, v := inspectViewer(t)
	app.Post(func() { v.update(func(c *settings.Config) { c.SmoothZoom = false }) })
	app.Settle()
	app.DropFiles("id:viewport", fileURI(wide))
	app.WaitUntil(5*time.Second, func() bool {
		return v.img.Get().item.Path == wide && v.rasters[v.front.Get()].cancel == nil
	})
	limit := displayBitmapLimit()
	app.Post(func() {
		s := v.img.Get()
		if s.pic.Width != 16498 || s.pic.Height != 16 {
			t.Fatalf("metadata lost original size: %dx%d", s.pic.Width, s.pic.Height)
		}
		p := v.slots[v.front.Get()].Get().Pixels
		if p == nil || p.Rect.Dx() > limit || p.Rect.Dy() > limit || p.Rect.Dx() != limit {
			t.Fatalf("wide smooth=off bitmap=%v limit=%d", p, limit)
		}
	})
	app.Settle()

	// Clipboard must still export the unscaled original resolution.
	app.Key("ctrl+c")
	app.WaitUntil(5*time.Second, func() bool { return len(app.ClipboardImage) > 0 })
	copied, _, err := image.DecodeConfig(bytes.NewReader(app.ClipboardImage))
	if err != nil {
		t.Fatal(err)
	}
	if copied.Width != 16498 || copied.Height != 16 {
		t.Fatalf("clipboard scaled oversized original: %dx%d", copied.Width, copied.Height)
	}

	// Smooth zoom on + 100% zoom on tall oversized image must also clamp.
	app.Post(func() {
		v.update(func(c *settings.Config) { c.SmoothZoom = true })
		v.open(tall)
	})
	app.Settle()
	app.WaitUntil(5*time.Second, func() bool {
		return v.img.Get().item.Path == tall && v.rasters[v.front.Get()].cancel == nil
	})
	app.Post(func() { v.zoomTo(1, v.center()) })
	app.Settle()
	app.WaitUntil(5*time.Second, func() bool {
		p := v.slots[v.front.Get()].Get().Pixels
		return p != nil && p.Rect.Dy() == limit && v.rasters[v.front.Get()].cancel == nil
	})
	app.Post(func() {
		p := v.slots[v.front.Get()].Get().Pixels
		if p == nil || p.Rect.Dx() > limit || p.Rect.Dy() > limit {
			t.Fatalf("tall 100%% bitmap=%v limit=%d", p, limit)
		}
	})
	app.Settle()
}

func TestOversizedAnimationClampsPlaybackFrames(t *testing.T) {
	dir := t.TempDir()
	palette := color.Palette{color.RGBA{30, 80, 160, 255}, color.RGBA{200, 90, 40, 255}}
	frame0 := image.NewPaletted(image.Rect(0, 0, 16498, 4), palette)
	frame1 := image.NewPaletted(image.Rect(0, 0, 16498, 4), palette)
	for i := range frame1.Pix {
		frame1.Pix[i] = 1
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, &gif.GIF{
		Image: []*image.Paletted{frame0, frame1},
		Delay: []int{5, 5},
	}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "wide.gif")
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(path))
	app.WaitUntil(5*time.Second, func() bool {
		return v.img.Get().item.Path == path && v.extras.player != nil
	})
	limit := displayBitmapLimit()
	app.Post(func() {
		p := v.slots[v.front.Get()].Get().Pixels
		if p == nil || p.Rect.Dx() > limit || p.Rect.Dy() > limit {
			t.Fatalf("oversized animation frame=%v limit=%d", p, limit)
		}
	})
	app.Settle()
}
