package main

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/settings"
	"github.com/OUBIGFA/FreeView/internal/update"
)

type updatePhase int

const (
	updateIdle updatePhase = iota
	updateChecking
	updateDownloading
	updateStaged
	updateInstalling
)

type updateStatus struct {
	phase      updatePhase
	version    string
	downloaded int64
	total      int64
	path       string
	manual     bool
}

var (
	updateClient          update.Client
	updateApp             = core.App // build identity, replaceable in HTTP integration tests
	launchUpdate          = update.Launch
	launchSilentUpdate    = update.LaunchSilent
	quitForUpdate         = func(cx *core.Scope) { cx.Quit() }
	otherInstancesRunning = update.OtherInstancesRunning
	updateExePath         = os.Executable
	// working is set from the start of a check until its answer is dealt
	// with, and through a download, so only one runs at a time.
	working           atomic.Bool
	updateAutoEnabled atomic.Bool
	// launchedForRestart suppresses applyStagedUpdateOnExit when the user
	// explicitly triggered an immediate relaunch install, preventing two
	// concurrent installers on shutdown.
	launchedForRestart atomic.Bool

	autoDownloadMu     sync.Mutex
	autoDownloadCancel context.CancelFunc
)

func cancelAutoUpdateDownload() {
	autoDownloadMu.Lock()
	cancel := autoDownloadCancel
	autoDownloadCancel = nil
	autoDownloadMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func setAutoDownloadCancel(cancel context.CancelFunc) {
	autoDownloadMu.Lock()
	autoDownloadCancel = cancel
	autoDownloadMu.Unlock()
}

// canUpdate is false for a development build, which has no release version.
func canUpdate() bool {
	app := updateApp()
	return app.Version != "" && !app.Development
}

func updateDir() (dir, checked string) {
	if cache, err := os.UserCacheDir(); err == nil {
		dir = filepath.Join(cache, "FreeView", "updates")
	}
	if path, err := settings.Path(); err == nil {
		checked = filepath.Join(filepath.Dir(path), "update-check")
	}
	return dir, checked
}

// loadStagedUpdate inspects the updates directory at startup so a previously
// downloaded update is surfaced in About, and an already-applied installer is
// removed cleanly.
func (v *viewer) loadStagedUpdate() {
	if !canUpdate() {
		return
	}
	cx := v.cx
	version := updateApp().Version
	go func() {
		dir, _ := updateDir()
		staged, ok := update.LoadStaged(dir, version)
		if !ok {
			return
		}
		cx.Post(func() {
			if v.updateStatus.Get().phase == updateIdle {
				v.updateStatus.Set(updateStatus{phase: updateStaged, version: staged.Version, path: staged.Path})
			}
		})
	}()
}

// applyStagedUpdateOnExit starts a verified staged installer silently after
// the last FreeView window closes, so the update takes effect on next launch.
func applyStagedUpdateOnExit() {
	if launchedForRestart.Load() || !canUpdate() || !updateAutoEnabled.Load() {
		return
	}
	dir, _ := updateDir()
	staged, ok := update.LoadStaged(dir, updateApp().Version)
	if !ok {
		return
	}
	if exe, err := updateExePath(); err == nil && otherInstancesRunning(exe) {
		return
	}
	if err := launchSilentUpdate(staged.Path); err != nil {
		log.Printf("update: silent install failed: %v", err)
	}
}

// checkDaily checks in the background when the last check is a day old,
// and downloads and stages a newer version silently for the next launch.
func (v *viewer) checkDaily() {
	if !v.cfg.Get().AutoUpdate || !canUpdate() {
		return
	}
	_, checked := updateDir()
	// Another window may currently download or run the installer. Never
	// remove the shared update directory from a timed UI callback.
	if checked == "" || !update.Due(checked, time.Now()) {
		return
	}
	v.checkUpdates(false)
}

// checkUpdates asks GitHub for a newer version. A manual check also says
// that FreeView is up to date or that the check failed.
func (v *viewer) checkUpdates(manual bool) {
	if !manual && !v.cfg.Get().AutoUpdate {
		return
	}
	// The viewer owns the reply, so closing or changing the About page
	// cannot discard it and leave the shared busy flag set forever.
	cx := v.cx
	if !canUpdate() {
		if manual {
			v.showAlert(core.AlertConfig{Title: locales.AppName(cx), Message: locales.AboutDevelopment(cx), Cancelable: true,
				Actions: []core.AlertAction{{Label: locales.UpdateOk(cx), Role: core.AlertDefault}}}, func(int) {})
		}
		return
	}
	if !working.CompareAndSwap(false, true) {
		return
	}
	prevStatus := v.updateStatus.Get()
	if manual {
		v.updateStatus.Set(updateStatus{phase: updateChecking, manual: true})
	}
	version := updateApp().Version
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		rel, found, err := updateClient.Latest(ctx, version)
		cx.Post(func() {
			working.Store(false)
			restore := func() {
				if prevStatus.phase == updateStaged {
					v.updateStatus.Set(prevStatus)
				} else {
					v.updateStatus.Set(updateStatus{})
				}
			}
			// Turning the switch off also suppresses a pending automatic
			// result; a check the user explicitly requested still replies.
			if !manual && !v.cfg.Get().AutoUpdate {
				restore()
				return
			}
			if err != nil {
				restore()
				log.Printf("update: %v", err)
				if manual {
					v.updateFailed(err)
				}
				return
			}
			if _, checked := updateDir(); checked != "" {
				update.Mark(checked, time.Now())
			}
			switch {
			case found && !manual:
				v.downloadUpdate(rel, false)
			case found:
				restore()
				v.offerUpdate(rel)
			case manual:
				v.updateStatus.Set(updateStatus{})
				v.showAlert(core.AlertConfig{Title: locales.UpdateUpToDateTitle(cx), Message: locales.UpdateUpToDateMessage(cx, version),
					Cancelable: true, Actions: []core.AlertAction{{Label: locales.UpdateOk(cx), Role: core.AlertDefault}}}, func(int) {})
			default:
				restore()
			}
		})
	}()
}

