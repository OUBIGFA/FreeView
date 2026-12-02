package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/OUBIGFA/FreeView/internal/settings"
)

func TestInfoCornerAndDragPersist(t *testing.T) {
	app, v := inspectViewer(t)
	// Load the preference through the same path used at startup.
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("show_info: true\ninfo_position:\n  anchor: bottom-left\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := settings.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	app.Post(func() { v.setConfig(cfg) })
	dir := folder(t, map[string][2]int{"image.png": {40, 30}})
	app.DropFiles("id:viewport", fileURI(dir))
	waitInfo(t, app, "image.png")
	for _, p := range []struct {
		anchor       string
		left, bottom bool
	}{{settings.InfoTopLeft, true, false}, {settings.InfoTopRight, false, false},
		{settings.InfoBottomRight, false, true}, {settings.InfoBottomLeft, true, true}} {
		app.Post(func() { v.update(func(c *settings.Config) { c.InfoPosition.Anchor = p.anchor }) })
		app.Settle()
		b := app.Find("id:info-panel").Frame
		if (b.Origin.X == 16) != p.left || (b.Origin.Y+b.Size.Height == 576) != p.bottom {
			t.Fatalf("%s placed panel at %v", p.anchor, b)
		}
	}
	bounds := app.Find("id:info-panel").Frame
	if bounds.Origin.X != 16 || bounds.Origin.Y+bounds.Size.Height < 570 {
		t.Fatalf("bottom-left preference placed the panel at %v", bounds)
	}
	app.Drag("id:info-handle", core.Point{X: 120, Y: -80})
	got := app.Find("id:info-panel").Frame.Origin
	if got.X != bounds.Origin.X+120 || got.Y != bounds.Origin.Y-80 {
		t.Fatalf("drag from %v ended at %v", bounds.Origin, got)
	}
	waitViewerSettingsSaved(t, app, v)
	saved, err := settings.Load(v.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	app.Post(func() {
		v.setConfig(settings.Default())
		v.setConfig(saved)
	})
	app.Settle()
	if again := app.Find("id:info-panel").Frame.Origin; again != got {
		t.Fatalf("reopened panel at %v, want %v", again, got)
	}
	app.Resize(320, 240)
	bounds = app.Find("id:info-panel").Frame
	if bounds.Origin.X < 0 || bounds.Origin.Y < 0 || bounds.Origin.X+bounds.Size.Width > 320 || bounds.Origin.Y+bounds.Size.Height > 240 {
		t.Fatalf("custom panel outside resized window: %v", bounds)
	}
}

func lightboxPhotos(t *testing.T, app *nsgotest.App) {
	t.Helper()
	dir := folder(t, map[string][2]int{"lake1.png": {800, 600}, "lake2.png": {400, 300}})
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "lake1.png")))
	app.Key("i")
	waitInfo(t, app, "lake1.png")
	app.Key("i")
}

func TestLightboxDockByPointerAndKeyboard(t *testing.T) {
	app := startWith(t, func(c *settings.Config) { c.BottomToolbar = true })
	app.SetEnvironment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop})
	lightboxPhotos(t, app)
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 300})
	if !app.Exists("id:lightbox-dock") || app.Find("id:lightbox-dock").Style.Opacity != 0 {
		t.Fatal("resting canvas must keep a keyboard-accessible, invisible dock")
	}
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 598})
	app.Advance(400 * time.Millisecond)
	if app.Find("id:lightbox-dock").Style.Opacity == 0 {
		t.Fatal("bottom edge did not reveal the dock")
	}
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 250})
	app.Advance(450 * time.Millisecond)
	if app.Find("id:lightbox-dock").Style.Opacity != 0 {
		t.Fatal("dock stayed on the picture after leaving the edge")
	}
	app.Key("tab")
	if app.Find("id:lightbox-dock").Style.Opacity == 0 {
		t.Fatalf("Tab did not reveal the dock: canvas focused=%v, previous focused=%v", app.Find("id:viewport").Focused, app.Find("id:dock-previous").Focused)
	}
	if !app.Exists("id:info") || !app.Find("id:dock-previous").Focused {
		t.Fatal("default Tab must keep its image-info action and reach the first dock button")
	}
	app.Key("tab")
	if !app.Find("id:dock-next").Focused {
		t.Fatal("Tab inside the dock must move to the next button")
	}
	app.Key("enter")
	waitInfo(t, app, "lake2.png\n2 / 2")
	app.Press("id:dock-in")
	waitInfo(t, app, "125%")
	app.Press("id:dock-fit")
	waitInfo(t, app, "100%")
	app.Focus("id:dock-fit")
	app.Key("escape")
	if app.Quits != 0 || app.Find("id:lightbox-dock").Style.Opacity != 0 {
		t.Fatal("Escape should leave the dock, not close the window")
	}
}

