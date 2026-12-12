package main

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/OUBIGFA/FreeView/internal/imageconversion"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// Headless UI fixtures must not depend on the host's installed packages or
// spawn a PowerShell query for every unrelated preferences test. The native
// package query is exercised separately by internal/imageconversion tests.
func init() {
	conversionStateQuery = func() (imageconversion.Status, error) { return imageconversion.Status{}, nil }
	// The compression switch lives in HKCU; UI tests must never read or write it.
	compressionQuery = func() (bool, error) { return false, nil }
	changeCompression = func(bool) error { return nil }
}

// The compression switch starts off, stays locked until the menu component is
// ready, and writes only when the user flips it.
func TestCompressionSwitchIsOptIn(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	oldQuery, oldChange := conversionStateQuery, changeConversion
	oldCompress, oldSetCompress := compressionQuery, changeCompression
	defer func() {
		conversionStateQuery, changeConversion = oldQuery, oldChange
		compressionQuery, changeCompression = oldCompress, oldSetCompress
	}()
	var mu sync.Mutex
	installed, stored := false, false
	var writes []bool
	conversionStateQuery = func() (imageconversion.Status, error) {
		mu.Lock()
		defer mu.Unlock()
		return imageconversion.Status{Installed: installed, Ready: installed}, nil
	}
	changeConversion = func(on bool) error {
		mu.Lock()
		defer mu.Unlock()
		installed = on
		return nil
	}
	compressionQuery = func() (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		return stored, nil
	}
	changeCompression = func(on bool) error {
		mu.Lock()
		defer mu.Unlock()
		stored = on
		writes = append(writes, on)
		return nil
	}
	var v *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newViewer(cx)
		return preferences{v: v}.Render(cx)
	}, nsgotest.Size(1040, 700))
	t.Cleanup(func() { waitViewerSettingsSaved(t, app, v) })
	app.Press("id:settings-nav-files")
	app.WaitUntil(time.Second, func() bool { return v.conversionState.Get().loaded })
	// Locked while conversion is off; nsgotest refuses to press a disabled view.
	if app.Enabled("id:image-compression") || v.conversionCompress.Get() || len(writes) != 0 {
		t.Fatal("compression changed before the conversion component was enabled")
	}
	app.Press("id:image-conversion")
	app.WaitUntil(time.Second, func() bool { return !v.conversionBusy.Get() && v.conversionState.Get().status.Ready })
	if !app.Enabled("id:image-compression") || v.conversionCompress.Get() {
		t.Fatal("enabling conversion must unlock compression and leave it off")
	}
	app.Press("id:image-compression")
	app.WaitUntil(time.Second, func() bool { return v.conversionCompress.Get() })
	app.Press("id:image-compression")
	app.WaitUntil(time.Second, func() bool { return !v.conversionCompress.Get() })
	mu.Lock()
	defer mu.Unlock()
	if len(writes) != 2 || !writes[0] || writes[1] || stored {
		t.Fatalf("unexpected compression writes: %v", writes)
	}
}

// An older registered component (one that predates the bundled build, like
// the pre-compression menu that ignored the switch) is not shown as working:
// compression stays locked and one Update press re-registers the bundle.
func TestOutdatedConversionOffersUpdate(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	oldQuery, oldChange := conversionStateQuery, changeConversion
	defer func() { conversionStateQuery, changeConversion = oldQuery, oldChange }()
	var mu sync.Mutex
	outdated := true
	var calls []bool
	conversionStateQuery = func() (imageconversion.Status, error) {
		mu.Lock()
		defer mu.Unlock()
		return imageconversion.Status{Installed: true, Ready: true, Version: "1.0.2.0", Outdated: outdated}, nil
	}
	changeConversion = func(on bool) error {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, on)
		outdated = false
		return nil
	}
	var v *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newViewer(cx)
		return preferences{v: v}.Render(cx)
	}, nsgotest.Size(1040, 700))
	t.Cleanup(func() { waitViewerSettingsSaved(t, app, v) })
	app.Press("id:settings-nav-files")
	app.WaitUntil(time.Second, func() bool { return v.conversionState.Get().loaded })
	if !app.Exists("id:image-conversion-update") || app.Enabled("id:image-compression") {
		t.Fatal("an outdated component must offer Update and lock compression")
	}
	app.Press("id:image-conversion-update")
	app.WaitUntil(time.Second, func() bool { return !v.conversionBusy.Get() && !v.conversionState.Get().status.Outdated })
	if app.Exists("id:image-conversion-update") || !app.Enabled("id:image-compression") {
		t.Fatal("after the update the button must go and compression unlock")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 1 || !calls[0] {
		t.Fatalf("update must enable the bundled component once, got %v", calls)
	}
}

