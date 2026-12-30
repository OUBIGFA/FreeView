package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"golang.org/x/image/bmp"

	"github.com/OUBIGFA/FreeView/internal/catalog"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

// inspectViewer keeps all state access on the engine through App.Post.
func inspectViewer(t *testing.T, options ...nsgotest.Option) (*nsgotest.App, *viewer) {
	t.Helper()
	t.Setenv("APPDATA", t.TempDir())
	var v *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newViewer(cx)
		return v.render(cx)
	}, append([]nsgotest.Option{nsgotest.Size(800, 600)}, options...)...)
	t.Cleanup(func() { waitViewerSettingsSaved(t, app, v) })
	return app, v
}

// Finish the UI's save queue before TempDir cleanup, including failed tests.
// Otherwise Windows can remove a directory during its final atomic save.
func waitViewerSettingsSaved(t *testing.T, app *nsgotest.App, v *viewer) {
	t.Helper()
	var saved <-chan struct{}
	app.Post(func() { saved = v.configSaved })
	app.Settle()
	if saved == nil {
		return
	}
	select {
	case <-saved:
	case <-time.After(time.Second):
		t.Error("settings write did not complete before cleanup")
	}
}

func TestCopyDecodedImagePreservesPixels(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 32, 24))
	img.SetRGBA(4, 5, color.RGBA{R: 255, A: 255})
	var data bytes.Buffer
	if err := bmp.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "copy.bmp")
	if err := os.WriteFile(path, data.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	app := start(t)
	app.DropFiles("id:viewport", fileURI(path))
	app.Key("i")
	waitInfo(t, app, "copy.bmp")
	app.Key("ctrl+c")
	app.WaitUntil(time.Second, func() bool { return len(app.ClipboardImage) > 0 })
	got, err := png.Decode(bytes.NewReader(app.ClipboardImage))
	if err != nil {
		t.Fatal(err)
	}
	if got.Bounds() != img.Bounds() || color.RGBAModel.Convert(got.At(4, 5)) != img.At(4, 5) {
		t.Fatalf("clipboard pixels changed: bounds=%v pixel=%v", got.Bounds(), got.At(4, 5))
	}
}

func TestEmptyCatalogDiscardsPendingDecode(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {40, 30}})
	empty := &catalog.Catalog{Dir: t.TempDir()}
	app, v := inspectViewer(t)
	v.rasterSlots <- struct{}{}
	v.rasterSlots <- struct{}{}
	defer func() { <-v.rasterSlots; <-v.rasterSlots }()
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "a.png")))
	app.WaitUntil(time.Second, func() bool { return !v.next.src.Empty() })
	app.Post(func() {
		slot := v.nextSlot
		seq := v.rasters[slot].seq
		v.setCatalog(empty, 0)
		v.finishRaster(slot, seq, image.NewRGBA(image.Rect(0, 0, 40, 30)), nil)
		if !v.img.Get().src.Empty() || !v.slots[slot].Get().Empty() {
			t.Error("the old decode reappeared in an empty folder")
		}
	})
	app.Settle()
}

func TestPrefetchAndNavigationShareOneRead(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {40, 30}, "b.png": {40, 30}})
	cat, _, err := catalog.Open(context.Background(), dir, catalog.Order{})
	if err != nil {
		t.Fatal(err)
	}
	app, v := inspectViewer(t)
	app.Post(func() {
		v.cat = cat
		v.count.Set(2)
		v.prefetch(0) // loop's left and right neighbor are both b.png
		job := v.reads[cat.Items[1].Path]
		v.show(1) // user requests the same image before read completion
		if job == nil || v.reads[cat.Items[1].Path] != job || job.selection != v.loadSeq {
			t.Error("navigation must take over the existing prefetch")
		}
	})
	app.Settle()
}

func TestPrefetchSkipsLargePhotoshopDocuments(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {40, 30}, "c.png": {40, 30}})
	cat, _, err := catalog.Open(context.Background(), dir, catalog.Order{})
	if err != nil {
		t.Fatal(err)
	}
	large := catalog.Item{Name: "large.PSB", Path: filepath.Join(dir, "large.PSB"), Size: 3 << 30}
	cat.Items = append(cat.Items, large)
	app, v := inspectViewer(t)
	app.Post(func() {
		v.cat = cat
		v.count.Set(len(cat.Items))
		v.prefetch(0)
		if v.reads[large.Path] != nil || v.reads[cat.Items[1].Path] == nil {
			t.Error("prefetch should only load the small neighbor")
		}
	})
	app.Settle()
}

func TestMoveToSameFolderKeepsImage(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {40, 30}, "b.png": {40, 30}})
	app := startWith(t, func(c *settings.Config) { c.TargetFolder = dir; c.ShowInfo = true })
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "a.png")))
	waitInfo(t, app, "a.png\n1 / 2")
	app.Key("f8")
	waitMessage(t, app, "Moved to "+dir)
	if got := infoContents(app); !strings.Contains(got, "a.png\n1 / 2") {
		t.Fatalf("moving into its own folder changed the view: %s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.png")); err != nil {
		t.Fatal(err)
	}
}

func TestRemovingEarlierFileKeepsCurrentImage(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {40, 30}, "b.png": {40, 30}, "c.png": {40, 30}})
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "c.png")))
	app.Key("i")
	waitInfo(t, app, "c.png\n3 / 3")
	// A move/delete requested earlier can finish after the user navigates.
	app.Post(func() { v.dropItem(filepath.Join(dir, "a.png")) })
	app.Settle()
	loadImages(app)
	if got := infoContents(app); !strings.Contains(got, "c.png\n2 / 2") {
		t.Fatalf("completion of an earlier file operation changed the current image: %s", got)
	}
}

