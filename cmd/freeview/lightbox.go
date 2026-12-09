package main

import (
	"math"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/OUBIGFA/FreeView/assets/icons/solar"
	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

func (v *viewer) hasDock() bool {
	return v.cfg.Get().BottomToolbar && !v.img.Get().src.Empty() && !v.extras.renaming.Get() && !v.menuOpen.Get()
}

func (v *viewer) dockVisible() bool {
	return v.hasDock() && (v.dockHover.Get() || v.dockFocus.Get())
}

func (v *viewer) hoverBottom(point core.Point) {
	// A narrow entrance expresses intent, its height set in the
	// preferences; once open, the complete controls and the gap between
	// them remain a safe pointer corridor. The open zone never shrinks
	// below the entrance, or a tall entrance would close what it opened.
	zone := core.Points(v.cfg.Get().BottomTrigger)
	if v.dockHover.GetUntracked() || v.extras.stripOn.GetUntracked() || v.dockReveal.GetUntracked() > 0 || v.stripReveal.GetUntracked() > 0 {
		corridor := dockMargin
		if v.hasDock() {
			corridor += dockHeight + 8
		}
		if v.cfg.Get().Filmstrip && v.count.Get() > 1 {
			height, _ := v.stripMetrics()
			corridor += height + 8
		}
		zone = max(zone, corridor)
	}
	viewport := v.viewport.Get()
	on := point.X >= 0 && point.X < viewport.Width && point.Y >= viewport.Height-zone && point.Y < viewport.Height
	v.scheduleBottom(on)
}

func (v *viewer) scheduleBottom(on bool) {
	if v.bottomTimer != nil && v.bottomWanted == on {
		return // Moving inside the same zone must not restart the dwell.
	}
	if v.bottomTimer != nil {
		v.bottomTimer()
		v.bottomTimer = nil
	}
	v.bottomWanted = on
	apply := func() {
		v.dockHover.Set(on && v.cfg.Get().BottomToolbar)
		v.extras.stripOn.Set(on && v.cfg.Get().Filmstrip && v.count.Get() > 1)
	}
	if on && (v.dockReveal.GetUntracked() > 0 || v.stripReveal.GetUntracked() > 0) {
		apply() // Reverse an interrupted exit from its current appearance.
		return
	}
	if !on && !v.dockHover.GetUntracked() && !v.extras.stripOn.GetUntracked() {
		return
	}
	delay := 120 * time.Millisecond
	if !on {
		delay = 240 * time.Millisecond
	}
	v.bottomTimer = v.cx.AfterFunc(delay, func() { v.bottomTimer = nil; apply() })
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
	if v.bottomTimer != nil {
		v.bottomTimer()
		v.bottomTimer = nil
	}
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
	position.Style = position.Style.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), TextAlign: core.TextAlignCenter})
	cx.Cleanup(func() { v.dockRefs = nil; v.dockFocus.Set(false) })
	return core.View{TestID: "lightbox-dock", Role: core.RoleToolbar, Label: locales.ViewTools(cx),
		OnFocusIn: func() { v.dockFocus.Set(true) }, OnFocusOut: func() { v.dockFocus.Set(false) },
		StyleFunc: func() core.Style {
			viewWidth := v.viewport.Get().Width
			width := min(core.Points(296), max(0, viewWidth-2*dockMargin))
			style := panelStyle().Merge(core.Style{Position: core.Absolute, Left: core.Pt((viewWidth - width) / 2), Bottom: core.Pt(dockMargin),
				Width: core.Pt(width), Height: core.Pt(dockHeight), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(4, 8)})
			return style.Merge(overlayMotionStyle(v.dockReveal.Get(), v.dockVisible()))
		}, Children: []core.Node{button("previous", settings.Previous, "", solar.AltArrowLeft), position,
			button("next", settings.Next, "", solar.AltArrowRight), button("out", settings.ZoomOut, "−", nil), fit, button("in", settings.ZoomIn, "+", nil)}}
}
