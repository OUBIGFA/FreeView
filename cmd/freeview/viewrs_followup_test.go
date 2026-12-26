package main

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/OUBIGFA/FreeView/internal/associations"
	"github.com/OUBIGFA/FreeView/internal/catalog"
	"github.com/OUBIGFA/FreeView/internal/imageedit"
	"github.com/OUBIGFA/FreeView/internal/meta"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

func solidPNG(t *testing.T, width, height int, fill color.RGBA) []byte {
	t.Helper()
	pixels := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			pixels.SetRGBA(x, y, fill)
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, pixels); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func writeWorkImage(t *testing.T, dir, name string, width, height int, fill color.RGBA) workSource {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), solidPNG(t, width, height, fill), 0o600); err != nil {
		t.Fatal(err)
	}
	return followupSource(dir, name)
}

func followupSource(dir, name string) workSource {
	return workSource{
		cat:  &catalog.Catalog{Dir: dir},
		item: catalog.Item{Name: name, Path: filepath.Join(dir, name)},
	}
}

func TestEditorCropRotationAndSaveCopy(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	dir := t.TempDir()
	source := writeWorkImage(t, dir, "source.png", 8, 4, color.RGBA{R: 220, G: 80, B: 40, A: 255})
	original, err := os.ReadFile(source.item.Path)
	if err != nil {
		t.Fatal(err)
	}

	var model *editorModel
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		viewer := newViewer(cx)
		model = newEditorModel(cx, viewer, source)
		model.load()
		return model.render(cx)
	}, nsgotest.Size(1040, 720))
	app.WaitUntil(5*time.Second, func() bool {
		return model != nil && model.previewBase != nil && model.preview.Get() != nil && !model.loading.Get()
	})

	view, bitmap := app.Find("id:editor-preview").Bounds(), app.Find("id:editor-image").Bounds()
	if bitmap.Origin.X-view.Origin.X != editorInset || bitmap.Origin.Y-view.Origin.Y != editorInset ||
		view.Size.Width-bitmap.Size.Width != 2*editorInset || view.Size.Height-bitmap.Size.Height != 2*editorInset {
		t.Fatalf("crop and image must share the same inset: %v %v", view, bitmap)
	}
	app.Drag("id:editor-preview", core.Point{X: 100, Y: 50})
	app.WaitUntil(2*time.Second, func() bool {
		crop := model.options.Get().Crop
		return crop != imageedit.FullCrop()
	})
	app.Press("id:editor-crop-reset")
	app.WaitUntil(2*time.Second, func() bool {
		return model.options.Get().Crop == imageedit.FullCrop()
	})

	app.Press("id:editor-rotate-right")
	app.WaitUntil(3*time.Second, func() bool {
		pixels := model.preview.Get()
		return model.options.Get().Rotate == 90 && pixels != nil && pixels.Rect.Dx() == 4 && pixels.Rect.Dy() == 8
	})

	chosen := filepath.Join(dir, "source.png")
	var saves []nsgotest.FileSave
	app.SaveFile = func(request nsgotest.FileSave) string {
		saves = append(saves, request)
		return chosen
	}
	app.Press("id:editor-save")
	app.WaitUntil(3*time.Second, func() bool {
		status := model.status.Get()
		return !model.saving.Get() && status.Err && status.Text != ""
	})
	unchanged, err := os.ReadFile(source.item.Path)
	if err != nil || !bytes.Equal(unchanged, original) {
		t.Fatalf("rejected save changed the source: %v", err)
	}
	if len(saves) != 1 || saves[0].Name != "source-edited.png" || saves[0].Start != dir {
		t.Fatalf("save request = %+v", saves)
	}

	chosen = filepath.Join(dir, "copy.png")
	app.Press("id:editor-save")
	app.WaitUntil(3*time.Second, func() bool {
		status := model.status.Get()
		return !model.saving.Get() && status.Text != "" && !status.Err
	})
	encoded, err := os.ReadFile(chosen)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Bounds().Dx() != 4 || decoded.Bounds().Dy() != 8 {
		t.Fatalf("saved bounds = %v", decoded.Bounds())
	}
}

