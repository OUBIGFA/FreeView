package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/OUBIGFA/FreeView/internal/settings"
	"github.com/OUBIGFA/FreeView/internal/update"
)

var testInstallerPayload = []byte("freeview-test-installer-payload")

func testInstallerDigest() string {
	sum := sha256.Sum256(testInstallerPayload)
	return hex.EncodeToString(sum[:])
}

// Exercise the real HTTP client and preference state without contacting
// GitHub or launching an installer. Only the build identity is substituted.
func updateTestApp(t *testing.T, handler http.HandlerFunc) (*nsgotest.App, *viewer) {
	t.Helper()
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	previousClient, previousApp := updateClient, updateApp
	previousLaunch, previousSilent := launchUpdate, launchSilentUpdate
	previousQuit := quitForUpdate
	previousOther, previousExe := otherInstancesRunning, updateExePath
	updateClient = update.Client{API: server.URL, HTTP: server.Client()}
	updateApp = func() core.AppInfo { return core.AppInfo{Version: "0.0.1"} }
	launchUpdate = func(string) error { return nil }
	launchSilentUpdate = func(string) error { return nil }
	quitForUpdate = func(*core.Scope) {}
	otherInstancesRunning = func(string) bool { return false }
	updateExePath = func() (string, error) { return "FreeView.exe", nil }
	t.Cleanup(func() {
		cancelAutoUpdateDownload()
		updateClient, updateApp = previousClient, previousApp
		launchUpdate, launchSilentUpdate = previousLaunch, previousSilent
		quitForUpdate = previousQuit
		otherInstancesRunning, updateExePath = previousOther, previousExe
		working.Store(false)
		updateAutoEnabled.Store(false)
		launchedForRestart.Store(false)
	})
	var v *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newViewer(cx)
		return preferences{v: v}.Render(cx)
	}, nsgotest.Size(1040, 700), nsgotest.PendingAlerts())
	return app, v
}

func newerRelease(w http.ResponseWriter, r *http.Request) {
	fmt.Fprintf(w, `{"tag_name":"v99.0.0","assets":[{"name":"FreeView-99.0.0.exe","browser_download_url":"http://%s/download/FreeView-99.0.0.exe","digest":"sha256:%s","size":%d}]}`,
		r.Host, testInstallerDigest(), len(testInstallerPayload))
}

func TestAutomaticUpdatesRequireOptInAndRespectInterval(t *testing.T) {
	var requests atomic.Int32
	var downloads atomic.Int32
	app, v := updateTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/download/FreeView-99.0.0.exe" {
			downloads.Add(1)
			w.Write(testInstallerPayload)
			return
		}
		requests.Add(1)
		newerRelease(w, r)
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
	app.WaitUntil(2*time.Second, func() bool { return v.updateStatus.Get().phase == updateStaged && !working.Load() })
	if len(app.Alerts()) != 0 {
		t.Fatal("automatic update showed an intrusive alert instead of staging silently")
	}
	if requests.Load() != 1 || downloads.Load() != 1 {
		t.Fatalf("requests=%d downloads=%d, want 1 and 1", requests.Load(), downloads.Load())
	}
	// Exit applies the staged installer silently when auto-update is on and no other instance runs.
	var silentPaths []string
	var mu sync.Mutex
	launchSilentUpdate = func(path string) error {
		mu.Lock()
		silentPaths = append(silentPaths, path)
		mu.Unlock()
		return nil
	}
	otherInstancesRunning = func(string) bool { return true }
	applyStagedUpdateOnExit()
	if len(silentPaths) != 0 {
		t.Fatal("silent install ran while another FreeView instance was still open")
	}
	otherInstancesRunning = func(string) bool { return false }
	applyStagedUpdateOnExit()
	if len(silentPaths) != 1 {
		t.Fatalf("applyStagedUpdateOnExit launched %d times, want 1", len(silentPaths))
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

func TestManualInstallDownloadsShowsStatusAndReportsLaunchErrors(t *testing.T) {
	var launched atomic.Int32
	app, v := updateTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/download/FreeView-99.0.0.exe" {
			w.Write(testInstallerPayload)
			return
		}
		newerRelease(w, r)
	})
	launchUpdate = func(path string) error {
		launched.Add(1)
		return errors.New("installer exit status 1")
	}
	app.Post(func() { v.checkUpdates(true) })
	app.WaitUntil(time.Second, func() bool { return len(app.Alerts()) == 1 })
	app.Answer(0) // click "Download and install"
	app.WaitUntil(2*time.Second, func() bool { return len(app.Alerts()) == 1 && !working.Load() })
	if launched.Load() != 1 {
		t.Fatalf("launched = %d, want 1", launched.Load())
	}
	if v.updateStatus.Get().phase != updateStaged {
		t.Fatalf("after failed launch, status = %+v, want staged preserved", v.updateStatus.Get())
	}
	app.Answer(0) // dismiss failure alert
}

func TestInstallStagedNowQuitsAfterDetachedLaunchAndSkipsExitInstall(t *testing.T) {
	var launched, quitCalls, silentCalls atomic.Int32
	app, v := updateTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/download/FreeView-99.0.0.exe" {
			w.Write(testInstallerPayload)
			return
		}
		newerRelease(w, r)
	})
	launchUpdate = func(path string) error {
		launched.Add(1)
		return nil
	}
	launchSilentUpdate = func(path string) error {
		silentCalls.Add(1)
		return nil
	}
	quitForUpdate = func(*core.Scope) {
		quitCalls.Add(1)
	}
	app.Post(func() {
		v.update(func(c *settings.Config) { c.AutoUpdate = true })
		v.checkDaily()
	})
	app.WaitUntil(2*time.Second, func() bool { return v.updateStatus.Get().phase == updateStaged && !working.Load() })
	app.Post(v.installStagedNow)
	app.WaitUntil(2*time.Second, func() bool { return quitCalls.Load() == 1 && !working.Load() })
	if launched.Load() != 1 {
		t.Fatalf("launched = %d, want 1", launched.Load())
	}
	// Because immediate install already launched the detached installer,
	// shutdown must not launch a second silent installer.
	applyStagedUpdateOnExit()
	if silentCalls.Load() != 0 {
		t.Fatalf("applyStagedUpdateOnExit ran %d times after immediate install, want 0", silentCalls.Load())
	}
}

func TestInstallStagedNowRechecksDownloadedFile(t *testing.T) {
	app, v := updateTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/download/FreeView-99.0.0.exe" {
			w.Write(testInstallerPayload)
			return
		}
		newerRelease(w, r)
	})
	var launched atomic.Bool
	launchUpdate = func(string) error {
		launched.Store(true)
		return nil
	}
	app.Post(func() {
		v.update(func(c *settings.Config) { c.AutoUpdate = true })
		v.checkDaily()
	})
	app.WaitUntil(2*time.Second, func() bool { return v.updateStatus.Get().phase == updateStaged && !working.Load() })
	path := v.updateStatus.Get().path
	if err := os.WriteFile(path, make([]byte, len(testInstallerPayload)), 0o600); err != nil {
		t.Fatal(err)
	}
	app.Post(v.installStagedNow)
	app.WaitUntil(2*time.Second, func() bool { return !working.Load() && len(app.Alerts()) > 0 })
	if launched.Load() || v.updateStatus.Get().phase != updateIdle {
		t.Fatal("changed installer must be rejected and the check button re-enabled")
	}
	app.Answer(0)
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
		newerRelease(w, r)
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
	if v.updateStatus.Get().phase != updateIdle {
		t.Fatalf("disabled automatic updates left status %+v", v.updateStatus.Get())
	}
}