func (v *viewer) updateFailed(err error) {
	cx := v.cx
	v.showAlert(core.AlertConfig{Title: locales.UpdateFailedTitle(cx), Message: locales.UpdateFailedMessage(cx, err.Error()),
		Cancelable: true, Actions: []core.AlertAction{{Label: locales.UpdateOk(cx), Role: core.AlertDefault}}}, func(int) {})
}

// offerUpdate asks whether to install rel. The installer quits FreeView,
// installs and opens the new version, so nothing follows a good launch.
func (v *viewer) offerUpdate(rel update.Release) {
	cx := v.cx
	st := v.updateStatus.Get()
	message := locales.UpdateMessage(cx)
	actionLabel := locales.UpdateInstall(cx)
	if st.phase == updateStaged && st.version == rel.Version {
		message = locales.UpdateReadyPrompt(cx, rel.Version)
		actionLabel = locales.UpdateInstallNow(cx)
	}
	v.showAlert(core.AlertConfig{
		Title: locales.UpdateTitle(cx, rel.Version), Message: message, Cancelable: true,
		Actions: []core.AlertAction{{Label: actionLabel, Role: core.AlertDefault}, {Label: locales.UpdateLater(cx), Role: core.AlertCancel}},
	}, func(i int) {
		if i != 0 {
			return
		}
		v.downloadUpdate(rel, true)
	})
}

