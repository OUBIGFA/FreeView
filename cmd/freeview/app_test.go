package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"go.yaml.in/yaml/v3"

	"github.com/OUBIGFA/FreeView/assets/branding"
	"github.com/OUBIGFA/FreeView/assets/icons/solar"
	"github.com/OUBIGFA/FreeView/internal/associations"
	"github.com/OUBIGFA/FreeView/internal/catalog"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

// TestMain also supplies the real app with a waiting browser for the
// private-desktop regression script, without opening the user's browser.
func TestMain(m *testing.M) {
	if path := os.Getenv("FREEVIEW_DESKTOP_BROWSER_LOG"); path != "" {
		runBrowserWaitDesktop(path)
		return
	}
	// UI tests do not depend on default applications installed on the
	// machine. The associations package tests cover the Windows reader.
	readDefaultApps = func([]string) []associations.Entry {
		return []associations.Entry{
			{Extension: ".jpg", Application: "Test Photos"},
			{Extension: ".png", Application: "Test Paint"},
		}
	}
	nsgotest.Main(m)
}

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func fileURI(p string) string {
	return (&url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(p)}).String()
}

// start runs the viewer with its preferences in a fresh profile.
func start(t *testing.T) *nsgotest.App {
	t.Setenv("APPDATA", t.TempDir())
	return nsgotest.Start(t, Root, nsgotest.Size(800, 600))
}

// loadImages reports that every image view decoded its source, as the
// platform does once it has: the one decoding the next image then shows
// it.
func loadImages(app *nsgotest.App) {
	for k := range imageViews {
		app.Load("id:image-"+strconv.Itoa(k), core.Size{Width: 1, Height: 1})
	}
}

func infoContents(app *nsgotest.App) string {
	var lines []string
	var collect func(*nsgotest.View)
	collect = func(view *nsgotest.View) {
		if view.Text != "" {
			lines = append(lines, view.Text)
		}
		for _, child := range view.Children {
			collect(child)
		}
	}
	collect(app.Find("id:info"))
	return strings.Join(lines, "\n")
}

// waitInfo waits for the information overlay to hold want, as the
// images to show decode.
func waitInfo(t *testing.T, app *nsgotest.App, want string) string {
	t.Helper()
	var got string
	app.WaitUntil(5*time.Second, func() bool {
		loadImages(app)
		if !app.Exists("id:info") || !app.Exists("id:info-facts") && !app.Exists("id:error") {
			return false
		}
		got = infoContents(app)
		return strings.Contains(got, want)
	})
	if !strings.Contains(got, want) {
		t.Fatalf("info = %q, want it to hold %q", got, want)
	}
	return got
}

func TestBrowsesAFolderWithKeysAndTheWheel(t *testing.T) {
	dir := t.TempDir()
	for name, size := range map[string][2]int{"a1.png": {400, 300}, "a2.png": {1600, 1200}, "a10.png": {100, 50}} {
		if err := os.WriteFile(filepath.Join(dir, name), pngOf(t, size[0], size[1]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	app := start(t)
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "a2.png")))
	app.Key("i")
	// Large images shrink to the 800 by 600 window by default.
	waitInfo(t, app, "a2.png\n2 / 3   1600 × 1200   50%")

	app.Key("right")
	waitInfo(t, app, "a10.png\n3 / 3   100 × 50   100%")
	app.Key("right") // loops by default
	waitInfo(t, app, "a1.png\n1 / 3")

	// The wheel moves between images; Ctrl+wheel zooms by the zoom step.
	app.Wheel("id:viewport", core.Point{Y: -33}, core.Modifiers{})
	waitInfo(t, app, "a2.png\n2 / 3")
	app.Wheel("id:viewport", core.Point{Y: 33}, core.Modifiers{Control: true})
	waitInfo(t, app, "63%")
	app.Key("ctrl+1")
	waitInfo(t, app, "100%")
	app.Key("ctrl+0")
	waitInfo(t, app, "50%")
	app.Key("end")
	waitInfo(t, app, "3 / 3")
	app.Key("home")
	waitInfo(t, app, "1 / 3")
}