func TestExportWritesNewFilesAndReportsPartialFailure(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	dir := t.TempDir()
	red := writeWorkImage(t, dir, "red.png", 30, 20, color.RGBA{R: 220, A: 255})
	if err := os.WriteFile(filepath.Join(dir, "bad.png"), []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := followupSource(dir, "bad.png")
	blue := writeWorkImage(t, dir, "blue.png", 16, 8, color.RGBA{B: 220, A: 255})
	out := t.TempDir()
	sentinel := []byte("keep this file")
	if err := os.WriteFile(filepath.Join(out, "red.png"), sentinel, 0o600); err != nil {
		t.Fatal(err)
	}

	originalDecode := decodeWorkImage
	originalPreview := decodeWorkPreview
	var mu sync.Mutex
	var decoded []string
	record := func(name string) {
		mu.Lock()
		decoded = append(decoded, name)
		mu.Unlock()
	}
	decodeWorkImage = func(data []byte, name string) (*image.RGBA, error) {
		record(name)
		return originalDecode(data, name)
	}
	decodeWorkPreview = func(data []byte, name string, maxSide int) (*image.RGBA, error) {
		record(name)
		return originalPreview(data, name, maxSide)
	}
	t.Cleanup(func() {
		decodeWorkImage = originalDecode
		decodeWorkPreview = originalPreview
	})

	var model *exportModel
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		model = newExportModel(cx, newViewer(cx), []workSource{red, bad, blue}, 0)
		return model.render(cx)
	}, nsgotest.Size(960, 680))
	app.Post(func() {
		model.folder.Set(out)
		model.maxSide.Set(10)
	})
	app.Press("id:export-all")
	app.WaitUntil(2*time.Second, func() bool { return model.selectedCount() == 3 })
	app.Press("id:export-start")
	app.WaitUntil(5*time.Second, func() bool {
		progress := model.progress.Get()
		return !model.busy.Get() && progress.Done == 3 && progress.Total == 3
	})
	status := model.status.Get()
	if !status.Err || !strings.Contains(status.Text, "bad.png") {
		t.Fatalf("partial failure status = %+v", status)
	}
	mu.Lock()
	gotOrder := append([]string(nil), decoded...)
	mu.Unlock()
	if strings.Join(gotOrder, ",") != "red.png,bad.png,blue.png" {
		t.Fatalf("decode order = %v", gotOrder)
	}
	if got, _ := os.ReadFile(filepath.Join(out, "red.png")); !bytes.Equal(got, sentinel) {
		t.Fatalf("existing file was overwritten: %q", got)
	}
	variants, err := filepath.Glob(filepath.Join(out, "red*.png"))
	if err != nil || len(variants) != 2 {
		t.Fatalf("new-file variants = %v, %v", variants, err)
	}
	for _, name := range []string{"red (2).png", "blue.png"} {
		data, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		pixels, err := png.Decode(bytes.NewReader(data))
		if err != nil || max(pixels.Bounds().Dx(), pixels.Bounds().Dy()) != 10 {
			t.Fatalf("%s bounds or decode failed: %v, %v", name, pixels, err)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "bad.png")); !os.IsNotExist(err) {
		t.Fatalf("failed image left an output: %v", err)
	}
}