// installStagedNow launches an already-verified staged installer detached and
// immediately quits FreeView so Windows releases FreeView.exe before the
// installer writes the new version and relaunches it.
func (v *viewer) installStagedNow() {
	st := v.updateStatus.Get()
	if st.phase != updateStaged || st.path == "" {
		return
	}
	if !working.CompareAndSwap(false, true) {
		return
	}
	cx := v.cx
	v.updateStatus.Set(updateStatus{phase: updateInstalling, version: st.version, path: st.path, manual: true})
	go func() {
		// About can stay open for hours after the original verification.
		dir, _ := updateDir()
		staged, ok := update.LoadStaged(dir, updateApp().Version)
		if !ok || staged.Path != st.path || staged.Version != st.version {
			cx.Post(func() {
				working.Store(false)
				v.updateStatus.Set(updateStatus{})
				v.updateFailed(errors.New(locales.UpdateInvalidInstaller(cx)))
			})
			return
		}
		err := launchUpdate(staged.Path)
		cx.Post(func() {
			working.Store(false)
			if err != nil {
				v.updateStatus.Set(st)
				log.Printf("update: %v", err)
				v.updateFailed(err)
				return
			}
			launchedForRestart.Store(true)
			quitForUpdate(cx)
		})
	}()
}

// downloadUpdate downloads and verifies rel. In manual mode it shows progress
// and launches the installer immediately; in automatic mode it stages the
// verified installer quietly for installation on exit.
func (v *viewer) downloadUpdate(rel update.Release, manual bool) {
	if !working.CompareAndSwap(false, true) {
		return
	}
	cx := v.cx
	v.updateStatus.Set(updateStatus{phase: updateDownloading, version: rel.Version, total: rel.Size, manual: manual})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		if !manual {
			setAutoDownloadCancel(cancel)
			defer setAutoDownloadCancel(nil)
		}
		defer cancel()
		dir, _ := updateDir()
		path, err := updateClient.DownloadProgress(ctx, rel, dir, func(downloaded, total int64) {
			cx.Post(func() {
				cur := v.updateStatus.Get()
				if cur.phase == updateDownloading && cur.version == rel.Version {
					v.updateStatus.Set(updateStatus{phase: updateDownloading, version: rel.Version, downloaded: downloaded, total: total, manual: manual})
				}
			})
		})
		var staged update.Staged
		if err == nil {
			staged, err = update.Stage(dir, rel, path)
		}
		if err != nil {
			cx.Post(func() {
				working.Store(false)
				v.updateStatus.Set(updateStatus{})
				if !manual && (errors.Is(err, context.Canceled) || !v.cfg.Get().AutoUpdate) {
					return
				}
				log.Printf("update: %v", err)
				if manual {
					v.updateFailed(err)
				}
			})
			return
		}
		if !manual {
			cx.Post(func() {
				working.Store(false)
				if !v.cfg.Get().AutoUpdate {
					v.updateStatus.Set(updateStatus{})
					return
				}
				v.updateStatus.Set(updateStatus{phase: updateStaged, version: staged.Version, path: staged.Path})
			})
			return
		}
		cx.Post(func() {
			v.updateStatus.Set(updateStatus{phase: updateInstalling, version: staged.Version, path: staged.Path, manual: true})
		})
		err = launchUpdate(staged.Path)
		cx.Post(func() {
			working.Store(false)
			if err != nil {
				v.updateStatus.Set(updateStatus{phase: updateStaged, version: staged.Version, path: staged.Path})
				log.Printf("update: %v", err)
				v.updateFailed(err)
				return
			}
			launchedForRestart.Store(true)
			quitForUpdate(cx)
		})
	}()
}

func updateStatusText(cx *core.Scope, st updateStatus) string {
	switch st.phase {
	case updateChecking:
		return locales.UpdateChecking(cx)
	case updateDownloading:
		if st.total > 0 {
			pct := int(min(100, st.downloaded*100/st.total))
			return locales.UpdateDownloading(cx, st.version, strconv.Itoa(pct), formatBytes(st.downloaded), formatBytes(st.total))
		}
		return locales.UpdateDownloadingShort(cx, st.version)
	case updateStaged:
		return locales.UpdateReady(cx, st.version)
	case updateInstalling:
		return locales.UpdateInstalling(cx, st.version)
	default:
		return ""
	}
}
