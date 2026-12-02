package main

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/OUBIGFA/FreeView/internal/catalog"
	"github.com/OUBIGFA/FreeView/internal/designpreview"
	"github.com/OUBIGFA/FreeView/internal/settings"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestShellOverlayControlsOnlyWriteAfterClick(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	oldQuery, oldSet, oldRestore, oldState := shellStateQuery, setShellOverlay, restoreShellOverlay, componentState
	defer func() {
		shellStateQuery = oldQuery
		setShellOverlay = oldSet
		restoreShellOverlay = oldRestore
		componentState = oldState
	}()
	componentState = func() (designpreview.Status, error) { return designpreview.Status{}, nil }
	var mu sync.Mutex
	var calls []string
	shown, managed := false, false
	shellStateQuery = func() (designpreview.ShellState, error) {
		mu.Lock()
		defer mu.Unlock()
		return designpreview.ShellState{ShowIcons: true, Formats: []designpreview.ShellFormat{{Extension: ".psd", OverlayVisible: shown, OverlayManaged: managed,
			Thumbnail: designpreview.ShellProvider{Name: "Existing PSD provider", CLSID: "fixture"}, Preview: designpreview.ShellProvider{Name: "Another previewer", CLSID: "fixture"}}}}, nil
	}
	setShellOverlay = func(ext string, show bool) error {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, ext)
		shown, managed = show, true
		return nil
	}
	restoreShellOverlay = func(ext string) error {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, "restore"+ext)
		shown, managed = false, false
		return nil
	}
	var v *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { v = newViewer(cx); return preferences{v: v}.Render(cx) }, nsgotest.Size(1040, 700), nsgotest.PendingAlerts())
	t.Cleanup(func() { waitViewerSettingsSaved(t, app, v) })
	app.Press("id:settings-nav-files")
	app.WaitUntil(time.Second, func() bool { return v.shellState.Get().loaded })
	if !strings.Contains(strings.Join(app.Texts(), " "), "Existing PSD provider") {
		t.Fatal("effective provider not displayed")
	}
	mu.Lock()
	initialCalls := len(calls)
	mu.Unlock()
	if initialCalls != 0 {
		t.Fatal("opening settings changed the registry")
	}
	app.Press("id:design-overlay-psd")
	app.WaitUntil(time.Second, func() bool { return !v.designBusy.Get() && v.shellState.Get().state.Formats[0].OverlayManaged })
	app.Press("id:design-overlay-restore-psd")
	app.WaitUntil(time.Second, func() bool { return !v.designBusy.Get() && !v.shellState.Get().state.Formats[0].OverlayManaged })
	mu.Lock()
	got := strings.Join(calls, ",")
	mu.Unlock()
	if got != ".psd,restore.psd" {
		t.Fatalf("wrong actions: %s", got)
	}
	setShellOverlay = func(string, bool) error { return errors.New("fixture registry access denied") }
	app.Press("id:design-overlay-psd")
	app.WaitUntil(time.Second, func() bool { return !v.designBusy.Get() && len(app.Alerts()) == 1 })
	app.Answer(0)
	if v.shellState.Get().state.Formats[0].OverlayVisible {
		t.Fatal("failed change shown as enabled")
	}
}

func TestDesignSettingsDoNotInstallUntilClicked(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	oldState, oldInstall, oldGS := componentState, installShell, installGhostscript
	defer func() { componentState = oldState; installShell = oldInstall; installGhostscript = oldGS }()
	componentState = func() (designpreview.Status, error) { return designpreview.Status{}, nil }
	var installs, gs atomic.Int32
	installShell = func() error { installs.Add(1); return designpreview.ErrCanceled }
	installGhostscript = func() error { gs.Add(1); return errors.New("fixture download failed") }
	var v *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { v = newViewer(cx); return preferences{v: v}.Render(cx) }, nsgotest.Size(1040, 700), nsgotest.PendingAlerts())
	t.Cleanup(func() { waitViewerSettingsSaved(t, app, v) })
	app.Press("id:settings-nav-files")
	if installs.Load() != 0 || gs.Load() != 0 {
		t.Fatal("opening settings installed a component")
	}
	app.Press("id:design-previews")
	app.Post(func() {
		if !v.cfg.Get().DesignPreviews {
			t.Error("switch did not enable app previews")
		}
	})
	app.Settle()
	if installs.Load() != 0 || gs.Load() != 0 {
		t.Fatal("app switch installed system components")
	}
	app.Press("id:design-shell-install")
	app.WaitUntil(time.Second, func() bool { return !v.designBusy.Get() && installs.Load() == 1 })
	app.Press("id:design-gs-install")
	app.WaitUntil(time.Second, func() bool { return !v.designBusy.Get() && gs.Load() == 1 })
	if len(app.Alerts()) != 1 {
		t.Fatalf("failed download must display an error: %v", app.Alerts())
	}
	app.Answer(0)
	app.Press("id:reset")
	app.Answer(0)
	app.Post(func() {
		if v.cfg.Get().DesignPreviews {
			t.Error("reset did not disable previews")
		}
	})
	app.Settle()
	if installs.Load() != 1 || gs.Load() != 1 {
		t.Fatal("reset changed a system component")
	}
}

func TestDisablingDesignPreviewsCancelsPendingDecode(t *testing.T) {
	app, v := inspectViewer(t)
	old := renderDesign
	defer func() { renderDesign = old }()
	started, finished := make(chan struct{}), make(chan struct{})
	renderDesign = func(ctx context.Context, data []byte, size int) (*image.RGBA, error) {
		close(started)
		<-ctx.Done()
		close(finished)
		return nil, ctx.Err()
	}
	path := filepath.Join(t.TempDir(), "sample.ai")
	os.WriteFile(path, []byte("%PDF-fixture"), 0600)
	app.Post(func() {
		v.update(func(c *settings.Config) {
			c.DesignPreviews = true
			c.ShowInfo = true
		})
		v.open(path)
	})
	app.Settle()
	app.WaitUntil(2*time.Second, func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	})
	app.WaitUntil(time.Second, func() bool {
		return app.Exists("id:info") && strings.Contains(infoContents(app), "Active reads 1")
	})
	app.Post(func() { v.update(func(c *settings.Config) { c.DesignPreviews = false }) })
	app.Settle()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("decode was not canceled")
	}
	app.WaitUntil(time.Second, func() bool { return v.count.Get() == 0 && v.cacheStats.Get().active == 0 })
	app.Post(func() {
		if !v.img.Get().src.Empty() || len(v.cache) != 0 {
			t.Error("disabled preview returned")
		}
	})
	app.Settle()
}

func TestDesignSVGUsesUpstreamOnlyWhenEnabled(t *testing.T) {
	old := renderDesign
	defer func() { renderDesign = old }()
	calls := 0
	renderDesign = func(ctx context.Context, data []byte, size int) (*image.RGBA, error) {
		calls++
		return image.NewRGBA(image.Rect(0, 0, 32, 32)), nil
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "text.svg")
	os.WriteFile(path, []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32"><text x="0" y="20">Text</text></svg>`), 0600)
	cat, _, err := catalog.Open(context.Background(), path, catalog.Order{})
	if err != nil {
		t.Fatal(err)
	}
	for _, on := range []bool{false, true} {
		pic, err := readPictureWithDesign(context.Background(), cat, cat.Items[0], on)
		if err != nil {
			t.Fatal(err)
		}
		if pic.Preview != on {
			t.Fatalf("enabled=%v: preview=%v", on, pic.Preview)
		}
	}
	if calls != 1 {
		t.Fatalf("engine calls=%d", calls)
	}
}