// The shown image stays until the next one decoded, so moving between
// images never shows the background alone.
func TestKeepsTheImageUntilTheNextDecodes(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"b1.png", "b2.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), pngOf(t, 40, 30), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "b1.png")))
	app.Key("i")
	waitInfo(t, app, "b1.png\n1 / 2")

	// Block the actual workers, not synthetic load events, while selecting.
	app.WaitUntil(time.Second, func() bool {
		for _, r := range v.rasters {
			if r.cancel != nil {
				return false
			}
		}
		return len(v.reads) == 0
	})
	v.rasterSlots <- struct{}{}
	v.rasterSlots <- struct{}{}
	app.Post(func() {
		for k := range v.slots {
			if k != v.front.Get() {
				v.clearSlot(k)
			}
		}
		v.show(1)
	})
	app.Settle()
	if got := infoContents(app); !strings.Contains(got, "Current image\nLoading\nb1.png") || !strings.Contains(got, "Loading b2.png") {
		t.Errorf("info = %q before b2.png decoded, want b1.png shown and b2.png loading", got)
	}
	<-v.rasterSlots
	<-v.rasterSlots
	waitInfo(t, app, "b2.png\n2 / 2")
	// Back to b1.png, which the other view holds decoded: at once.
	app.Key("left")
	app.WaitUntil(5*time.Second, func() bool { return strings.Contains(infoContents(app), "b1.png") })
}

// A step either way shows a neighbor the hidden views decoded ahead,
// without waiting for another decode.
func TestStepsToNeighborsDecodedAhead(t *testing.T) {
	dir := folder(t, map[string][2]int{"c1.png": {40, 30}, "c2.png": {40, 30}, "c3.png": {40, 30}})
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "c2.png")))
	app.Key("i")
	waitInfo(t, app, "c2.png\n2 / 3")
	// Both neighbors are read ahead and handed to the hidden views.
	app.WaitUntil(5*time.Second, func() bool {
		var warm int
		app.Post(func() {
			for k := range v.slots {
				if k != v.front.Get() && !v.slots[k].Get().Empty() {
					warm++
				}
			}
		})
		app.Settle()
		return warm == 2
	})
	loadImages(app)
	app.Key("right")
	app.WaitUntil(time.Second, func() bool { return strings.Contains(infoContents(app), "c3.png\n3 / 3") })
	app.Key("left")
	app.WaitUntil(time.Second, func() bool { return strings.Contains(infoContents(app), "c2.png\n2 / 3") })
	app.Key("left")
	app.WaitUntil(time.Second, func() bool { return strings.Contains(infoContents(app), "c1.png\n1 / 3") })
}

func TestDroppedFolderOpensItsImages(t *testing.T) {
	dir := folder(t, map[string][2]int{"d1.png": {40, 30}, "d2.png": {40, 30}})
	app := start(t)
	app.DropFiles("id:viewport", fileURI(dir))
	app.Key("i")
	waitInfo(t, app, "d1.png\n1 / 2")
}

func TestDroppedPath(t *testing.T) {
	local := filepath.Join(t.TempDir(), "a b", "c")
	for uri, want := range map[string]string{
		fileURI(local):              local,
		"file://server/share/x.jpg": `\\server\share\x.jpg`,
		"https://example.com/a.jpg": "",
	} {
		if got := droppedPath(uri); got != want {
			t.Errorf("droppedPath(%q) = %q, want %q", uri, got, want)
		}
	}
}

func TestOpensAnArchiveLikeAFolder(t *testing.T) {
	file := filepath.Join(t.TempDir(), "book.cbz")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for _, n := range []string{"p10.png", "p9.png"} {
		w, _ := z.Create(n)
		w.Write(pngOf(t, 30, 40))
	}
	z.Close()
	f.Close()

	app := start(t)
	app.DropFiles("id:viewport", fileURI(file))
	app.Key("i")
	waitInfo(t, app, "p9.png\n1 / 2   30 × 40")
	app.Key("pagedown")
	waitInfo(t, app, "p10.png\n2 / 2")
}

func TestShowsWhyAFileCannotBeShown(t *testing.T) {
	p := filepath.Join(t.TempDir(), "broken.png")
	os.WriteFile(p, []byte("not a png"), 0o644)
	app := start(t)
	app.DropFiles("id:viewport", fileURI(p))
	v := app.WaitFor("id:error", 5*time.Second)
	if !strings.Contains(v.Text, "broken.png") {
		t.Errorf("error = %q", v.Text)
	}
}

