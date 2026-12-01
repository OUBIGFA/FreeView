package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/settings"
	"github.com/OUBIGFA/FreeView/internal/update"
)

var (
	updateClient update.Client
	updateApp    = core.App // build identity, replaceable in HTTP integration tests
	// working is set from the start of a check until its answer is dealt
	// with, and through a download, so only one runs at a time.
	working atomic.Bool
)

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

// checkDaily checks in the background when the last check is a day old,
// and says something only when a newer version is out.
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
	version := updateApp().Version
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		rel, found, err := updateClient.Latest(ctx, version)
		cx.Post(func() {
			working.Store(false)
			// Turning the switch off also suppresses a pending automatic
			// result; a check the user explicitly requested still replies.
			if !manual && !v.cfg.Get().AutoUpdate {
				return
			}
			if err != nil {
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
			case found:
				v.offerUpdate(rel)
			case manual:
				v.showAlert(core.AlertConfig{Title: locales.UpdateUpToDateTitle(cx), Message: locales.UpdateUpToDateMessage(cx, version),
					Cancelable: true, Actions: []core.AlertAction{{Label: locales.UpdateOk(cx), Role: core.AlertDefault}}}, func(int) {})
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
	v.showAlert(core.AlertConfig{
		Title: locales.UpdateTitle(cx, rel.Version), Message: locales.UpdateMessage(cx), Cancelable: true,
		Actions: []core.AlertAction{{Label: locales.UpdateInstall(cx), Role: core.AlertDefault}, {Label: locales.UpdateLater(cx), Role: core.AlertCancel}},
	}, func(i int) {
		if i != 0 || !working.CompareAndSwap(false, true) {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			dir, _ := updateDir()
			path, err := updateClient.Download(ctx, rel, dir)
			if err == nil {
				err = update.Launch(path)
			}
			cx.Post(func() {
				if err != nil {
					working.Store(false)
					log.Printf("update: %v", err)
					v.updateFailed(err)
				}
			})
		}()
	})
}
