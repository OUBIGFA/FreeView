package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/OUBIGFA/FreeView/internal/settings"
	"github.com/OUBIGFA/FreeView/internal/update"
)

// Exercise the real HTTP client and preference state without contacting
// GitHub or launching an installer. Only the build identity is substituted.
func updateTestApp(t *testing.T, handler http.HandlerFunc) (*nsgotest.App, *viewer) {
	t.Helper()
	t.Setenv("APPDATA", t.TempDir())
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	previousClient, previousApp := updateClient, updateApp
	updateClient = update.Client{API: server.URL, HTTP: server.Client()}
	updateApp = func() core.AppInfo { return core.AppInfo{Version: "0.0.1"} }
	t.Cleanup(func() { updateClient, updateApp = previousClient, previousApp; working.Store(false) })
	var v *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newViewer(cx)
		return preferences{v: v}.Render(cx)
	}, nsgotest.Size(1040, 700), nsgotest.PendingAlerts())
	return app, v
}

func newerRelease(w http.ResponseWriter) {
	fmt.Fprintf(w, `{"tag_name":"v99.0.0","assets":[{"name":"FreeView-99.0.0.exe","browser_download_url":"https://example.com/FreeView-99.0.0.exe","digest":"sha256:%s","size":100}]}`, strings.Repeat("a", 64))
}

func TestAutomaticUpdatesRequireOptInAndRespectInterval(t *testing.T) {
	var requests atomic.Int32
	app, v := updateTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		newerRelease(w)
	})
	app.Post(v.checkDaily)
	app.Post(func() { v.checkUpdates(false) })
	app.Settle()
	if working.Load() || requests.Load() != 0 {
		t.Fatal("disabled automatic updates started a check")
	}
	app.Post(func() {
		v.update(func(c *settings.Config) { c.AutoUpdate = true })
		v.checkDaily()
	})
	app.WaitUntil(time.Second, func() bool { return len(app.Alerts()) == 1 })
	app.Answer(1) // decline installation
	if requests.Load() != 1 {
		t.Fatal("enabled automatic updates did not check once")
	}
	app.Post(v.checkDaily)
	app.Settle()
	if working.Load() || requests.Load() != 1 {
		t.Fatal("automatic check ignored the daily interval")
	}
	app.Post(func() { v.update(func(c *settings.Config) { c.AutoUpdate = false }) })
	app.Press("id:settings-nav-about")
	app.Press("id:about-check-updates")
	// Switching pages must not discard the manual reply or strand working.
	app.Press("id:settings-nav-general")
	app.WaitUntil(time.Second, func() bool { return len(app.Alerts()) == 1 })
	if working.Load() || requests.Load() != 2 {
		t.Fatal("manual check was blocked by the switch, interval or page change")
	}
	app.Answer(1)
}

func TestDisablingAutomaticUpdatesDiscardsPendingReply(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	app, v := updateTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		newerRelease(w)
	})
	defer close(release)
	app.Post(func() {
		v.update(func(c *settings.Config) { c.AutoUpdate = true })
		v.checkDaily()
	})
	app.Settle()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("automatic request did not start")
	}
	app.Post(func() { v.update(func(c *settings.Config) { c.AutoUpdate = false }) })
	app.Settle()
	release <- struct{}{}
	app.WaitUntil(time.Second, func() bool { return !working.Load() })
	if len(app.Alerts()) != 0 {
		t.Fatal("disabled automatic updates still offered a pending update")
	}
}
