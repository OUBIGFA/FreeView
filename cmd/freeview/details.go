package main

// Metadata is read only while the information overlay is open.
import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/livephoto"
	"github.com/OUBIGFA/FreeView/internal/meta"
)

// wantDetails reads the shown image's details once the information
// overlay shows it.
func (v *viewer) wantDetails() {
	e := &v.extras
	if !v.info.Get() || v.img.Get().src.Empty() || e.metaSeq == e.seq {
		return
	}
	e.metaSeq = e.seq
	seq, s := e.seq, v.img.Get()
	cat := s.cat
	v.background(func() {
		data := s.pic.Data
		if data == nil || s.pic.Format == "svg" {
			var err error
			if data, err = cat.Read(s.item); err != nil {
				return
			}
		}
		d := details{info: meta.Read(data), seq: seq}
		if livephoto.IsLIVP(s.item.Name) {
			d.live = true
		} else {
			_, d.live = livephoto.FindVideo(data)
		}
		v.cx.Post(func() {
			if seq == e.seq {
				e.meta.Set(d)
			}
		})
	})
}

func (v *viewer) infoPanel(cx *core.Scope) core.Node {
	cx.SetSubtreeAppearance(core.AppearanceDark)
	colors := ui.ColorsOf(cx)
	heading := func(id, title string) core.Text {
		label := ui.Text(title, textTitle, ui.Semibold, colors.Text)
		label.TestID, label.Role, label.Style.LineHeight = id, core.RoleHeader, 24
		return label
	}
	filename := heading("info-filename", "")
	filename.ContentFunc = func() string { return v.img.Get().item.Name }
	facts := ui.Textf(func() string {
		pic := v.img.Get().pic
		return v.positionText() + "   " + strconv.Itoa(pic.Width) + " × " + strconv.Itoa(pic.Height) + "   " + v.zoomText()
	}, textBody, ui.Regular, colors.Text)
	format := ui.Textf(func() string {
		shown := v.img.Get()
		label := strings.ToUpper(shown.pic.Format) + "  ·  " + formatBytes(shown.item.Size)
		if shown.pic.Preview {
			label += "  ·  " + locales.DesignPreviewLabel(cx)
		}
		return label
	}, textSmall, ui.Regular, colors.Muted)
	diagnostics := ui.Textf(func() string {
		v.img.Get()
		stats := v.stats
		return locales.InfoCache(cx, strconv.Itoa(stats.hits), strconv.Itoa(stats.reads), strconv.Itoa(stats.evictions))
	}, textSmall, ui.Regular, colors.Muted)
	diagnostics.TestID = "info-diagnostics"
	return core.Scroll{TestID: "info-panel", StyleFunc: func() core.Style {
		size := v.viewport.Get()
		top := pick[core.Points](v.compactPanels(), 36, 48)
		return core.Style{Position: core.Absolute, Right: core.Pt(16), Top: core.Pt(top), Width: core.Pt(min(344, max(0, size.Width-32))),
			MaxHeight: core.Pt(max(0, min(size.Height*0.68, size.Height-top-v.bottomOverlayInset()-8))), CornerRadius: radiusPanel}
	}, Children: []core.Node{core.View{TestID: "info", StyleFunc: func() core.Style {
		space := pick[core.Points](v.compactPanels(), 8, 16)
		return panelStyle().Merge(core.Style{Padding: core.All(space), Gap: space})
	}, Children: []core.Node{
		core.View{Style: core.Style{Gap: 4}, Children: []core.Node{filename, facts, format}},
		core.Dynamic(func(cx *core.Scope) core.Node {
			v.img.Get()
			detail := v.extras.meta.Get()
			if detail.seq != v.extras.seq {
				return core.Group{}
			}
			var sections core.Group
			if len(detail.info.Fields) > 0 || detail.live {
				rows := []core.Node{heading("info-capture", locales.InfoCapture(cx))}
				for _, field := range detail.info.Fields {
					rows = append(rows, ui.Text(detailLabel(cx, field.Key)+"  "+field.Value, textBody, ui.Regular, colors.Text))
				}
				if detail.live {
					rows = append(rows, ui.Text(locales.InfoLive(cx), textBody, ui.Regular, colors.Text))
				}
				sections = append(sections, core.View{Style: core.Style{Gap: 4}, Children: rows})
			}
			if prompt := detail.info.Prompt; prompt != "" {
				if runes := []rune(prompt); len(runes) > promptShown {
					prompt = string(runes[:promptShown]) + "…"
				}
				sections = append(sections, core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
					heading("info-prompt", locales.InfoPrompt(cx)),
					ui.Button{TestID: "copy-prompt", Text: locales.CopyPrompt(cx), Variant: ui.ButtonGhost, Style: buttonStyle(),
						OnPress: func() { cx.SetClipboard(detail.info.Prompt); v.flash(locales.PromptCopied(cx)) }},
					ui.Text(prompt, textBody, ui.Regular, colors.Text)}})
			}
			return sections
		}), diagnostics,
	}}}}
}

func detailLabel(cx *core.Scope, key string) string {
	switch key {
	case meta.Camera:
		return locales.InfoCamera(cx)
	case meta.Lens:
		return locales.InfoLens(cx)
	case meta.Exposure:
		return locales.InfoExposure(cx)
	case meta.Taken:
		return locales.InfoTaken(cx)
	case meta.GPS:
		return locales.InfoGPS(cx)
	case meta.Software:
		return locales.InfoSoftware(cx)
	case meta.Comment:
		return locales.InfoComment(cx)
	}
	return key
}