func TestLightboxPanelsInSmallWindow(t *testing.T) {
	app := startWith(t, func(c *settings.Config) { c.BottomToolbar = true })
	app.Resize(320, 240)
	lightboxPhotos(t, app)
	app.Key("i")
	waitInfo(t, app, "lake1.png")
	if !app.Exists("id:info-filename") || !app.Exists("id:info-diagnostics") || app.Exists("id:info-capture") {
		t.Fatal("file and diagnostics must be separate; an empty capture section must be absent")
	}
	app.Key("t")
	app.HoverAt("id:viewport", core.Point{X: 160, Y: 238})
	app.Advance(400 * time.Millisecond)
	dock := app.Find("id:lightbox-dock")
	strip := app.Find("id:filmstrip")
	if dock.Frame.Size.Width > 320 || strip.Frame.Origin.Y+strip.Frame.Size.Height > dock.Frame.Origin.Y {
		t.Fatalf("thumbnail strip covers the dock: strip=%v dock=%v", strip.Frame, dock.Frame)
	}
	if height := app.Find("id:info-panel").Frame.Size.Height; height < 60 {
		t.Errorf("info panel collapsed to an unreadable sliver: %v", height)
	}
	panel := app.Find("id:info-panel").Bounds()
	cache := app.Find("id:info-diagnostics").Bounds()
	if cache.Origin.Y < panel.Origin.Y || cache.Origin.Y+cache.Size.Height > panel.Origin.Y+panel.Size.Height {
		t.Errorf("live cache values require scrolling: cache=%v panel=%v", cache, panel)
	}
	app.Key("f2")
	app.WaitFor("id:rename-input", time.Second)
	if app.Exists("id:lightbox-dock") && app.Find("id:lightbox-dock").Style.Opacity != 0 {
		t.Fatal("rename must take precedence over the dock")
	}
	if app.Exists("id:info-panel") || app.Exists("id:filmstrip") || app.Find("id:rename").Frame.Origin.Y < 0 {
		t.Fatal("small-window rename is obscured or clipped")
	}
	app.Key("escape")
	app.WaitFor("id:info-panel", time.Second)
}

// The old broad hover zones opened the two surfaces on separate mouse
// moves. Exercise the actual viewport events and intermediate painted styles.
func TestLightboxHoverIntentAndMotion(t *testing.T) {
	app := startWith(t, func(c *settings.Config) { c.BottomToolbar = true }, nsgotest.ManualFrames())
	lightboxPhotos(t, app)
	app.Key("t")
	app.Advance(300 * time.Millisecond)
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 300})
	app.Advance(500 * time.Millisecond)
	for _, y := range []core.Points{450, 540, 559} {
		app.HoverAt("id:viewport", core.Point{X: 400, Y: y})
		app.Advance(500 * time.Millisecond)
		if app.Find("id:lightbox-dock").Style.Opacity != 0 || app.Exists("id:filmstrip") {
			t.Fatalf("bottom controls opened before reaching the edge at y=%v", y)
		}
	}
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 598})
	app.Advance(60 * time.Millisecond)
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 300})
	app.Advance(500 * time.Millisecond)
	if app.Find("id:lightbox-dock").Style.Opacity != 0 || app.Exists("id:filmstrip") {
		t.Fatal("a quick pass over the edge left a pending reveal")
	}
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 598})
	app.Advance(180 * time.Millisecond)
	dock, strip := app.Find("id:lightbox-dock"), app.Find("id:filmstrip")
	if dock.Style.Opacity <= 0 || dock.Style.Opacity >= 1 || dock.Style.Opacity != strip.Style.Opacity {
		t.Fatalf("dock and thumbnails must fade in together: dock=%v strip=%v", dock.Style.Opacity, strip.Style.Opacity)
	}
	if dock.Style.Transform.TranslateY <= 0 || dock.Style.Transform.TranslateY > 8 {
		t.Fatalf("entrance should use a small translation: %v", dock.Style.Transform)
	}
	app.Advance(300 * time.Millisecond)
	stripY := app.Find("id:filmstrip").Frame.Origin.Y
	app.Hover("id:strip-1")
	app.Advance(500 * time.Millisecond)
	if app.Find("id:lightbox-dock").Style.Opacity != 1 {
		t.Fatal("moving from the dock into thumbnails closed the controls")
	}
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 300})
	app.Advance(120 * time.Millisecond)
	if app.Find("id:lightbox-dock").Style.Opacity != 1 {
		t.Fatal("controls disappeared without the leave grace period")
	}
	app.Advance(180 * time.Millisecond)
	dock, strip = app.Find("id:lightbox-dock"), app.Find("id:filmstrip")
	if dock.Style.Opacity <= 0 || dock.Style.Opacity >= 1 || dock.Style.Opacity != strip.Style.Opacity || strip.Frame.Origin.Y != stripY {
		t.Fatalf("exit must fade together without moving the strip into the dock: dock=%v strip=%v", dock.Style, strip.Style)
	}
	// Returning during the exit must reverse from the current opacity,
	// without mounting a second strip or flashing to fully visible.
	before := dock.Style.Opacity
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 598})
	if after := app.Find("id:lightbox-dock").Style.Opacity; after != before {
		t.Fatalf("re-entering jumped opacity from %v to %v", before, after)
	}
	app.Advance(60 * time.Millisecond)
	if after := app.Find("id:lightbox-dock").Style.Opacity; after <= before || after >= 1 {
		t.Fatalf("exit did not reverse smoothly: before=%v after=%v", before, after)
	}
	if len(app.QueryMounted("id:filmstrip")) != 1 {
		t.Fatal("rapid re-entry duplicated the thumbnail strip")
	}
	app.Advance(300 * time.Millisecond)
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 300})
	app.Advance(500 * time.Millisecond)
	if app.Find("id:lightbox-dock").Style.Opacity != 0 || app.Exists("id:filmstrip") {
		t.Fatal("controls remained after the exit finished")
	}
}