func TestDisablingSmoothZoomHidesExistingResult(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {1600, 1200}})
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "a.png")))
	app.Key("i")
	waitInfo(t, app, "a.png")
	app.Post(func() { v.update(func(c *settings.Config) { c.SmoothZoom = false }) })
	app.Settle()
	app.WaitUntil(2*time.Second, func() bool {
		p := v.slots[v.front.Get()].Get().Pixels
		return p != nil && p.Rect.Dx() == 1600 && p.Rect.Dy() == 1200
	})

	// The profile cannot be removed while the asynchronous settings write
	// is still creating its replacement file.
	select {
	case <-v.configSaved:
	case <-time.After(3 * time.Second):
		t.Fatal("settings write did not finish")
	}
}

func TestRapidSettingsChangesPersistTheLatest(t *testing.T) {
	app, v := inspectViewer(t)
	var path string
	app.Post(func() {
		path = v.cfgPath
		for i := range 30 {
			v.update(func(c *settings.Config) { c.SlideshowSeconds = float64(i + 1) })
		}
	})
	app.Settle()
	if path == "" {
		t.Fatal("settings path was not initialized")
	}
	select {
	case <-v.configSaved:
	case <-time.After(3 * time.Second):
		t.Fatal("settings writes did not finish")
	}
	got, err := settings.Load(path)
	if err != nil || got.SlideshowSeconds != 30 {
		t.Fatalf("last settings: interval=%v err=%v", got.SlideshowSeconds, err)
	}
	app.Settle()
	if app.Exists("id:message") {
		t.Fatalf("saving settings reported a failure: %s", app.Find("id:message").Text)
	}
}

func TestCanceledEnhancementsDoNotRun(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var ran atomic.Bool
	background(ctx, func() { ran.Store(true) })
	// A live marker submitted after cancellation must still get a worker.
	done := make(chan struct{})
	background(context.Background(), func() { close(done) })
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("workers are blocked")
	}
	if ran.Load() {
		t.Error("canceled enhancement still ran")
	}
}

func TestFilmstripRequestsSurviveNavigation(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {40, 30}, "b.png": {40, 30}})
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "a.png")))
	app.Key("i")
	waitInfo(t, app, "a.png")
	// Hold both workers so the requests remain queued across the commit.
	for range heavyWorkers {
		select {
		case heavy <- struct{}{}:
		case <-time.After(time.Second):
			t.Fatal("workers did not become idle")
		}
	}
	released := false
	defer func() {
		if !released {
			for range heavyWorkers {
				<-heavy
			}
		}
	}()
	app.Key("t")
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 590})
	app.WaitFor("id:strip-1", time.Second)
	app.Press("id:strip-1")
	waitInfo(t, app, "b.png")
	for range heavyWorkers {
		<-heavy
	}
	released = true
	app.WaitUntil(3*time.Second, func() bool { return len(v.extras.thumbs) == 2 })
}

// With the strip on but hidden, its thumbnails are made once the image
// stays shown, so opening the strip finds them.
func TestHiddenStripPrefetchesThumbnails(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {40, 30}, "b.png": {40, 30}, "c.png": {40, 30}})
	app, v := inspectViewer(t)
	app.Post(func() { v.update(func(c *settings.Config) { c.Filmstrip = true }) })
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "b.png")))
	app.Key("i")
	waitInfo(t, app, "b.png")
	app.WaitUntil(5*time.Second, func() bool {
		var n int
		app.Post(func() { n = len(v.extras.thumbs) })
		app.Settle()
		return n == 3
	})
	if app.Exists("id:filmstrip") {
		t.Fatal("the strip showed without the mouse at the bottom")
	}
}

// The bottom trigger height decides how far above the bottom edge the
// pointer opens the strip.
func TestBottomTriggerHeightOpensTheStrip(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {40, 30}, "b.png": {40, 30}})
	app, v := inspectViewer(t)
	app.Post(func() { v.update(func(c *settings.Config) { c.Filmstrip = true }) })
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "a.png")))
	app.Key("i")
	waitInfo(t, app, "a.png")
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 559})
	app.Advance(time.Second)
	if app.Exists("id:filmstrip") {
		t.Fatal("41 points above the bottom opened the strip")
	}
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 560})
	app.WaitFor("id:filmstrip", time.Second)
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 300})
	app.Advance(time.Second)
	app.Post(func() { v.update(func(c *settings.Config) { c.BottomTrigger = 80 }) })
	app.Settle()
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 540})
	app.WaitFor("id:filmstrip", 5*time.Second)
}

// A design file's thumbnail carries its type's icon; a photo's does not.
func TestDesignThumbnailsShowTheirTypeIcon(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {40, 30}})
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="30"><rect width="40" height="30" fill="red"/></svg>`
	if err := os.WriteFile(filepath.Join(dir, "b.svg"), []byte(svg), 0o644); err != nil {
		t.Fatal(err)
	}
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "a.png")))
	app.Key("i")
	waitInfo(t, app, "a.png")
	app.Key("t")
	app.WaitFor("id:strip-1", 5*time.Second)
	if app.Exists("id:strip-badge-0") {
		t.Fatal("a PNG thumbnail has a type icon")
	}
	app.WaitUntil(5*time.Second, func() bool {
		var icon bool
		app.Post(func() { icon = v.extras.typeIcons[".svg"] != nil })
		app.Settle()
		return icon && app.Exists("id:strip-badge-1")
	})
}
