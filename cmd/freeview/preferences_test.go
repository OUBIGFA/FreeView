package main

import (
	"fmt"
	"path/filepath"
	"strings"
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
				for _, id := range []string{"general", "display", "browse", "files", "default-apps", "mouse", "keyboard", "about"} {
					app.Press("id:settings-nav-" + id)
					if id == "default-apps" {
						app.WaitFor("id:default-app-extension-jpg", time.Second)
					}
					pane := app.Find("id:settings-page")
					if pane.Content.Width > pane.Frame.Size.Width+1 {
						t.Errorf("%s content overflows: %v > %v", id, pane.Content.Width, pane.Frame.Size.Width)
					}
				}
				app.Press("id:settings-nav-keyboard")
				field := app.Find("id:keys-previous")
				record := app.Find("id:record-previous")
				// Frames are parent-relative, so compare window positions.
				left := func(n *nsgotest.View) (x float64) {
					for ; n != nil; n = n.Parent {
						x += float64(n.Frame.Origin.X)
					}
					return x
				}
				if left(record) < left(field)+float64(field.Frame.Size.Width) {
					t.Fatal("add button overlaps the key chips")
				}
				// Key chips share their label's row, like the mouse page's selects.
				// Frames are parent-relative; stacked chips would start below the
				// 24-point title line, inline ones within the row's first 24 points.
				row, top := app.Find("id:settings-keyboard-key-previous"), float64(0)
				for n := field; n != nil && n != row; n = n.Parent {
					top += float64(n.Frame.Origin.Y)
				}
				if top > 24 {
					t.Fatalf("key chips dropped below their label: %v", top)
				}
				app.Focus("id:record-previous")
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
	}, nsgotest.Size(1040, 700), nsgotest.PendingAlerts(),
		nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "en"}))
	app.Press("id:settings-nav-keyboard")
	keys := func() string {
		var keys []string
		app.Post(func() { keys = v.cfg.Get().Keys[settings.Next] })
		app.Settle()
		return strings.Join(keys, ", ")
	}
	// Add records the next key; the chip's × removes that one binding.
	app.Press("id:record-next")
	app.Key("ctrl+shift+n")
	if got := keys(); got != "right, pagedown, space, ctrl+shift+n" {
		t.Fatalf("recording added %q", got)
	}
	if !strings.Contains(strings.Join(app.Texts(), " "), "Ctrl + Shift + N") {
		t.Fatal("recorded shortcut has no chip")
	}
	app.Press("id:key-remove-next-0")
	if got := keys(); got != "pagedown, space, ctrl+shift+n" {
		t.Fatalf("removing the first chip left %q", got)
	}
	app.Press("id:reset")
	app.WaitUntil(time.Second, func() bool { return len(app.Alerts()) == 1 })
	app.Answer(1)
	if got := keys(); got != "pagedown, space, ctrl+shift+n" {
		t.Fatalf("cancel changed shortcuts to %q", got)
	}
	app.Press("id:reset")
	app.Answer(0)
	if got := keys(); got != "right, pagedown, space" {
		t.Fatalf("reset did not restore shortcuts: %q", got)
	}
	if strings.Contains(strings.Join(app.Texts(), " "), "Ctrl + Shift + N") {
		t.Fatal("reset left a stale chip")
	}
	app.Post(func() {
		if got := v.cfg.Get().Keys[settings.Next][0]; got != "right" {
			t.Errorf("reset did not update config: %q", got)
		}
	})
	// The reset writes asynchronously. Finish that write before TempDir
	// cleanup removes APPDATA on Windows.
	waitViewerSettingsSaved(t, app, v)
}

func TestKeyLabels(t *testing.T) {
	for key, want := range map[string]string{"ctrl+shift+n": "Ctrl + Shift + N", "right": "→", "pagedown": "PgDn", "ctrl+=": "Ctrl + =", "alt+enter": "Alt + Enter", "f11": "F11", "]": "]"} {
		if got := keyLabel(key); got != want {
			t.Errorf("keyLabel(%q) = %q, want %q", key, got, want)
		}
	}
}

// Explanations moved into tooltips must stay reachable: an info button on
// the row and a search by the tooltip's words.
func TestPreferencesTipsStaySearchable(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return preferences{v: newViewer(cx)}.Render(cx) }, nsgotest.Size(1040, 700),
		nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "en"}))
	app.Press("id:settings-nav-files")
	if !app.Exists("id:tip-external-editor") {
		t.Fatal("external editor lost its info button")
	}
	app.Type("id:settings-search", "asked for the first time")
	if !app.Exists("id:settings-files-external-editor") {
		t.Fatal("search by tooltip text missed the external editor")
	}
}