func TestLightboxPreservesReassignedTab(t *testing.T) {
	app := startWith(t, func(config *settings.Config) {
		config.BottomToolbar = true
		config.Keys[settings.Info] = []string{"i"}
		config.Keys[settings.Next] = []string{"tab"}
	})
	app.SetEnvironment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop})
	lightboxPhotos(t, app)
	app.Key("tab")
	app.Key("i")
	waitInfo(t, app, "lake2.png")
	if app.Find("id:lightbox-dock").Style.Opacity != 0 {
		t.Fatal("custom Next binding unexpectedly opened the dock")
	}
	app.Key("shift+tab")
	if !app.Find("id:dock-in").Focused {
		t.Fatal("reverse traversal should still reach the dock")
	}
}

func TestLightboxToolbarIsOptIn(t *testing.T) {
	app := start(t)
	lightboxPhotos(t, app)
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 598})
	app.Advance(500 * time.Millisecond)
	app.Key("tab")
	if app.Exists("id:lightbox-dock") || !app.Exists("id:info") {
		t.Fatal("disabled toolbar must stay absent without losing Tab's image-info action")
	}
	app.Key("t")
	app.WaitFor("id:strip-1", time.Second)
	if app.Exists("id:lightbox-dock") || app.Find("id:filmstrip").Frame.Origin.Y < 490 {
		t.Fatal("thumbnails must work independently without leaving a toolbar gap")
	}
}

func TestLightboxReducedMotion(t *testing.T) {
	app := startWith(t, func(c *settings.Config) { c.BottomToolbar = true }, nsgotest.ManualFrames())
	app.SetEnvironment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, ReduceMotion: true})
	lightboxPhotos(t, app)
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 598})
	app.Advance(150 * time.Millisecond)
	if app.Find("id:lightbox-dock").Style.Opacity != 1 || app.Find("id:lightbox-dock").Style.Transform.TranslateY != 0 {
		t.Fatal("reduced motion must reveal without an animated intermediate state")
	}
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 300})
	app.Advance(250 * time.Millisecond)
	if app.Find("id:lightbox-dock").Style.Opacity != 0 {
		t.Fatal("reduced motion must hide as soon as the leave grace ends")
	}
}

func TestHoverTitleFadesBeforeUnmounting(t *testing.T) {
	app, v := inspectViewer(t, nsgotest.ManualFrames())
	lightboxPhotos(t, app)
	app.Post(func() { v.hoverTop(true) })
	app.Advance(80 * time.Millisecond)
	if opacity := app.Find("id:hover-title").Style.Opacity; opacity <= 0 || opacity >= 1 {
		t.Fatalf("title entrance jumped to %v", opacity)
	}
	app.Advance(250 * time.Millisecond)
	app.Post(func() { v.hoverTop(false) })
	app.Advance(360 * time.Millisecond)
	if opacity := app.Find("id:hover-title").Style.Opacity; opacity <= 0 || opacity >= 1 {
		t.Fatalf("title must fade after its leave delay, got %v", opacity)
	}
	app.Advance(200 * time.Millisecond)
	if app.Exists("id:hover-title") {
		t.Fatal("title was not removed after fading out")
	}
}

func TestLightboxPaletteStaysNeutral(t *testing.T) {
	theme := lightboxTheme()
	for appearance, palette := range map[string]*core.Palette{"light": &theme.Light, "dark": &theme.Dark} {
		if palette.Accent != core.RGB(0x383838) || palette.AccentText != core.RGB(0xffffff) {
			t.Errorf("%s primary action must use a dark gray fill and white text", appearance)
		}
		for _, name := range palette.ColorNames() {
			value, _ := palette.Color(name)
			red, green, blue, _ := value.Components()
			if red != green || green != blue {
				t.Errorf("%s/%s contains a hue: %08x", appearance, name, value)
			}
		}
	}
}
