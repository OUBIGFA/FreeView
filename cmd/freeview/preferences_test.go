package main

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/OUBIGFA/FreeView/internal/settings"
)

func TestPreferencesBottomToolbarPersists(t *testing.T) {
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)
	var viewer *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		viewer = newViewer(cx)
		return preferences{v: viewer}.Render(cx)
	}, nsgotest.Size(1040, 700))
	waitSaved := func() {
		t.Helper()
		var saved <-chan struct{}
		app.Post(func() { saved = viewer.configSaved })
		app.Settle()
		select {
		case <-saved:
		case <-time.After(time.Second):
			t.Fatal("settings write did not complete")
		}
	}
	app.Press("id:settings-nav-browse")
	app.Press("id:bottom-toolbar")
	waitSaved()
	config, err := settings.Load(filepath.Join(appData, "FreeView", "config.yaml"))
	if err != nil || !config.BottomToolbar || config.Filmstrip {
		t.Fatalf("toolbar switch did not save independently: config=%+v err=%v", config, err)
	}
	app.Press("id:bottom-toolbar")
	waitSaved()
	config, err = settings.Load(filepath.Join(appData, "FreeView", "config.yaml"))
	if err != nil || config.BottomToolbar {
		t.Fatalf("toolbar switch did not save its disabled state: err=%v", err)
	}
}

func TestPreferencesAutoUpdatePersistsAndResets(t *testing.T) {
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)
	var v *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newViewer(cx)
		return preferences{v: v}.Render(cx)
	}, nsgotest.Size(1040, 700), nsgotest.PendingAlerts())
	app.Press("id:settings-nav-about")
	for _, enabled := range []bool{true, false, true} {
		app.Press("id:auto-update")
		var saved <-chan struct{}
		app.Post(func() { saved = v.configSaved })
		app.Settle()
		select {
		case <-saved:
		case <-time.After(time.Second):
			t.Fatal("settings write did not complete")
		}
		cfg, err := settings.Load(filepath.Join(appData, "FreeView", "config.yaml"))
		if err != nil || cfg.AutoUpdate != enabled {
			t.Fatalf("automatic update switch did not save %v: %v", enabled, err)
		}
	}
	app.Press("id:reset")
	app.Answer(0)
	app.Post(func() {
		if v.cfg.Get().AutoUpdate {
			t.Error("restore defaults left automatic updates enabled")
		}
	})
	app.Type("id:settings-search", "update")
	if !app.Exists("id:auto-update") || !app.Exists("id:about-check-updates") {
		t.Fatal("search lost an update control")
	}
}

// Actual controls must fit the minimum window in both languages and
// appearances; search and shortcut recording must still operate there.
func TestPreferencesLayoutMatrix(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dark=%v", locale, dark), func(t *testing.T) {
				t.Setenv("APPDATA", t.TempDir())
				app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
					cx.SetTheme(lightboxTheme())
					return preferences{v: newViewer(cx)}.Render(cx)
				}, nsgotest.Size(820, 560), nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: locale, Dark: dark}))
				for _, id := range []string{"general", "display", "browse", "files", "mouse", "keyboard", "about"} {
					app.Press("id:settings-nav-" + id)
					pane := app.Find("id:settings-page")
					if pane.Content.Width > pane.Frame.Size.Width+1 {
						t.Errorf("%s content overflows: %v > %v", id, pane.Content.Width, pane.Frame.Size.Width)
					}
				}
				app.Press("id:settings-nav-keyboard")
				field := app.Find("id:keys-previous")
				record := app.Find("id:record-previous")
				if record.Frame.Origin.X < field.Frame.Origin.X+field.Frame.Size.Width {
					t.Fatal("recording button overlaps input")
				}
				app.Focus("id:keys-previous")
				app.Key("tab")
				app.Type("id:settings-search", "FreeView")
				if !app.Exists("id:settings-about-app") {
					t.Fatal("search lost the About result")
				}
			})
		}
	}
}

// Every existing preference remains reachable in a focused category,
// including the quality controls that previously shared the View page.
func TestPreferencesCategoriesKeepAllControls(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("APPDATA", t.TempDir())
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				cx.SetTheme(lightboxTheme())
				return preferences{v: newViewer(cx)}.Render(cx)
			}, nsgotest.Size(820, 560), nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "zh-Hans", Dark: dark}))
			for _, page := range []struct {
				id       string
				controls []string
			}{
				{"general", []string{"always-on-top", "title-bar", "hover-title", "hover-title-place", "remember-window", "open-maximized", "multiple-windows"}},
				{"display", []string{"fit", "zoom-step", "show-info", "navigator", "smooth-zoom", "color-management"}},
				{"browse", []string{"sort", "descending", "loop", "slideshow", "edge-clicks", "filmstrip", "bottom-toolbar", "animation-speed"}},
				{"files", []string{"confirm-delete", "external-editor", "target-folder"}},
			} {
				app.Press("id:settings-nav-" + page.id)
				for _, id := range page.controls {
					if len(app.QueryMounted("id:settings-"+page.id+"-"+id)) != 1 {
						t.Errorf("%s: expected one row for %s", page.id, id)
					}
				}
				pane := app.Find("id:settings-page")
				if pane.Content.Width > pane.Frame.Size.Width+1 {
					t.Errorf("%s overflows horizontally: %v in %v", page.id, pane.Content.Width, pane.Frame.Size.Width)
				}
			}
			app.Press("id:settings-nav-mouse")
			for _, g := range settings.Gestures {
				if len(app.QueryMounted("id:mouse-"+string(g))) != 1 {
					t.Errorf("missing gesture %s", g)
				}
			}
			app.Press("id:settings-nav-keyboard")
			for _, a := range settings.Actions {
				if len(app.QueryMounted("id:keys-"+string(a))) != 1 {
					t.Errorf("missing shortcut %s", a)
				}
			}
		})
	}
}

// Reset is deliberate and refreshes edited shortcut drafts as well as
// saved values. Cancelling the confirmation preserves the user's work.
func TestPreferencesResetRequiresConfirmation(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	var v *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newViewer(cx)
		return preferences{v: v}.Render(cx)
	}, nsgotest.Size(1040, 700), nsgotest.PendingAlerts())
	app.Press("id:settings-nav-keyboard")
	app.Clear("id:keys-next")
	app.Type("id:keys-next", "ctrl+shift+n")
	app.Press("id:reset")
	app.WaitUntil(time.Second, func() bool { return len(app.Alerts()) == 1 })
	app.Answer(1)
	if got := app.Find("id:keys-next").Text; got != "ctrl+shift+n" {
		t.Fatalf("cancel changed shortcut to %q", got)
	}
	app.Press("id:reset")
	app.Answer(0)
	if got := app.Find("id:keys-next").Text; got != "right, pagedown, space" {
		t.Fatalf("reset did not refresh draft: %q", got)
	}
	app.Post(func() {
		if got := v.cfg.Get().Keys[settings.Next][0]; got != "right" {
			t.Errorf("reset did not update config: %q", got)
		}
	})
}
