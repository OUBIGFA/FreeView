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

// shellProviders is a three-column table inside its panel: it reads faster
// than one sentence per format, and provider names wrap in their column.
func (p preferences) shellProviders(cx *core.Scope) core.Node {
	v := p.v
	return core.Dynamic(func(cx *core.Scope) core.Node {
		state, colors := v.shellState.Get(), ui.ColorsOf(cx)
		note := func(text string) core.Node {
			return core.View{Style: core.Style{Padding: core.Symmetric(20, 0)}, Children: []core.Node{ui.Text(text, textBody, ui.Regular, colors.Muted)}}
		}
		if !state.loaded {
			return note(locales.DesignChecking(cx))
		}
		if state.err != nil {
			return note(locales.DesignInstallFailed(cx, state.err.Error()))
		}
		cell := func(text string, header bool, grow float32) core.Node {
			size, color := textBody, colors.Text
			if header {
				size, color = textSmall, colors.Muted
			}
			style := core.Style{FontSize: size, LineHeight: 20, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}
			if grow > 0 {
				style.FlexGrow, style.FlexBasis = grow, core.Pt(0)
			} else {
				style.Width = core.Pt(56)
			}
			return core.Text{Content: text, Style: style, StyleFunc: ui.Colored(color)}
		}
		line := func(format, thumbnail, preview string, header bool) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, Gap: 16}, Children: []core.Node{
				cell(format, header, 0), cell(thumbnail, header, 1), cell(preview, header, 1)}}
		}
		rows := []core.Node{core.View{Style: core.Style{Padding: core.Edges{Top: 16, Bottom: 8}}, Children: []core.Node{
			line(locales.DesignFormat(cx), locales.DesignThumbnail(cx), locales.DesignPreviewPane(cx), true)}}}
		for _, format := range state.state.Formats {
			ext := strings.TrimPrefix(format.Extension, ".")
			row := core.View{TestID: "design-provider-" + ext, Style: core.Style{Gap: 4, Padding: core.Symmetric(10, 0)}, Children: []core.Node{
				line(strings.ToUpper(ext), providerLabel(cx, format.Thumbnail), providerLabel(cx, format.Preview), false)}}
			if format.Error != "" {
				// Indent past the format column so the error reads as part of its row.
				row.Children = append(row.Children, core.Text{Content: locales.DesignInstallFailed(cx, format.Error),
					Style: core.Style{FontSize: textSmall, LineHeight: 20, Margin: core.Edges{Left: 72}}, StyleFunc: ui.Colored(colors.Muted)})
			}
			rows = append(rows, hairline(cx), row)
		}
		return core.View{Style: core.Style{Padding: core.Edges{Bottom: 6}}, Children: rows}
	})
}

// shellOverlays lists one panel row per format. Restore shows only after
// FreeView changed that format, and sits before the switch so every switch
// on the page shares the panel's right edge.
func (p preferences) shellOverlays(cx *core.Scope) core.Node {
	v := p.v
	return core.Dynamic(func(cx *core.Scope) core.Node {
		snapshot := v.shellState.Get()
		var rows []core.Node
		if snapshot.loaded && !snapshot.state.ShowIcons {
			rows = append(rows, core.View{Style: core.Style{Padding: core.Symmetric(16, 0)}, Children: []core.Node{
				ui.Text(locales.DesignOverlaysDisabled(cx), textBody, ui.Regular, ui.ColorsOf(cx).Muted)}})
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
			controls := []core.Node{}
			if state.OverlayManaged {
				controls = append(controls, ui.Button{TestID: "design-overlay-restore-" + id, Text: locales.DesignOverlayRestore(cx), Variant: ui.ButtonGhost, Style: buttonStyle(), TextStyle: core.Style{FontSize: textBody},
					Disabled: v.designBusy.Get,
					OnPress:  func() { action := restoreShellOverlay; v.componentAction(func() error { return action(ext) }) }})
			}
			controls = append(controls, ui.Switch{TestID: "design-overlay-" + id, Label: locales.DesignOverlayLabel(cx, strings.ToUpper(id)), Checked: func() bool { return state.OverlayVisible },
				Disabled: func() bool {
					return v.designBusy.Get() || !snapshot.loaded || snapshot.err != nil || state.Error != "" || !snapshot.state.ShowIcons
				},
				OnChange: func(on bool) { action := setShellOverlay; v.componentAction(func() error { return action(ext, on) }) }})
			if len(rows) > 0 {
				rows = append(rows, hairline(cx))
			}
			rows = append(rows, settingRow(cx, "design-overlay-row-"+id, ui.SettingsItem{ID: id, Title: strings.ToUpper(id),
				Control: ui.HStack{Gap: 12, Children: controls}}))
		}
		return core.View{Children: rows}
	})
}
