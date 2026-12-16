package main

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/catalog"
	"github.com/OUBIGFA/FreeView/internal/designpreview"
	"github.com/OUBIGFA/FreeView/internal/settings"
	"github.com/OUBIGFA/FreeView/internal/update"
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
	client := update.NewHTTPClient()
	client.Timeout = 15 * time.Minute
	path, err := designpreview.Download(ctx, client, designpreview.Components.Ghostscript, filepath.Join(dir, "FreeView", "components"))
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
	v.resetFileCache()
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
				v.showAlert(core.AlertConfig{Title: locales.DesignComponents(v.cx), Message: locales.DesignInstallFailed(v.cx, err.Error()), Cancelable: true,
					Actions: []core.AlertAction{{Label: locales.UpdateOk(v.cx), Role: core.AlertDefault}}}, func(int) {})
			}
		})
	}()
}

func (p preferences) designGroups(cx *core.Scope) []ui.SettingsGroup {
	v := p.v
	button := func(id, text string, action func() error) core.Node {
		return ui.Button{TestID: id, Text: text, Variant: ui.ButtonOutline, TextStyle: core.Style{FontSize: textBody}, Style: buttonStyle(),
			Disabled: func() bool { return v.designBusy.Get() }, OnPress: func() { v.componentAction(action) }}
	}
	// The live state is each row's value line; only the button list
	// rebuilds, which keeps the page's scroll position and search stable.
	shellState := func() string {
		state := v.designState.Get()
		switch {
		case v.designBusy.Get():
			return locales.DesignWorking(cx)
		case state.err != nil:
			return locales.DesignInstallFailed(cx, state.err.Error())
		case !state.loaded:
			return locales.DesignChecking(cx)
		case state.status.Installed:
			return locales.DesignInstalled(cx, state.status.Version, strings.Join(state.status.Formats, ", "))
		}
		return locales.DesignNotInstalled(cx)
	}
	shellControls := core.Dynamic(func(cx *core.Scope) core.Node {
		controls := []core.Node{button("design-shell-install", locales.DesignInstallOrChange(cx), installShell)}
		if v.designState.Get().status.Installed {
			controls = append(controls, button("design-shell-remove", locales.DesignRemove(cx), uninstallShell))
		}
		return ui.HStack{Gap: 8, Children: controls}
	})
	gsState := func() string {
		if v.designState.Get().status.Ghostscript != "" {
			return locales.DesignGSInstalled(cx)
		}
		return locales.DesignGSNotInstalled(cx)
	}
	refresh := ui.Button{TestID: "design-shell-refresh", Text: locales.DesignRefresh(cx), Variant: ui.ButtonGhost, TextStyle: core.Style{FontSize: textBody}, Style: buttonStyle(),
		Disabled: v.designBusy.Get, OnPress: v.refreshShellState}
	// In-app previews, the separately managed Explorer component, the
	// per-format icons and its effective providers are separate decisions.
	return []ui.SettingsGroup{
		{ID: "design", Title: locales.DesignComponents(cx), Items: []ui.SettingsItem{
			{ID: "design-previews", Title: locales.DesignEnable(cx),
				Control: withTip(locales.DesignEnableHint(cx), toggle(func(c settings.Config) bool { return c.DesignPreviews }, func(c *settings.Config, on bool) { c.DesignPreviews = on }, v, "design-previews"))},
			{ID: "design-gs", Title: "Ghostscript", Control: withValue(locales.DesignGSHint(cx), gsState, button("design-gs-install", locales.DesignGSInstall(cx), installGhostscript))},
		}},
		{ID: "explorer", Title: locales.DesignExplorer(cx), Items: []ui.SettingsItem{
			p.conversionItem(cx),
			p.compressionItem(cx),
			{ID: "design-shell", Title: locales.DesignShell(cx), Control: withValue(locales.DesignShellHint(cx), shellState, shellControls)},
		}},
		{ID: "overlays", Title: locales.DesignOverlays(cx), Actions: []core.Node{headingTip{infoTip(cx, "tip-design-overlays", locales.DesignOverlaysHint(cx))}}, Items: []ui.SettingsItem{
			{ID: "design-overlays", Title: locales.DesignOverlays(cx), Keywords: []string{locales.DesignOverlaysHint(cx), "PSD", "PSB", "SVG"}, Content: p.shellOverlays(cx)},
		}},
		{ID: "providers", Title: locales.DesignProviders(cx), Actions: []core.Node{headingTip{infoTip(cx, "tip-design-providers", locales.DesignProvidersHint(cx))}, refresh}, Items: []ui.SettingsItem{
			{ID: "design-providers", Title: locales.DesignProviders(cx), Keywords: []string{locales.DesignProvidersHint(cx)}, Content: p.shellProviders(cx)},
		}},
	}
}
