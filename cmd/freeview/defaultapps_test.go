package main

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/OUBIGFA/FreeView/internal/associations"
)

func TestDefaultAppsSelectionAndPicker(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	read, choose := readDefaultApps, chooseDefaultApp
	t.Cleanup(func() { readDefaultApps, chooseDefaultApp = read, choose })
	var scans atomic.Int32
	readDefaultApps = func([]string) []associations.Entry {
		app := "Photos"
		if scans.Add(1) > 1 {
			app = "FreeView"
		}
		return []associations.Entry{{Extension: ".png", Application: app}, {Extension: ".jpg", Application: "Photos"}, {Extension: ".svg"}}
	}
	type result struct {
		ok  bool
		err error
	}
	requests := make(chan string, 4)
	answers := make(chan result, 4)
	defer close(answers)
	chooseDefaultApp = func(owner uintptr, ext string) (bool, error) {
		requests <- ext
		r := <-answers
		return r.ok, r.err
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(lightboxTheme())
		return preferences{v: newViewer(cx)}.Render(cx)
	}, nsgotest.Size(820, 560), nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "zh-Hans"}))
	const (
		nav            = "id:settings-nav-default-apps"
		apply          = "id:default-apps-apply"
		all            = "id:default-apps-all"
		clearSelection = "id:default-apps-clear"
		png            = "id:default-app-extension-png"
		jpg            = "id:default-app-extension-jpg"
		svg            = "id:default-app-extension-svg"
		group          = "id:default-app-group-jpg"
	)
	expectRequest := func(ext string) {
		t.Helper()
		app.WaitUntil(2*time.Second, func() bool { return len(requests) > 0 })
		if got := <-requests; got != ext {
			t.Fatalf("got %s, want %s", got, ext)
		}
	}
	expectStatus := func(part string) {
		t.Helper()
		app.WaitUntil(2*time.Second, func() bool {
			return !app.Find(all).Props.Disabled && strings.Contains(strings.Join(app.Texts(), " "), part)
		})
	}
	app.Press(nav)
	app.WaitFor(png, 2*time.Second)
	if !app.Find(apply).Props.Disabled {
		t.Fatal("empty selection can launch picker")
	}
	app.Press(jpg)
	if !app.Find(group).Props.Indeterminate {
		t.Fatal("missing partial group state")
	}
	app.Press(group)
	if !app.Find(jpg).Props.Checked || !app.Find(png).Props.Checked || app.Find(svg).Props.Checked {
		t.Fatal("group selection crossed an application boundary")
	}
	app.Press(group)
	if !app.Find(apply).Props.Disabled {
		t.Fatal("group did not clear")
	}
	app.Press(png)
	app.Type("id:settings-search", ".SVG")
	app.WaitFor(svg, time.Second)
	app.Press(all)
	if !app.Find(svg).Props.Checked || !strings.Contains(strings.Join(app.Texts(), " "), "已选 2 项") {
		t.Fatal("filtered selection replaced previous choices or selected hidden types")
	}
	app.Press(nav)
	if !app.Find(png).Props.Checked || !app.Find(svg).Props.Checked || app.Find(jpg).Props.Checked {
		t.Fatal("lost selection across search")
	}
	app.Press(clearSelection)
	if !app.Find(apply).Props.Disabled || app.Find(png).Props.Checked || app.Find(svg).Props.Checked {
		t.Fatal("clear left checked types")
	}
	app.Press(all)
	if !app.Find(png).Props.Checked || !app.Find(svg).Props.Checked || !app.Find(jpg).Props.Checked {
		t.Fatal("select all missed a type")
	}
	app.Press(apply)
	expectRequest(".png")
	for _, id := range []string{apply, all, clearSelection, png, "id:default-apps-refresh", "id:default-apps-open"} {
		if !app.Find(id).Props.Disabled {
			t.Fatalf("%s still active during a picker", id)
		}
	}
	answers <- result{ok: true}
	expectRequest(".jpg")
	answers <- result{}
	expectStatus(".jpg 未设为 FreeView")
	if len(requests) != 0 || scans.Load() != 2 || app.Find(png).Props.Checked || !app.Find(jpg).Props.Checked || !app.Find(svg).Props.Checked {
		t.Fatal("cancelling did not stop and keep only unfinished choices")
	}
	app.Press(apply)
	expectRequest(".jpg")
	answers <- result{err: errors.New("picker unavailable")}
	expectStatus("无法打开 .jpg")
	if len(requests) != 0 || !app.Find(jpg).Props.Checked {
		t.Fatal("picker error discarded selection or opened next dialog")
	}
	app.Press(apply)
	expectRequest(".jpg")
	answers <- result{ok: true}
	expectRequest(".svg")
	answers <- result{ok: true}
	expectStatus("FreeView 已是所选 2 种格式的默认应用")
	if !app.Find(apply).Props.Disabled || scans.Load() != 4 || strings.Contains(strings.Join(app.Texts(), " "), "无法打开") {
		t.Fatal("successful retry did not refresh and clear feedback")
	}
}