// The external package manager is replaced at its action boundary. Rendering,
// asynchronous completion, switches and error presentation remain real.
func TestImageConversionOnlyChangesAfterClick(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	oldQuery, oldChange := conversionStateQuery, changeConversion
	defer func() { conversionStateQuery, changeConversion = oldQuery, oldChange }()
	var mu sync.Mutex
	var installed, fail bool
	var calls []bool
	conversionStateQuery = func() (imageconversion.Status, error) {
		mu.Lock()
		defer mu.Unlock()
		return imageconversion.Status{Installed: installed, Ready: installed}, nil
	}
	changeConversion = func(on bool) error {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, on)
		if fail {
			return errors.New("fixture registration failed")
		}
		installed = on
		return nil
	}
	var v *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newViewer(cx)
		return preferences{v: v}.Render(cx)
	}, nsgotest.Size(1040, 700), nsgotest.PendingAlerts())
	t.Cleanup(func() { waitViewerSettingsSaved(t, app, v) })
	app.Press("id:settings-nav-files")
	app.WaitUntil(time.Second, func() bool { return v.conversionState.Get().loaded })
	if v.conversionState.Get().status.Installed || len(calls) != 0 {
		t.Fatal("opening settings enabled the optional component")
	}
	app.Press("id:image-conversion")
	app.WaitUntil(time.Second, func() bool { return !v.conversionBusy.Get() && v.conversionState.Get().status.Ready })
	app.Press("id:image-conversion")
	app.WaitUntil(time.Second, func() bool { return !v.conversionBusy.Get() && !v.conversionState.Get().status.Installed })
	mu.Lock()
	fail = true
	mu.Unlock()
	app.Press("id:image-conversion")
	app.Press("id:settings-nav-general") // changing pages must not discard the result
	app.WaitUntil(time.Second, func() bool { return !v.conversionBusy.Get() && len(app.Alerts()) == 1 })
	if v.conversionState.Get().status.Installed {
		t.Fatal("a failed registration was shown as enabled")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 3 || !calls[0] || calls[1] || !calls[2] {
		t.Fatalf("unexpected changes: %v", calls)
	}
}

func TestConversionCompletionSurvivesRefreshDuringInstall(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	oldQuery, oldChange := conversionStateQuery, changeConversion
	defer func() { conversionStateQuery, changeConversion = oldQuery, oldChange }()
	var mu sync.Mutex
	installed := false
	started, finish := make(chan struct{}), make(chan struct{})
	conversionStateQuery = func() (imageconversion.Status, error) {
		mu.Lock()
		defer mu.Unlock()
		return imageconversion.Status{Installed: installed, Ready: installed}, nil
	}
	changeConversion = func(bool) error {
		close(started)
		<-finish
		mu.Lock()
		installed = true
		mu.Unlock()
		return nil
	}
	var v *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newViewer(cx)
		return preferences{v: v}.Render(cx)
	}, nsgotest.Size(1040, 700))
	t.Cleanup(func() { waitViewerSettingsSaved(t, app, v) })
	app.Press("id:settings-nav-files")
	app.WaitUntil(time.Second, func() bool { return v.conversionState.Get().loaded })
	app.Press("id:image-conversion")
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("install did not start")
	}
	// Reopening settings requests another status while the UAC operation runs.
	app.Post(v.refreshConversion)
	app.Settle()
	close(finish)
	app.WaitUntil(time.Second, func() bool { return !v.conversionBusy.Get() })
	if !v.conversionState.Get().status.Ready {
		t.Fatal("a refresh discarded the completed installation")
	}
}