func TestExportCancelsBetweenImages(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	dir := t.TempDir()
	first := writeWorkImage(t, dir, "a.png", 12, 8, color.RGBA{R: 120, A: 255})
	second := writeWorkImage(t, dir, "b.png", 12, 8, color.RGBA{G: 120, A: 255})
	out := t.TempDir()

	originalDecode := decodeWorkImage
	var started atomic.Bool
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	decodeWorkImage = func(data []byte, name string) (*image.RGBA, error) {
		if name == "a.png" {
			started.Store(true)
			<-releaseCh
		}
		return originalDecode(data, name)
	}
	t.Cleanup(func() {
		release()
		decodeWorkImage = originalDecode
	})

	var model *exportModel
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		model = newExportModel(cx, newViewer(cx), []workSource{first, second}, 0)
		model.folder.Set(out)
		return model.render(cx)
	}, nsgotest.Size(960, 680))
	app.Press("id:export-all")
	app.Press("id:export-start")
	app.WaitUntil(2*time.Second, func() bool { return started.Load() })
	app.Press("id:export-cancel")
	release()
	app.WaitUntil(5*time.Second, func() bool { return !model.busy.Get() })
	if got := model.status.Get(); got.Err || got.Text == "" {
		t.Fatalf("canceled status = %+v", got)
	}
	if _, err := os.Stat(filepath.Join(out, "a.png")); err != nil {
		t.Fatalf("image in progress was not completed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "b.png")); !os.IsNotExist(err) {
		t.Fatalf("canceled export continued to the next image: %v", err)
	}
}

func TestPrintPreviewSelectionAndInjectedJob(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	dir := t.TempDir()
	landscape := writeWorkImage(t, dir, "wide.png", 40, 20, color.RGBA{R: 180, G: 80, B: 40, A: 255})
	portrait := writeWorkImage(t, dir, "tall.png", 20, 40, color.RGBA{B: 80, G: 100, R: 180, A: 255})

	var mu sync.Mutex
	var requests []printRequest
	run := func(request printRequest, progress func(int, int)) (bool, error) {
		mu.Lock()
		requests = append(requests, request)
		mu.Unlock()
		progress(1, len(request.Sources))
		progress(len(request.Sources), len(request.Sources))
		return true, nil
	}
	originalPrint := runSystemPrint
	runSystemPrint = run
	t.Cleanup(func() { runSystemPrint = originalPrint })

	var model *printModel
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		model = newPrintModel(cx, newViewer(cx), []workSource{landscape, portrait}, 1)
		model.loadPreview()
		return model.render(cx)
	}, nsgotest.Size(1080, 720))
	app.WaitUntil(5*time.Second, func() bool {
		pixels := model.preview.Get()
		return !model.loading.Get() && pixels != nil && pixels.Rect.Dx() < pixels.Rect.Dy() && model.previewSize.Get().Width > 0
	})
	if model.landscape() {
		t.Fatal("portrait preview did not choose portrait orientation")
	}
	page, _ := model.pagePreview()
	if ratio := page.Height / page.Width; ratio < 1.38 || ratio > 1.45 {
		t.Fatalf("portrait page ratio = %v", ratio)
	}

	app.Press("id:print-all")
	app.WaitUntil(5*time.Second, func() bool {
		pixels := model.preview.Get()
		return model.selectedCount() == 2 && model.previewIndex.Get() == 0 && pixels != nil && pixels.Rect.Dx() > pixels.Rect.Dy()
	})
	if !model.landscape() {
		t.Fatal("landscape first selection did not choose landscape orientation")
	}
	app.Press("id:print-next")
	app.WaitUntil(3*time.Second, func() bool { return !model.loading.Get() && model.pageNumber() == 2 && model.preview.Get() != nil })
	if model.landscape() || model.selectedCount() != 2 {
		t.Fatal("preview did not change to the second page independently of selection")
	}
	app.Press("id:print-previous")
	app.WaitUntil(3*time.Second, func() bool { return !model.loading.Get() && model.pageNumber() == 1 && model.landscape() })
	landscapePage, _ := model.pagePreview()
	if ratio := landscapePage.Width / landscapePage.Height; ratio < 1.38 || ratio > 1.45 {
		t.Fatalf("landscape page ratio = %v", ratio)
	}
	app.Post(func() {
		model.fill.Set(true)
		model.paper.Set("letter")
		model.margin.Set(0)
	})
	app.Settle()
	_, fullContent := model.pagePreview()
	app.Post(func() { model.margin.Set(18) })
	app.Settle()
	_, narrowContent := model.pagePreview()
	if narrowContent.Width >= fullContent.Width || narrowContent.Height >= fullContent.Height {
		t.Fatalf("margin did not inset content: full %+v, narrow %+v", fullContent, narrowContent)
	}
	app.Post(func() { model.orientation.Set("portrait") })
	app.Settle()
	if model.landscape() {
		t.Fatal("forced portrait was ignored")
	}
	app.Post(func() { model.orientation.Set("auto") })
	app.Settle()

	app.Press("id:print-start")
	app.WaitUntil(5*time.Second, func() bool {
		progress := model.progress.Get()
		return !model.busy.Get() && progress.Done == 2 && progress.Total == 2 && model.status.Get().Text != ""
	})
	mu.Lock()
	if len(requests) != 1 {
		mu.Unlock()
		t.Fatalf("print calls = %d", len(requests))
	}
	request := requests[0]
	mu.Unlock()
	if !request.Fill || request.Paper != "letter" || request.MarginMM != 18 || request.Orientation != "auto" || len(request.Sources) != 2 ||
		request.Sources[0].item.Name != "wide.png" || request.Sources[1].item.Name != "tall.png" {
		t.Fatalf("print request = %+v", request)
	}
	if !strings.Contains(model.status.Get().Text, "2") {
		t.Fatalf("print status = %q", model.status.Get().Text)
	}

	runSystemPrint = func(printRequest, func(int, int)) (bool, error) { return false, nil }
	app.Post(model.start)
	app.WaitUntil(3*time.Second, func() bool {
		return !model.busy.Get() && model.progress.Get().Total == 0 && model.status.Get().Text == ""
	})
}

