package main

import (
	"math"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/OUBIGFA/FreeView/assets/icons/solar"
	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

func (v *viewer) hasDock() bool {
	return !v.img.Get().src.Empty() && !v.extras.renaming.Get() && !v.menuOpen.Get()
}

func (v *viewer) dockVisible() bool {
	return v.hasDock() && (v.dockHover.Get() || v.dockFocus.Get())
}

func (v *viewer) hoverBottom(point core.Point) {
	zone := dockMargin + dockHeight + 8
	if v.extras.stripOn.GetUntracked() && v.dockHover.GetUntracked() {
		height, _ := v.stripMetrics()
		zone += height + 8
	}
	v.dockHover.Set(point.Y >= v.viewport.Get().Height-zone)
	v.hoverStrip(point)
}

func (v *viewer) zoomText() string {
	return locales.InfoZoom(v.cx, strconv.Itoa(int(math.Round(v.currentScale()*100))))
}

func (v *viewer) enterDock() {
	first := settings.Previous
	if v.actionDisabled(first) {
		first = settings.ZoomFit
	}
	if ref := v.dockRefs[first]; ref != nil {
		ref.Focus()
	}
}

func (v *viewer) leaveDock() {
	for _, ref := range v.dockRefs {
		ref.Blur()
	}
	v.dockHover.Set(false)
}

func (v *viewer) lightboxDock(cx *core.Scope) core.Node {
	cx.SetSubtreeAppearance(core.AppearanceDark)
	colors := ui.ColorsOf(cx)
	v.dockRefs = make(map[settings.Action]*core.Ref, 5)
	button := func(id string, action settings.Action, face string, icon func() *core.SVG) ui.Button {
		ref := &core.Ref{}
		v.dockRefs[action] = ref
		return ui.Button{Ref: ref, TestID: "dock-" + id, Label: actionLabel(cx, action), Variant: ui.ButtonGhost, Icon: icon, Text: face,
			Style: buttonStyle().Merge(core.Style{Width: core.Pt(36)}), IconSize: 20, TextStyle: core.Style{FontSize: textTitle},
			Disabled: func() bool { return v.actionDisabled(action) }, OnPress: func() { v.run(action, nil) }}
	}
	fit := button("fit", settings.ZoomFit, "", nil)
	fit.TextFunc, fit.Style.Width, fit.TextStyle.FontSize = v.zoomText, core.Pt(60), textBody
	position := ui.Textf(v.positionText, textSmall, ui.Regular, colors.Muted)
	position.MaxLines = 1
	position.Style = position.Style.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), TextAlign: core.TextAlignCenter})
	cx.Cleanup(func() { v.dockRefs = nil; v.dockFocus.Set(false) })
	return core.View{TestID: "lightbox-dock", Role: core.RoleToolbar, Label: locales.ViewTools(cx),
		OnFocusIn: func() { v.dockFocus.Set(true) }, OnFocusOut: func() { v.dockFocus.Set(false) },
		StyleFunc: func() core.Style {
			viewWidth := v.viewport.Get().Width
			width := min(core.Points(296), max(0, viewWidth-2*dockMargin))
			style := panelStyle().Merge(core.Style{Position: core.Absolute, Left: core.Pt((viewWidth - width) / 2), Bottom: core.Pt(dockMargin),
				Width: core.Pt(width), Height: core.Pt(dockHeight), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(4, 8)})
			if !v.dockVisible() {
				style.Opacity, style.PointerEvents = core.Alpha(0), core.PointerEventsNone
			}
			return style
		}, Children: []core.Node{button("previous", settings.Previous, "", solar.AltArrowLeft), position,
			button("next", settings.Next, "", solar.AltArrowRight), button("out", settings.ZoomOut, "−", nil), fit, button("in", settings.ZoomIn, "+", nil)}}
}