func TestDefaultAppsFullCatalogLayout(t *testing.T) {
	old := readDefaultApps
	t.Cleanup(func() { readDefaultApps = old })
	readDefaultApps = func(exts []string) []associations.Entry {
		rows := make([]associations.Entry, len(exts))
		for i, ext := range exts {
			rows[i] = associations.Entry{Extension: ext, Application: "Microsoft Windows Photos"}
		}
		return rows
	}
	for _, locale := range []string{"en", "zh-Hans"} {
		t.Run(locale, func(t *testing.T) {
			t.Setenv("APPDATA", t.TempDir())
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				cx.SetTheme(lightboxTheme())
				return preferences{v: newViewer(cx)}.Render(cx)
			}, nsgotest.Size(820, 560), nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: locale, Dark: locale == "en"}))
			app.Press("id:settings-nav-default-apps")
			app.WaitFor("id:default-apps-all", 2*time.Second)
			app.Press("id:default-apps-all")
			for _, ext := range defaultAppExtensions() {
				node := app.FindMounted("id:default-app-extension-" + strings.TrimPrefix(ext, "."))
				if !node.Props.Checked || node.Frame.Origin.X+node.Frame.Size.Width > node.Parent.Frame.Size.Width+1 {
					t.Fatalf("unchecked or clipped %s: %v in %v", ext, node.Frame, node.Parent.Frame)
				}
			}
			checkBar := func(keys ...string) {
				t.Helper()
				var last *nsgotest.View
				for _, key := range keys {
					b := app.Find("id:default-apps-" + key)
					if b.Frame.Size.Height != 28 || b.Frame.Origin.X+b.Frame.Size.Width > b.Parent.Frame.Size.Width+1 {
						t.Fatalf("%s button size or bounds: %v in %v", key, b.Frame, b.Parent.Frame)
					}
					if last != nil && (b.Frame.Origin.Y != last.Frame.Origin.Y || b.Frame.Origin.X < last.Frame.Origin.X+last.Frame.Size.Width+4) {
						t.Fatalf("misaligned actions %v and %v", last.Frame, b.Frame)
					}
					last = b
				}
			}
			checkBar("refresh", "open")
			checkBar("all", "clear", "apply")
			if !strings.Contains(strings.Join(app.Texts(), " "), fmt.Sprint(len(defaultAppExtensions()))) {
				t.Fatal("selection count missing")
			}
			page := app.Find("id:settings-page")
			if page.Content.Height <= page.Frame.Size.Height || page.Content.Width > page.Frame.Size.Width+1 {
				t.Fatalf("invalid scroll limits: %v in %v", page.Content, page.Frame)
			}
			app.Scroll("id:settings-page", page.Content.Height)
			checkBar("all", "clear", "apply")
			app.Press("id:default-apps-clear")
			if !app.Find("id:default-apps-apply").Props.Disabled {
				t.Fatal("could not clear selection at end of list")
			}
			app.Type("id:settings-search", ".blend1")
			app.WaitFor("id:default-app-extension-blend1", time.Second)
			checkBar("refresh", "open")
			checkBar("all", "clear", "apply")
		})
	}
}
