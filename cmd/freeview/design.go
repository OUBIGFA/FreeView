package main

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// Shared values implement docs/ui-design.md. Keep app-owned surfaces here;
// nsgo still owns input, selection, focus and platform window behavior.
const (
	textBody          core.Points = 14
	textSmall         core.Points = 13
	textTitle         core.Points = 16
	textHeading       core.Points = 28
	controlHeight     core.Points = 36
	radiusControl     core.Points = 8
	radiusPanel       core.Points = 12
	viewportColor                 = 0x181818
	overlayColor                  = 0x242424
	overlayBorder                 = 0x626262
	accentFill                    = 0x383838
	darkFocus                     = 0xd0d0d0
	dockHeight        core.Points = 48
	dockMargin        core.Points = 12
	overlayTextColor              = 0xf0f0f0
	overlayMutedColor             = 0xb0b0b0
)

func lightboxTheme() *core.Theme {
	t := core.DefaultTheme().Clone()
	set := func(p *core.Palette, page, surface, text, muted, border, focus uint32) {
		p.Background, p.Surface = core.RGB(page), core.RGB(surface)
		p.Text, p.TextMuted, p.Border = core.RGB(text), core.RGB(muted), core.RGB(border)
		p.Accent, p.AccentText = core.RGB(accentFill), core.RGB(0xffffff)
		p.AccentHover, p.AccentPressed = ui.Mix(p.Accent, p.Text, 0.16), ui.Mix(p.Accent, p.Text, 0.3)
		p.SurfaceHover, p.SurfacePressed = core.RGBA(text, 0.08), core.RGBA(text, 0.14)
		p.Selection, p.Focus, p.Scrollbar = core.RGBA(text, 0.2), core.RGB(focus), core.RGBA(text, 0.4)
		p.Danger, p.Warning, p.Success = p.Text, p.Text, p.Text
		for name, inherited := range p.Colors {
			red, green, blue, alpha := inherited.Components()
			if red != green || green != blue {
				p.SetColor(name, core.RGBA(muted, float32(alpha)))
			}
		}
		for name, value := range map[string]core.Color{
			"sidebar": core.RGB(surface), "inset": core.RGB(surface), "raised": core.RGB(page),
			"field": core.RGB(page), "fieldBorder": core.RGB(border), "line": core.RGBA(text, 0.16),
			"faint": p.TextMuted, "accentFill": p.Accent, "light": p.Accent, "info": p.Focus,
			"onLight": p.AccentText, "track": p.Border, "knob": p.AccentText,
		} {
			p.SetColor(name, value)
		}
	}
	set(&t.Light, 0xfafafa, 0xf0f0f0, 0x181818, 0x626262, 0xaeaeae, 0x505050)
	set(&t.Dark, 0x202020, 0x292929, overlayTextColor, overlayMutedColor, overlayBorder, darkFocus)
	return t
}

func fieldStyle(width core.Points) core.Style {
	return core.Style{Width: core.Pt(width), Height: core.Pt(controlHeight), FontSize: textBody, LineHeight: 20, CornerRadius: radiusControl}
}

func buttonStyle() core.Style {
	return core.Style{Height: core.Pt(controlHeight), CornerRadius: radiusControl}
}

func darkPrimaryStyle() core.Style {
	return buttonStyle().Merge(core.Style{BorderWidth: 1, BorderColor: core.RGB(0x868686)})
}

// Floating content stays legible over both bright and dark photographs.
func overlayStyle() core.Style {
	return core.Style{Color: core.RGB(overlayTextColor), Background: core.RGBA(overlayColor, 0.96),
		Padding: core.Symmetric(12, 16), CornerRadius: radiusPanel, FontSize: textBody, LineHeight: 20}
}

func panelStyle() core.Style {
	return overlayStyle().Merge(core.Style{BorderWidth: 1, BorderColor: core.RGB(overlayBorder), BorderCurve: core.BorderCurveContinuous})
}

func (v *viewer) stripInset() core.Points {
	if v.dockVisible() {
		return dockMargin + dockHeight + 8
	}
	return dockMargin
}

func (v *viewer) compactPanels() bool { return v.viewport.Get().Height < 360 }

func (v *viewer) stripVisible() bool {
	return v.cfg.Get().Filmstrip && v.extras.stripOn.Get() && v.cat != nil && (!v.extras.renaming.Get() || !v.compactPanels())
}

func (v *viewer) stripMetrics() (height core.Points, cell int) {
	if v.compactPanels() {
		return 52, 48
	}
	return stripHeight, stripCell
}

// bottomOverlayInset keeps transient panels and the navigator above the
// thumbnail strip, rather than covering its interactive thumbnails.
func (v *viewer) bottomOverlayInset() core.Points {
	if v.stripVisible() {
		height, _ := v.stripMetrics()
		return v.stripInset() + height + 8
	}
	if v.dockVisible() {
		return v.stripInset()
	}
	return 16
}