func TestDefaultAppsSearchBeforeOpeningCategory(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	originalRead := readDefaultApps
	var lookups atomic.Int32
	readDefaultApps = func([]string) []associations.Entry {
		if lookups.Add(1) == 1 {
			return []associations.Entry{}
		}
		return []associations.Entry{{Extension: ".png", Application: "Photos"}}
	}
	t.Cleanup(func() { readDefaultApps = originalRead })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return preferences{v: newViewer(cx)}.Render(cx)
	}, nsgotest.Size(820, 560), nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "en"}))
	app.Type("id:settings-search", "Default apps")
	app.WaitUntil(2*time.Second, func() bool {
		return app.Exists("id:default-apps-refresh") && strings.Contains(strings.Join(app.Texts(), " "), "Nothing matches")
	})
	app.Press("id:default-apps-refresh")
	app.WaitFor("id:default-app-extension-png", 2*time.Second)
	app.Press("id:settings-nav-default-apps")
	if !app.Exists("id:default-app-extension-png") || lookups.Load() != 2 {
		t.Fatal("opening Default apps did not reuse the refreshed search results")
	}
}

func TestDefaultAppsSnapshotAndSingleSettingsAction(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	var lookups atomic.Int32
	originalRead := readDefaultApps
	readDefaultApps = func([]string) []associations.Entry {
		if lookups.Add(1) > 1 {
			return []associations.Entry{{Extension: ".jpg", Application: "Photos"}}
		}
		return []associations.Entry{
			{Extension: ".avif"},
			{Extension: ".jpg", Application: "Photos"},
			{Extension: ".png", Application: "Paint"},
			{Extension: ".bmp", Application: "Photos"},
		}
	}
	t.Cleanup(func() { readDefaultApps = originalRead })

	urls := make(chan string, 2)
	originalLaunch := launchBrowser
	launchBrowser = func(url string) error {
		urls <- url
		return nil
	}
	t.Cleanup(func() { launchBrowser = originalLaunch })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return preferences{v: newViewer(cx)}.Render(cx)
	}, nsgotest.Size(820, 560), nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "zh-Hans"}))
	if got := lookups.Load(); got != 0 {
		t.Fatalf("initial association lookups = %d", got)
	}
	app.Press("id:settings-nav-files")
	app.Settle()
	if app.Exists("id:default-apps-open") || lookups.Load() != 0 {
		t.Fatal("Files still includes or queries default apps")
	}
	app.Press("id:settings-nav-default-apps")
	jpg := app.WaitFor("id:default-app-extension-jpg", 3*time.Second)
	bmp := app.Find("id:default-app-extension-bmp")
	if bmp.Parent.ID != jpg.Parent.ID || bmp.Frame.Origin.X+bmp.Frame.Size.Width+8 > jpg.Frame.Origin.X {
		t.Fatal("extensions for the same app must be grouped, sorted and spaced apart")
	}
	if texts := strings.Join(app.Texts(), " "); !strings.Contains(texts, "Photos 2 种格式") || strings.Index(texts, "未设置") < strings.Index(texts, "Paint") {
		t.Fatalf("missing format count or unassigned formats not last: %s", texts)
	}
	app.Type("id:settings-search", ".JPG")
	app.WaitFor("id:default-app-extension-jpg", time.Second)
	if app.Exists("id:default-app-extension-bmp") || app.Exists("id:default-app-extension-png") {
		t.Fatal("an extension search included unrelated formats")
	}
	app.Press("id:settings-nav-browse")
	app.Press("id:settings-nav-general")
	app.Settle()
	if got := lookups.Load(); got != 1 {
		t.Fatalf("navigation repeated association lookup: %d", got)
	}
	app.Type("id:settings-search", "Photos")
	app.WaitFor("id:default-apps-open", 2*time.Second)
	if !app.Exists("id:default-app-extension-bmp") || !app.Exists("id:default-app-extension-jpg") || app.Exists("id:default-app-extension-png") {
		t.Fatal("search by app name lost or mixed file associations")
	}
	if app.Exists("id:default-app-open-jpg") {
		t.Fatal("default app row repeats the settings action")
	}
	if got := lookups.Load(); got != 1 {
		t.Fatalf("search repeated association lookup: %d", got)
	}
	select {
	case url := <-urls:
		t.Fatalf("opening preferences launched %q before a press", url)
	default:
	}
	app.Press("id:default-apps-open")
	select {
	case url := <-urls:
		if url != associations.SettingsURL() || core.CheckURL(url) != nil {
			t.Fatalf("settings URL = %q", url)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("default apps action did not open Windows Settings")
	}
	select {
	case url := <-urls:
		t.Fatalf("default apps action launched a second URL %q", url)
	case <-time.After(50 * time.Millisecond):
	}
	app.Press("id:default-apps-refresh")
	app.WaitUntil(2*time.Second, func() bool { return lookups.Load() == 2 && !app.Exists("id:default-app-extension-bmp") })
	if !app.Exists("id:default-app-extension-jpg") {
		t.Fatal("refresh lost the matching extension")
	}
}

