package main

import (
	"strings"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/designpreview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// The UI never writes Windows settings while rendering or restoring application
// preferences. These explicit action boundaries also isolate component tests.
var shellStateQuery = designpreview.InspectShell
var setShellOverlay = designpreview.SetOverlay
var restoreShellOverlay = designpreview.RestoreOverlay

type shellSnapshot struct {
	state  designpreview.ShellState
	err    error
	loaded bool
}

func (v *viewer) refreshShellState() {
	v.shellSeq++
	seq, query := v.shellSeq, shellStateQuery
	go func() {
		state, err := query()
		v.cx.Post(func() {
			if seq == v.shellSeq {
				v.shellState.Set(shellSnapshot{state, err, true})
			}
		})
	}()
}

func providerLabel(cx *core.Scope, provider designpreview.ShellProvider) string {
	if provider.CLSID == "" {
		return locales.DesignProviderNone(cx)
	}
	if provider.Blocked {
		return locales.DesignProviderBlocked(cx, provider.Name)
	}
	if provider.Missing {
		return locales.DesignProviderMissing(cx, provider.Name)
	}
	return provider.Name
}

func (p preferences) shellProviders(cx *core.Scope) core.Node {
	v := p.v
	return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
		core.Dynamic(func(cx *core.Scope) core.Node {
			state, colors := v.shellState.Get(), ui.ColorsOf(cx)
			if !state.loaded {
				return ui.Text(locales.DesignChecking(cx), textSmall, ui.Regular, colors.Muted)
			}
			if state.err != nil {
				return ui.Text(locales.DesignInstallFailed(cx, state.err.Error()), textSmall, ui.Regular, colors.Muted)
			}
			var rows []core.Node
			for _, format := range state.state.Formats {
				label := locales.DesignProviderRow(cx, strings.ToUpper(strings.TrimPrefix(format.Extension, ".")), providerLabel(cx, format.Thumbnail), providerLabel(cx, format.Preview))
				if format.Error != "" {
					label += "\n" + locales.DesignInstallFailed(cx, format.Error)
				}
				rows = append(rows, core.Text{TestID: "design-provider-" + strings.TrimPrefix(format.Extension, "."), Content: label,
					Style: core.Style{FontSize: textSmall, LineHeight: 20}, StyleFunc: ui.Colored(colors.Muted)})
			}
			return core.View{Style: core.Style{Gap: 8}, Children: rows}
		}),
		core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{
			ui.Button{TestID: "design-shell-refresh", Text: locales.DesignRefresh(cx), Variant: ui.ButtonOutline, TextStyle: core.Style{FontSize: textBody}, Style: buttonStyle(),
				Disabled: v.designBusy.Get, OnPress: v.refreshShellState},
		}},
	}}
}

func (p preferences) shellOverlays(cx *core.Scope) core.Node {
	v := p.v
	return core.Dynamic(func(cx *core.Scope) core.Node {
		snapshot, colors := v.shellState.Get(), ui.ColorsOf(cx)
		var rows []core.Node
		if snapshot.loaded && !snapshot.state.ShowIcons {
			rows = append(rows, ui.Text(locales.DesignOverlaysDisabled(cx), textSmall, ui.Regular, colors.Muted))
		}
		for _, ext := range []string{".psd", ".psb", ".svg"} {
			var state designpreview.ShellFormat
			for _, format := range snapshot.state.Formats {
				if format.Extension == ext {
					state = format
					break
				}
			}
			id := strings.TrimPrefix(ext, ".")
			rows = append(rows, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(36)}, Children: []core.Node{
				core.Text{Content: strings.ToUpper(id), Style: core.Style{FontSize: textBody, FlexGrow: 1}},
				ui.Switch{TestID: "design-overlay-" + id, Label: locales.DesignOverlayLabel(cx, strings.ToUpper(id)), Checked: func() bool { return state.OverlayVisible },
					Disabled: func() bool {
						return v.designBusy.Get() || !snapshot.loaded || snapshot.err != nil || state.Error != "" || !snapshot.state.ShowIcons
					},
					OnChange: func(on bool) { action := setShellOverlay; v.componentAction(func() error { return action(ext, on) }) }},
				ui.Button{TestID: "design-overlay-restore-" + id, Text: locales.DesignOverlayRestore(cx), Variant: ui.ButtonGhost, Style: buttonStyle(), TextStyle: core.Style{FontSize: textBody},
					Disabled: func() bool { return v.designBusy.Get() || !state.OverlayManaged },
					OnPress:  func() { action := restoreShellOverlay; v.componentAction(func() error { return action(ext) }) }},
			}})
		}
		return core.View{Style: core.Style{Gap: 8}, Children: rows}
	})
}
