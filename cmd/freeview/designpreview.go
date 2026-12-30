package main

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"slices"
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
var setDesignShell = designpreview.SetShell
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
var componentWorking atomic.Bool // Shared system settings across FreeView windows

type designComponents struct {
	status designpreview.Status
	err    error
	loaded bool
}

func (v *viewer) refreshDesignComponents() {
	v.designSeq++
	seq, query := v.designSeq, componentState
	go func() {
		state, err := query()
		v.cx.Post(func() {
			if seq == v.designSeq {
				v.designState.Set(designComponents{state, err, true})
			}
		})
	}()
}

// Preference changes cancel both picture reads and directory thumbnails. An
// already-running child cannot reinsert a preview after the option is disabled.
func (v *viewer) reloadDesignCatalog() {
	v.stopScan()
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
	v.designSeq++
	query, queryShell := componentState, shellStateQuery
	go func() {
		err := action()
		state, stateErr := query()
		shell, shellErr := queryShell()
		componentWorking.Store(false)
		v.cx.Post(func() {
			v.designSeq++
			v.shellSeq++
			v.designBusy.Set(false)
			v.designState.Set(designComponents{state, stateErr, true})
			v.shellState.Set(shellSnapshot{shell, shellErr, true})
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
	gsState := func() string {
		if v.designState.Get().status.Ghostscript != "" {
			return locales.DesignGSInstalled(cx)
		}
		return locales.DesignGSNotInstalled(cx)
	}
	refresh := prefsAction("design-shell-refresh", locales.DesignRefresh(cx), v.designBusy.Get, func() { v.refreshDesignComponents(); v.refreshShellState() })
	// In-app previews, the optional Explorer extension, the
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
			p.designShellItem(cx),
		}},
		{ID: "overlays", Title: locales.DesignOverlays(cx), Actions: []core.Node{headingTip{infoTip(cx, "tip-design-overlays", locales.DesignOverlaysHint(cx))}}, Items: []ui.SettingsItem{
			{ID: "design-overlays", Title: locales.DesignOverlays(cx), Keywords: []string{locales.DesignOverlaysHint(cx), "PSD", "PSB", "SVG"}, Content: p.shellOverlays(cx)},
		}},
		{ID: "providers", Title: locales.DesignProviders(cx), Actions: []core.Node{headingTip{infoTip(cx, "tip-design-providers", locales.DesignProvidersHint(cx))}, refresh}, Items: []ui.SettingsItem{
			{ID: "design-providers", Title: locales.DesignProviders(cx), Keywords: []string{locales.DesignProvidersHint(cx)}, Content: p.shellProviders(cx)},
		}},
	}
}

// Formats can be chosen before enabling so an existing provider need never
// be displaced. The last unchecked format also turns the extension off.
func (p preferences) designShellItem(cx *core.Scope) ui.SettingsItem {
	v := p.v
	stateText := func() string {
		s := v.designState.Get()
		switch {
		case v.designBusy.Get():
			return locales.DesignWorking(cx)
		case s.err != nil:
			return locales.DesignInstallFailed(cx, s.err.Error())
		case !s.loaded:
			return locales.DesignChecking(cx)
		case s.status.Changed:
			return locales.DesignShellChanged(cx)
		case s.status.Enabled:
			return locales.DesignShellOn(cx)
		default:
			return locales.DesignShellOff(cx)
		}
	}
	locked := func() bool {
		s := v.designState.Get()
		return v.designBusy.Get() || !s.loaded || s.err != nil
	}
	apply := func(on bool, formats []string) {
		action := setDesignShell
		v.componentAction(func() error { return action(on, formats) })
	}
	toggle := ui.Switch{TestID: "design-shell",
		Checked:  func() bool { return v.designState.Get().status.Enabled },
		Disabled: func() bool { return locked() || len(v.designState.Get().status.Formats) == 0 },
		OnChange: func(on bool) { apply(on, v.designState.Get().status.Formats) }}
	var boxes []core.Node
	for _, format := range designpreview.Formats {
		boxes = append(boxes, ui.Checkbox{
			TestID: "design-format-" + strings.ToLower(format), Text: format, Disabled: locked,
			Style:   core.Style{MinWidth: core.Pt(72), MinHeight: core.Pt(32), JustifyContent: core.JustifyStart, FlexShrink: core.NoShrink},
			Checked: func() bool { return slices.Contains(v.designState.Get().status.Formats, format) },
			OnChange: func(on bool) {
				s := v.designState.Get().status
				var formats []string
				for _, f := range designpreview.Formats {
					if (f == format && on) || (f != format && slices.Contains(s.Formats, f)) {
						formats = append(formats, f)
					}
				}
				apply(s.Enabled && len(formats) > 0, formats)
			},
		})
	}
	item := ui.SettingsItem{ID: "design-shell", Title: locales.DesignShell(cx), Control: withValue(locales.DesignShellHint(cx), stateText, toggle)}
	return ui.SettingsItem{ID: item.ID, Title: item.Title, Keywords: append([]string{locales.DesignShellHint(cx), "ai-psd-thumbnails"}, designpreview.Formats...),
		Content: core.View{Style: core.Style{Padding: core.Edges{Bottom: 12}}, Children: []core.Node{
			settingRow(cx, "design-shell-row", item),
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, ColumnGap: 8, RowGap: 4}, Children: boxes},
		}}}
}