func TestGPSButtonOpensMapOnlyWhenPressed(t *testing.T) {
	urls := make(chan string, 2)
	originalLaunch := launchBrowser
	launchBrowser = func(url string) error {
		urls <- url
		return nil
	}
	t.Cleanup(func() { launchBrowser = originalLaunch })

	dir := t.TempDir()
	pngData := pngWithChunk(t, solidPNG(t, 20, 12, color.RGBA{R: 80, G: 120, B: 160, A: 255}), "eXIf", gpsTIFF())
	if info := meta.Read(pngData); len(info.Fields) == 0 {
		t.Fatalf("GPS fixture did not produce metadata: %+v", info)
	}
	path := filepath.Join(dir, "map.png")
	if err := os.WriteFile(path, pngData, 0o600); err != nil {
		t.Fatal(err)
	}
	app := start(t)
	app.DropFiles("id:viewport", fileURI(path))
	app.Key("i")
	app.WaitFor("id:open-map", 5*time.Second)
	select {
	case url := <-urls:
		t.Fatalf("showing metadata launched %q", url)
	default:
	}
	b, panel := app.Find("id:open-map").Bounds(), app.Find("id:info-panel").Bounds()
	if b.Origin.X+b.Size.Width > panel.Origin.X+panel.Size.Width-8 {
		t.Fatalf("map button outside panel %v %v", b, panel)
	}
	app.Press("id:open-map")
	select {
	case url := <-urls:
		if !strings.Contains(url, "https://www.openstreetmap.org/") || !strings.Contains(url, "mlat=31.23") || !strings.Contains(url, "mlon=121.47") {
			t.Fatalf("map URL = %q", url)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("map button launched no URL")
	}
	select {
	case url := <-urls:
		t.Fatalf("map button launched a second URL %q", url)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestWorkActionsFollowRasterSupport(t *testing.T) {
	app, viewer := inspectViewer(t)
	app.Post(func() {
		for _, action := range []settings.Action{settings.Edit, settings.Export, settings.Print} {
			if !viewer.actionDisabled(action) {
				t.Errorf("%s was enabled without an image", action)
			}
		}
	})
	app.Settle()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pixel.png"), solidPNG(t, 16, 12, color.RGBA{R: 180, A: 255}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "vector.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="12"><rect width="16" height="12" fill="red"/></svg>`), 0o600); err != nil {
		t.Fatal(err)
	}
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "pixel.png")))
	app.WaitUntil(5*time.Second, func() bool {
		shown := viewer.img.Get()
		return shown.item.Name == "pixel.png" && shown.err == nil
	})
	app.Post(func() {
		for _, action := range []settings.Action{settings.Edit, settings.Export, settings.Print} {
			if viewer.actionDisabled(action) {
				t.Errorf("%s was disabled for a raster image", action)
			}
		}
	})
	app.Settle()
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "vector.svg")))
	app.WaitUntil(5*time.Second, func() bool {
		loadImages(app)
		return viewer.img.Get().item.Name == "vector.svg" && viewer.img.Get().err == nil
	})
	app.Settle()
	app.Post(func() {
		if sources, index := viewer.catalogWorkSources(); len(sources) != 0 || index >= 0 {
			t.Error("shortcut on a vector must not process another file")
		}
		for _, action := range []settings.Action{settings.Edit, settings.Export, settings.Print} {
			if !viewer.actionDisabled(action) {
				t.Errorf("%s was enabled for an SVG document", action)
			}
		}
	})
	app.Settle()
}

func pngWithChunk(t *testing.T, base []byte, kind string, body []byte) []byte {
	t.Helper()
	if len(base) < 12 {
		t.Fatal("invalid PNG")
	}
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	chunk = append(chunk, kind...)
	chunk = append(chunk, body...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(append([]byte(kind), body...)))
	out := append([]byte(nil), base[:len(base)-12]...)
	out = append(out, chunk...)
	return append(out, base[len(base)-12:]...)
}

func gpsTIFF() []byte {
	out := []byte{'I', 'I', 42, 0, 8, 0, 0, 0}
	out = binary.LittleEndian.AppendUint16(out, 1)
	out = binary.LittleEndian.AppendUint16(out, 0x8825)
	out = binary.LittleEndian.AppendUint16(out, 4)
	out = binary.LittleEndian.AppendUint32(out, 1)
	out = binary.LittleEndian.AppendUint32(out, 26)
	out = binary.LittleEndian.AppendUint32(out, 0)

	out = binary.LittleEndian.AppendUint16(out, 4)
	out = binary.LittleEndian.AppendUint16(out, 1)
	out = binary.LittleEndian.AppendUint16(out, 2)
	out = binary.LittleEndian.AppendUint32(out, 2)
	out = append(out, 'N', 0, 0, 0)
	out = binary.LittleEndian.AppendUint16(out, 2)
	out = binary.LittleEndian.AppendUint16(out, 5)
	out = binary.LittleEndian.AppendUint32(out, 3)
	out = binary.LittleEndian.AppendUint32(out, 80)
	out = binary.LittleEndian.AppendUint16(out, 3)
	out = binary.LittleEndian.AppendUint16(out, 2)
	out = binary.LittleEndian.AppendUint32(out, 2)
	out = append(out, 'E', 0, 0, 0)
	out = binary.LittleEndian.AppendUint16(out, 4)
	out = binary.LittleEndian.AppendUint16(out, 5)
	out = binary.LittleEndian.AppendUint32(out, 3)
	out = binary.LittleEndian.AppendUint32(out, 104)
	out = binary.LittleEndian.AppendUint32(out, 0)

	for _, pair := range [][2]uint32{{31, 1}, {13, 1}, {50, 1}, {121, 1}, {28, 1}, {25, 1}} {
		out = binary.LittleEndian.AppendUint32(out, pair[0])
		out = binary.LittleEndian.AppendUint32(out, pair[1])
	}
	return out
}

func TestCropRatioAndRotatedFlip(t *testing.T) {
	rect := previewRect{Width: 800, Height: 400}
	got := dragCrop(1, 1, 0, 0, 1, rect)
	if got != (imageedit.Crop{Left: 0.5, Right: 1, Bottom: 1}) {
		t.Fatalf("backwards square drag = %+v", got)
	}
	t.Setenv("APPDATA", t.TempDir())
	var m *editorModel
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		m = newEditorModel(cx, newViewer(cx), workSource{})
		m.previewBase = image.NewRGBA(image.Rect(0, 0, 8, 4))
		m.preview.Set(m.previewBase)
		m.options.Set(imageedit.Options{Crop: got})
		m.loading.Set(false)
		return m.render(cx)
	}, nsgotest.Size(820, 560))
	app.Press("id:editor-rotate-right")
	app.Press("id:editor-flip-h")
	opts := m.options.Get()
	if opts.Rotate != 90 || opts.FlipH || !opts.FlipV || opts.Crop != (imageedit.Crop{Top: .5, Right: 1, Bottom: 1}) {
		t.Fatalf("rotated selection = %+v", opts)
	}
}

func TestPrintAndExportControlsFitSmallWindows(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	sources := []workSource{writeWorkImage(t, t.TempDir(), "example.png", 10, 12, color.RGBA{G: 99, A: 255})}
	for _, tc := range []struct {
		locale string
		dark   bool
	}{{"zh-Hans", false}, {"en", true}} {
		t.Run(tc.locale, func(t *testing.T) {
			env := nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: tc.locale, Dark: tc.dark})
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				model := newPrintModel(cx, newViewer(cx), sources, 0)
				model.loadPreview()
				return model.render(cx)
			}, nsgotest.Size(900, 600), env)
			app.WaitFor("id:print-image", 3*time.Second)
			edge := core.Points(301)
			for _, id := range []string{"print-paper", "print-margin", "print-orientation", "print-scale"} {
				b := app.Find("id:" + id).Bounds()
				if b.Origin.X < edge+8 || b.Origin.X+b.Size.Width > 900-16 || b.Size.Width < 80 {
					t.Fatalf("%s conflicts with another control or edge: %v", id, b)
				}
				edge = b.Origin.X + b.Size.Width
			}
			exportApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				m := newExportModel(cx, newViewer(cx), sources, 0)
				m.folder.Set(strings.Repeat("Long folder name ", 32))
				return m.render(cx)
			}, nsgotest.Size(760, 520), env)
			for _, id := range []string{"export-choose-folder", "export-size", "export-start"} {
				b := exportApp.Find("id:" + id).Bounds()
				if b.Origin.X < 340 || b.Origin.X+b.Size.Width > 744 || b.Size.Height < 20 {
					t.Fatalf("%s outside small window: %v", id, b)
				}
			}
		})
	}
}