// Without a title bar, the default, a strip at the top moves the window.
func TestDragStripWithoutTitleBar(t *testing.T) {
	app := start(t)
	app.WaitFor("id:open", 5*time.Second)
	// Its height is the hidden title bar's, 0 in the test model.
	if len(app.QueryMounted("id:drag")) == 0 {
		t.Error("no drag strip without the title bar")
	}
}

// With the title bar, the system's moves the window and the strip goes.
func TestNoDragStripWithTitleBar(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AppData", dir)
	os.MkdirAll(filepath.Join(dir, "FreeView"), 0o755)
	os.WriteFile(filepath.Join(dir, "FreeView", "config.yaml"), []byte("show_title_bar: true\n"), 0o644)
	app := nsgotest.Start(t, Root, nsgotest.Size(800, 600))
	app.WaitFor("id:open", 5*time.Second)
	if len(app.QueryMounted("id:drag")) > 0 {
		t.Error("drag strip shown with the title bar")
	}
}

func TestNoHoverTitleUntilTheMouseIsAtTheTop(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sample.png")
	if err := os.WriteFile(p, pngOf(t, 40, 30), 0o644); err != nil {
		t.Fatal(err)
	}
	app := start(t)
	app.DropFiles("id:viewport", fileURI(p))
	app.Key("i")
	waitInfo(t, app, "sample.png\n1 / 1")
	if len(app.QueryMounted("id:hover-title")) > 0 {
		t.Error("hover title shown before mouse enters the top")
	}
}

// The preferences show one category at a time beside their own sidebar,
// and every matching row while searching.
func TestPreferencesNavigateAndSearch(t *testing.T) {
	t.Setenv("AppData", t.TempDir())
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return preferences{v: newViewer(cx)}.Render(cx) },
		nsgotest.Size(1040, 700))
	app.WaitFor("id:settings-general-always-on-top", 5*time.Second)
	if app.Exists("id:settings-mouse-middle_click") {
		t.Error("mouse rows shown on the general page")
	}
	app.Press("id:settings-nav-mouse")
	app.WaitFor("id:settings-mouse-middle_click", 5*time.Second)
	if app.Exists("id:settings-general-always-on-top") {
		t.Error("general rows shown on the mouse page")
	}
	// "top" matches General's switch and the keyboard page's action.
	app.Type("id:settings-search", "top")
	app.WaitFor("id:settings-general-always-on-top", 5*time.Second)
	app.WaitFor("id:settings-keyboard-key-always_on_top", 5*time.Second)
	if app.Exists("id:settings-general-title-bar") || app.Exists("id:settings-mouse-middle_click") {
		t.Error("rows that do not match shown while searching")
	}
}

// Turning a switch keeps the page where it was scrolled to, and another
// category starts at the top. The page's one scroll view spans the pane,
// so its bar is at the window's right edge.
func TestPreferencesKeepTheirScrollOnAChange(t *testing.T) {
	t.Setenv("AppData", t.TempDir())
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return preferences{v: newViewer(cx)}.Render(cx) },
		nsgotest.Size(1040, 500))
	app.WaitFor("id:settings-general-always-on-top", 5*time.Second)
	page := app.Find("id:settings-page")
	// Its frame spans the pane beside the sidebar, without a divider gutter.
	if w := page.Frame.Size.Width; w != 1040-prefsSidebarWidth {
		t.Errorf("page scroll view %v wide, want the whole pane", w)
	}
	app.ScrollTo("id:settings-page", core.Point{Y: 80})
	offset := app.Find("id:settings-page").Offset.Y
	if offset <= 0 {
		t.Fatal("the settings page did not scroll")
	}
	app.Press("id:open-maximized")
	app.Settle()
	if y := app.Find("id:settings-page").Offset.Y; y != offset {
		t.Errorf("offset after a switch = %v, want %v", y, offset)
	}
	if len(app.QueryMounted("id:settings-general-always-on-top")) == 0 {
		t.Error("rows gone after a switch")
	}
	app.Press("id:settings-nav-mouse")
	app.WaitFor("id:settings-mouse-middle_click", 5*time.Second)
	if y := app.Find("id:settings-page").Offset.Y; y != 0 {
		t.Errorf("offset on another category = %v, want 0", y)
	}
}

