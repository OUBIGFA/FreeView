package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/OUBIGFA/FreeView/internal/settings"
)

func lightboxPhotos(t *testing.T, app *nsgotest.App) {
	t.Helper()
	dir := folder(t, map[string][2]int{"lake1.png": {800, 600}, "lake2.png": {400, 300}})
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "lake1.png")))
	app.Key("i")
	waitInfo(t, app, "lake1.png")
	app.Key("i")
}

func TestLightboxDockByPointerAndKeyboard(t *testing.T) {
	app := start(t)
	app.SetEnvironment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop})
	lightboxPhotos(t, app)
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 300})
	if !app.Exists("id:lightbox-dock") || app.Find("id:lightbox-dock").Style.Opacity != 0 {
		t.Fatal("resting canvas must keep a keyboard-accessible, invisible dock")
	}
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 598})
	if app.Find("id:lightbox-dock").Style.Opacity == 0 {
		t.Fatal("bottom edge did not reveal the dock")
	}
	app.HoverAt("id:viewport", core.Point{X: 400, Y: 250})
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
	app := start(t)
	app.Resize(320, 240)
	lightboxPhotos(t, app)
	app.Key("i")
	waitInfo(t, app, "lake1.png")
	if !app.Exists("id:info-filename") || !app.Exists("id:info-diagnostics") || app.Exists("id:info-capture") {
		t.Fatal("file and diagnostics must be separate; an empty capture section must be absent")
	}
	app.Key("t")
	app.HoverAt("id:viewport", core.Point{X: 160, Y: 238})
	dock := app.Find("id:lightbox-dock")
	strip := app.Find("id:filmstrip")
	if dock.Frame.Size.Width > 320 || strip.Frame.Origin.Y+strip.Frame.Size.Height > dock.Frame.Origin.Y {
		t.Fatalf("thumbnail strip covers the dock: strip=%v dock=%v", strip.Frame, dock.Frame)
	}
	if height := app.Find("id:info-panel").Frame.Size.Height; height < 60 {
		t.Errorf("info panel collapsed to an unreadable sliver: %v", height)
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

func TestLightboxPreservesReassignedTab(t *testing.T) {
	app := startWith(t, func(config *settings.Config) {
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
