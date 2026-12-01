package main

import (
	"context"
	"errors"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/catalog"
	"github.com/OUBIGFA/FreeView/internal/designpreview"
	"github.com/OUBIGFA/FreeView/internal/picture"
	"github.com/OUBIGFA/FreeView/internal/settings"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// These process boundaries are replaceable in UI tests; decoding itself is
// exercised separately against the real pinned DLLs and worker executable.
var renderDesign = designpreview.Decode
var componentState = designpreview.State
var installShell = designpreview.InstallShell
var uninstallShell = designpreview.UninstallShell
var installGhostscript = func() error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	dir, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	path, err := designpreview.Download(ctx, &http.Client{Timeout: 15 * time.Minute}, designpreview.Components.Ghostscript, filepath.Join(dir, "FreeView", "components"))
	if err != nil {
		return err
	}
	return designpreview.InstallGhostscript(path)
}
var componentWorking atomic.Bool // Windows Installer is shared by all FreeView windows

type designComponents struct {
	status designpreview.Status
	err    error
	loaded bool
}

func (v *viewer) refreshDesignComponents() {
	query := componentState
	go func() {
		state, err := query()
		v.cx.Post(func() { v.designState.Set(designComponents{state, err, true}) })
	}()
}

// Preference changes cancel both picture reads and directory thumbnails. An
// already-running child cannot reinsert a preview after the option is disabled.
func (v *viewer) reloadDesignCatalog() {
	v.cancelReads()
	v.loadSeq++
	v.openSeq++
	v.cache = map[string]picture.Picture{}
	v.cacheOrder = nil
	v.next = shown{}
	v.extras.thumbCancel()
	v.extras.thumbWork, v.extras.thumbCancel = context.WithCancel(context.Background())
	v.extras.thumbs = map[string]*image.RGBA{}
	v.extras.thumbAsked = map[string]bool{}
	v.extras.thumbOrder = nil
	v.extras.thumbsAdded.Update(func(n int) int { return n + 1 })
	if v.cfg.Get().DesignPreviews && v.pendingDesign != "" {
		v.open(v.pendingDesign)
		return
	}
	if v.cat == nil {
		return
	}
	target := v.cat.Archive
	if target == "" {
		target = v.cat.Dir
		if i := v.index.Get(); i >= 0 && i < len(v.cat.Items) && (v.cfg.Get().DesignPreviews || catalog.IsImage(v.cat.Items[i].Name)) {
			target = v.cat.Items[i].Path
		}
	}
	v.open(target)
}

func (v *viewer) componentAction(action func() error) {
	if !componentWorking.CompareAndSwap(false, true) {
		return
	}
	v.designBusy.Set(true)
	v.shellSeq++
	seq := v.shellSeq
	queryShell := shellStateQuery
	go func() {
		err := action()
		state, stateErr := componentState()
		shell, shellErr := queryShell()
		componentWorking.Store(false)
		v.cx.Post(func() {
			v.designBusy.Set(false)
			v.designState.Set(designComponents{state, stateErr, true})
			if seq == v.shellSeq {
				v.shellState.Set(shellSnapshot{shell, shellErr, true})
			}
			if err != nil && !errors.Is(err, designpreview.ErrCanceled) {
				v.cx.ShowAlert(core.AlertConfig{Title: locales.DesignComponents(v.cx), Message: locales.DesignInstallFailed(v.cx, err.Error()), Cancelable: true,
					Actions: []core.AlertAction{{Label: locales.UpdateOk(v.cx), Role: core.AlertDefault}}}, func(int) {})
			}
		})
	}()
}

func (p preferences) designGroup(cx *core.Scope) ui.SettingsGroup {
	v := p.v
	button := func(id, text string, action func() error) core.Node {
		return ui.Button{TestID: id, Text: text, Variant: ui.ButtonOutline, TextStyle: core.Style{FontSize: textBody}, Style: buttonStyle(),
			Disabled: func() bool { return v.designBusy.Get() }, OnPress: func() { v.componentAction(action) }}
	}
	// Only the live component-status region rebuilds after an installer returns;
	// it keeps the preferences page's scroll position and search metadata stable.
	status := core.Dynamic(func(cx *core.Scope) core.Node {
		state := v.designState.Get()
		text := locales.DesignNotInstalled(cx)
		if !state.loaded {
			text = locales.DesignChecking(cx)
		}
		if state.status.Installed {
			text = locales.DesignInstalled(cx, state.status.Version, strings.Join(state.status.Formats, ", "))
		}
		if state.err != nil {
			text = locales.DesignInstallFailed(cx, state.err.Error())
		}
		if v.designBusy.Get() {
			text = locales.DesignWorking(cx)
		}
		controls := []core.Node{button("design-shell-install", locales.DesignInstallOrChange(cx), installShell)}
		if state.status.Installed {
			controls = append(controls, button("design-shell-remove", locales.DesignRemove(cx), uninstallShell))
		}
		colors := ui.ColorsOf(cx)
		return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
			ui.Text(text, textSmall, ui.Regular, colors.Muted), core.View{Style: core.Style{Direction: core.Row, Gap: 8, Wrap: core.Wrap}, Children: controls},
		}}
	})
	gsStatus := ui.Textf(func() string {
		if v.designState.Get().status.Ghostscript != "" {
			return locales.DesignGSInstalled(cx)
		}
		return locales.DesignGSHint(cx)
	}, textSmall, ui.Regular, ui.ColorsOf(cx).Muted)
	return ui.SettingsGroup{ID: "design", Title: locales.DesignComponents(cx), Items: []ui.SettingsItem{
		{ID: "design-previews", Title: locales.DesignEnable(cx), Description: locales.DesignEnableHint(cx),
			Control: toggle(func(c settings.Config) bool { return c.DesignPreviews }, func(c *settings.Config, on bool) { c.DesignPreviews = on }, v, "design-previews")},
		{ID: "design-shell", Title: locales.DesignShell(cx), Description: locales.DesignShellHint(cx), Stacked: true, Control: status},
		{ID: "design-providers", Title: locales.DesignProviders(cx), Description: locales.DesignProvidersHint(cx), Stacked: true, Control: p.shellProviders(cx)},
		{ID: "design-overlays", Title: locales.DesignOverlays(cx), Description: locales.DesignOverlaysHint(cx), Stacked: true, Control: p.shellOverlays(cx)},
		{ID: "design-gs", Title: "Ghostscript", Stacked: true, Control: core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
			gsStatus, core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{button("design-gs-install", locales.DesignGSInstall(cx), installGhostscript)}},
		}}},
	}}
}