// A maximized or full-screen window keeps the frame it had before, even
// when the platform reports the whole screen a moment before the state,
// so the next start does not open it over the whole screen. Being
// maximized is saved beside that frame, and restoring clears it.
func TestRemembersTheFrameBeforeMaximizing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "windows.yaml")
	s := &frameStore{path: path, saved: settings.Windows{}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s.remember(cx, "main", func(err error) { t.Error(err) })
		return core.View{}
	}, nsgotest.Size(800, 600))
	// Windows refuses to open the file while a save writes it: read again.
	saved := func() settings.Frame {
		for try := 0; ; try++ {
			w, err := settings.LoadWindows(path)
			if err == nil {
				return w["main"]
			}
			if try == 20 {
				t.Fatal(err)
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	normal := core.WindowFrame{X: 100, Y: 80, Move: true, Width: 900, Height: 640}
	want := settings.Frame{X: 100, Y: 80, Width: 900, Height: 640}
	app.SetEnvironment(core.Environment{WindowFrame: normal})
	app.WaitUntil(5*time.Second, func() bool { return saved() == want })
	if got := saved(); got != want {
		t.Fatalf("saved %+v, want %+v", got, want)
	}
	whole := core.WindowFrame{X: -8, Y: -8, Move: true, Width: 3456, Height: 1408}
	// The frame first, then the state, as Windows reports maximizing.
	app.SetEnvironment(core.Environment{WindowFrame: whole})
	app.SetEnvironment(core.Environment{WindowFrame: whole, Maximized: true})
	maximized := want
	maximized.Maximized = true
	app.WaitUntil(5*time.Second, func() bool { return saved() == maximized })
	app.SetEnvironment(core.Environment{WindowFrame: whole, Maximized: true, FullScreen: true})
	// Past the half second a save waits, and the write it starts.
	for end := time.Now().Add(1500 * time.Millisecond); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		app.Settle()
		if got := saved(); got != maximized {
			t.Fatalf("saved %+v while maximized, want the frame before, %+v", got, maximized)
		}
	}
	if !s.maximized("main") {
		t.Error("the store does not say the window was maximized")
	}
	app.SetEnvironment(core.Environment{WindowFrame: normal})
	app.WaitUntil(5*time.Second, func() bool { return saved() == want })
	if got := saved(); got != want {
		t.Fatalf("saved %+v after restoring, want %+v", got, want)
	}
}

// The About page shows the logo and sends each link to the browser.
func TestAboutPage(t *testing.T) {
	mark := logoPixels()
	source, err := png.Decode(bytes.NewReader(branding.Logo))
	if err != nil || mark == nil {
		t.Fatalf("cannot read the brand mark: %v", err)
	}
	want := color.RGBAModel.Convert(source.At(source.Bounds().Dx()/2, source.Bounds().Dy()/8))
	if got := mark.RGBAAt(mark.Bounds().Dx()/2, mark.Bounds().Dy()/8); got != want {
		t.Fatalf("About recolored the brand mark: got %v, source %v", got, want)
	}
	t.Setenv("AppData", t.TempDir())
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return preferences{v: newViewer(cx)}.Render(cx) },
		nsgotest.Size(1040, 700))
	app.WaitFor("id:settings-nav-about", 5*time.Second)
	app.Press("id:settings-nav-about")
	app.WaitFor("id:about-logo", 5*time.Second)
	opened := make(chan string, 1)
	stubBrowser(t, func(url string) error { opened <- url; return nil })
	for _, link := range []struct{ id, url string }{
		{"about-github", "https://github.com/OUBIGFA/FreeView"},
		{"about-feedback", "https://github.com/OUBIGFA/FreeView/issues"},
		{"about-releases", "https://github.com/OUBIGFA/FreeView/releases"},
		{"about-license", "https://github.com/OUBIGFA/FreeView/blob/main/LICENSE"},
		{"about-notices", "https://github.com/OUBIGFA/FreeView/blob/main/third_party/README.md"},
		{"about-icons", "https://github.com/OUBIGFA/FreeView/blob/main/assets/icons/solar/README.md"},
	} {
		app.Press("id:" + link.id)
		select {
		case got := <-opened:
			if got != link.url {
				t.Errorf("%s opened %q, want %q", link.id, got, link.url)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s did not launch the browser", link.id)
		}
	}
	// "update" finds the update rows wherever the search starts.
	app.Type("id:settings-search", "update")
	app.WaitFor("id:about-check-updates", 5*time.Second)
}

// Only the OS browser handoff is replaced; buttons, scopes and windows
// still use the real app. No tests may launch the user's browser.
func stubBrowser(t *testing.T, launch func(string) error) {
	t.Helper()
	previous := launchBrowser
	launchBrowser = launch
	t.Cleanup(func() { launchBrowser = previous })
}

// A slow browser launch must not hold up the preferences event handler.
func TestAboutLinkDoesNotBlockSettings(t *testing.T) {
	for _, id := range []string{"about-license", "about-notices"} {
		t.Run(id, func(t *testing.T) {
			t.Setenv("APPDATA", t.TempDir())
			app := nsgotest.StartApp(t, func(cx *core.Scope) {
				desktop.SetMainWindow(cx, desktop.OpenWindow(cx, desktop.WindowOptions{Width: 1040, Height: 700},
					func(cx *core.Scope) core.Node { return preferences{v: newViewer(cx)}.Render(cx) }))
			}, nsgotest.Environment(core.Environment{OS: core.OSWindows}))
			app.Press("id:settings-nav-about")
			entered, release := make(chan struct{}), make(chan struct{})
			// A watchdog releases a regressed synchronous call so the test
			// fails instead of hanging the whole suite.
			timer := time.AfterFunc(2*time.Second, func() { close(release) })
			defer func() {
				if timer.Stop() {
					close(release)
				}
			}()
			stubBrowser(t, func(string) error { close(entered); <-release; return nil })
			app.Press("id:" + id)
			select {
			case <-entered:
			case <-time.After(time.Second):
				t.Fatal("the browser handoff did not start")
			}
			app.Press("id:settings-nav-general")
			app.WaitForGone("id:"+id, time.Second)
			if !app.CloseWindow() {
				t.Fatal("settings did not close while the browser was waiting")
			}
			select {
			case <-release:
				t.Fatal("settings waited for the browser before switching or closing")
			default:
			}
		})
	}
}

func TestAboutLinkReportsBrowserFailure(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	stubBrowser(t, func(string) error { return errors.New("browser unavailable") })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return preferences{v: newViewer(cx)}.Render(cx) },
		nsgotest.Size(1040, 700), nsgotest.PendingAlerts())
	app.Press("id:settings-nav-about")
	app.Press("id:about-license")
	app.WaitUntil(time.Second, func() bool { return len(app.Alerts()) == 1 })
	alert := app.Alerts()[0]
	if !strings.Contains(alert.Message, "browser unavailable") || !strings.Contains(alert.Message, "/blob/main/LICENSE") {
		t.Fatalf("browser failure omitted its cause or link: %+v", alert)
	}
}

// nsgo.yaml registers FreeView for the formats it opens, no more and no fewer.
func TestFileTypesMatchTheCatalog(t *testing.T) {
	data, err := os.ReadFile("nsgo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var project struct {
		FileTypes []struct {
			Name       string   `yaml:"name"`
			Extensions []string `yaml:"extensions"`
		} `yaml:"file_types"`
	}
	if err := yaml.Unmarshal(data, &project); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"Image":          catalog.ImageExtensions(),
		"Comic archive":  catalog.ArchiveExtensions(),
		"Design preview": catalog.DesignExtensions(),
		"3D scene":       catalog.Model3DExtensions(),
	}
	for _, ft := range project.FileTypes {
		var got []string
		for _, e := range ft.Extensions {
			got = append(got, "."+e)
		}
		if !slices.Equal(got, want[ft.Name]) {
			t.Errorf("%s: nsgo.yaml lists %v, the catalog %v", ft.Name, got, want[ft.Name])
		}
		delete(want, ft.Name)
	}
	if len(want) > 0 {
		t.Errorf("nsgo.yaml registers no %v", want)
	}
}

// The controls embedded by nsgo use the same Solar marks as our menus.
func TestControlsDrawSolarMarks(t *testing.T) {
	for _, pair := range []struct{ control, solar func() *core.SVG }{
		{lucide.ChevronDown, solar.AltArrowDown}, {lucide.ChevronRight, solar.AltArrowRight},
		{lucide.ChevronLeft, solar.AltArrowLeft}, {lucide.Check, solar.Check},
	} {
		if !reflect.DeepEqual(*pair.control(), *pair.solar()) {
			t.Error("a control still draws its original Lucide mark")
		}
	}
}
