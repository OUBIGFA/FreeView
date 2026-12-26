package main

import (
	"fmt"
	"image"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
)

type printRequest struct {
	Sources     []workSource
	Paper       string
	MarginMM    float64
	Orientation string
	Fill        bool
	Owner       uintptr
}

var runSystemPrint = printToWindows

type printModel struct {
	cx           *core.Scope
	v            *viewer
	sources      []workSource
	current      int
	selected     *core.Signal[itemSelection]
	previewIndex *core.Signal[int]
	preview      *core.Signal[*image.RGBA]
	previewSize  *core.Signal[core.Size]
	loading      *core.Signal[bool]
	previewErr   *core.Signal[string]
	previewSeq   uint64
	paper        *core.Signal[string]
	margin       *core.Signal[int]
	orientation  *core.Signal[string]
	fill         *core.Signal[bool]
	busy         *core.Signal[bool]
	status       *core.Signal[dialogStatus]
	progress     *core.Signal[exportProgress]
}

func (v *viewer) openPrint() {
	sources, current := v.catalogWorkSources()
	if current < 0 {
		return
	}
	v.openWorkWindow("print", locales.PrintTitle(v.cx), 1080, 720, 900, 600, func(cx *core.Scope) core.Node {
		model := newPrintModel(cx, v, sources, current)
		model.loadPreview()
		return model.render(cx)
	})
}

func newPrintModel(cx *core.Scope, v *viewer, sources []workSource, current int) *printModel {
	model := &printModel{cx: cx, v: v, sources: sources, current: current}
	model.selected = core.NewSignal(cx, singleSelection(current))
	model.previewIndex = core.NewSignal(cx, current)
	model.preview = core.NewSignal(cx, (*image.RGBA)(nil))
	model.previewSize = core.NewSignal(cx, core.Size{})
	model.loading = core.NewSignal(cx, true)
	model.previewErr = core.NewSignal(cx, "")
	model.paper = core.NewSignal(cx, "a4")
	model.margin = core.NewSignal(cx, 18)
	model.fill = core.NewSignal(cx, false)
	model.orientation = core.NewSignal(cx, "auto")
	model.busy = core.NewSignal(cx, false)
	model.status = core.NewSignal(cx, dialogStatus{})
	model.progress = core.NewSignal(cx, exportProgress{})
	cx.Effect(func() {
		model.paper.Get()
		model.margin.Get()
		model.orientation.Get()
		model.fill.Get()
		model.status.Set(dialogStatus{})
		model.progress.Set(exportProgress{})
	})
	cx.Cleanup(func() { model.previewSeq++ })
	return model
}

func (m *printModel) selectedCount() int { return m.selected.Get().count() }

func (m *printModel) movePage(delta int) {
	if m.busy.Get() || m.loading.Get() {
		return
	}
	selected := m.selected.Get()
	for i := m.previewIndex.Get() + delta; i >= 0 && i < len(selected); i += delta {
		if selected.contains(i) {
			m.previewIndex.Set(i)
			m.loadPreview()
			return
		}
	}
}

func (m *printModel) pageNumber() int {
	i := m.previewIndex.Get()
	if i < 0 {
		return 0
	}
	selected := m.selected.Get()
	return selected[:min(len(selected), i+1)].count()
}

func (m *printModel) syncPreview() {
	m.progress.Set(exportProgress{})
	index := -1
	selected := m.selected.Get()
	for i := range len(selected) {
		if selected.contains(i) {
			index = i
			break
		}
	}
	if index != m.previewIndex.Get() {
		m.previewIndex.Set(index)
		m.loadPreview()
	}
}

func (m *printModel) setSelected(index int, on bool) {
	if m.busy.Get() {
		return
	}
	m.selected.Set(m.selected.Get().with(index, on))
	m.status.Set(dialogStatus{})
	m.syncPreview()
}

func (m *printModel) selectCurrent() {
	if m.busy.Get() {
		return
	}
	m.selected.Set(singleSelection(m.current))
	m.status.Set(dialogStatus{})
	m.syncPreview()
}

func (m *printModel) selectAll() {
	if m.busy.Get() {
		return
	}
	m.selected.Set(allSelection(len(m.sources)))
	m.status.Set(dialogStatus{})
	m.syncPreview()
}

func (m *printModel) loadPreview() {
	m.previewSeq++
	seq := m.previewSeq
	index := m.previewIndex.Get()
	m.preview.Set(nil)
	if index < 0 {
		m.loading.Set(false)
		m.previewErr.Set("")
		return
	}
	source := m.sources[index]
	m.loading.Set(true)
	m.previewErr.Set("")
	go func() {
		data, err := source.read()
		var pixels *image.RGBA
		if err == nil {
			pixels, err = decodeWorkPreview(data, source.item.Name, 1400)
		}
		m.cx.Post(func() {
			if seq != m.previewSeq {
				return
			}
			m.loading.Set(false)
			if err != nil {
				m.preview.Set(nil)
				m.previewErr.Set(locales.PrintPreviewFailed(m.cx, err.Error()))
				return
			}
			m.preview.Set(pixels)
		})
	}()
}

type paperSize struct {
	Width, Height float64 // millimetres, portrait
}

func paperSizeFor(id string) paperSize {
	switch id {
	case "a3":
		return paperSize{297, 420}
	case "letter":
		return paperSize{215.9, 279.4}
	default:
		return paperSize{210, 297}
	}
}

func landscapeFor(orientation string, pixels *image.RGBA) bool {
	return orientation == "landscape" || (orientation == "auto" && pixels != nil && pixels.Rect.Dx() > pixels.Rect.Dy())
}

func (m *printModel) landscape() bool {
	return landscapeFor(m.orientation.Get(), m.preview.Get())
}

func (m *printModel) cannotPrint() bool {
	return m.busy.Get() || m.loading.Get() || m.preview.Get() == nil || m.selectedCount() == 0
}

func (m *printModel) start() {
	if m.cannotPrint() {
		return
	}
	indices := m.selected.Get().indices()
	sources := make([]workSource, len(indices))
	for i, index := range indices {
		sources[i] = m.sources[index]
	}
	request := printRequest{Sources: sources, Paper: m.paper.Get(), MarginMM: float64(m.margin.Get()), Orientation: m.orientation.Get(), Fill: m.fill.Get()}
	if w := desktop.CurrentWindow(m.cx); w != nil {
		if h, ok := w.NativeHandle(); ok && h.Kind == core.NativeHandleWin32 {
			request.Owner = h.Handle
		}
	}
	m.busy.Set(true)
	m.status.Set(dialogStatus{})
	m.progress.Set(exportProgress{Total: len(sources)})
	go func() {
		printed, err := runSystemPrint(request, func(done, total int) {
			progress := exportProgress{Done: done, Total: total}
			m.cx.Post(func() { m.progress.Set(progress) })
		})
		m.cx.Post(func() {
			m.busy.Set(false)
			switch {
			case err != nil:
				m.progress.Set(exportProgress{})
				m.status.Set(dialogStatus{Text: locales.PrintFailed(m.cx, err.Error()), Err: true})
			case printed:
				m.status.Set(dialogStatus{Text: locales.PrintStarted(m.cx, fmt.Sprint(len(sources)))})
			default:
				m.progress.Set(exportProgress{})
			}
		})
	}()
}

func (m *printModel) pagePreview() (previewRect, previewRect) {
	area := m.previewSize.Get()
	paper := paperSizeFor(m.paper.Get())
	paperW, paperH := paper.Width, paper.Height
	if m.landscape() {
		paperW, paperH = paperH, paperW
	}
	page := fitRect(float32(area.Width), float32(area.Height), float32(paperW), float32(paperH), 32)
	unit := min(page.Width/float32(paperW), page.Height/float32(paperH))
	margin := float32(m.margin.Get()) * unit
	content := previewRect{X: margin, Y: margin, Width: max(float32(0), page.Width-2*margin), Height: max(float32(0), page.Height-2*margin)}
	return page, content
}

func (m *printModel) previewNode(cx *core.Scope) core.Node {
	page := core.View{TestID: "print-page", StyleFunc: func() core.Style {
		rect, _ := m.pagePreview()
		return core.Style{Position: core.Absolute, Left: core.Pt(core.Points(rect.X)), Top: core.Pt(core.Points(rect.Y)),
			Width: core.Pt(core.Points(rect.Width)), Height: core.Pt(core.Points(rect.Height)),
			Background: core.RGB(0xffffff)}
	}, Children: []core.Node{
		core.Dynamic(func(cx *core.Scope) core.Node {
			return core.Image{TestID: "print-image", ResizeMode: pick(m.fill.Get(), core.Cover, core.Contain), SourceFunc: func() core.ImageSource {
				return core.ImageSource{Pixels: m.preview.Get()}
			}, StyleFunc: func() core.Style {
				_, content := m.pagePreview()
				return core.Style{Position: core.Absolute, Left: core.Pt(core.Points(content.X)), Top: core.Pt(core.Points(content.Y)),
					Width: core.Pt(core.Points(content.Width)), Height: core.Pt(core.Points(content.Height))}
			}}
		}),
	}}
	return core.View{TestID: "print-preview", Style: core.Style{Position: core.Relative, FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0),
		Background: core.RGB(viewportColor)}, OnLayout: func(b core.Bounds) {
		if m.previewSize.GetUntracked() != b.Size {
			m.previewSize.Set(b.Size)
		}
	}, Children: []core.Node{
		core.Show{When: func() bool { return m.preview.Get() != nil }, Then: func(*core.Scope) core.Node { return page }},
		core.Show{When: m.loading.Get, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0),
				AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{
				ui.Text(locales.PrintLoading(cx), textBody, ui.Regular, func() core.Color { return core.RGB(overlayTextColor) })}}
		}},
		core.Show{When: func() bool { return m.previewErr.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0),
				AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(32)}, Children: []core.Node{
				ui.Textf(func() string { return m.previewErr.Get() }, textBody, ui.Regular, func() core.Color { return core.RGB(overlayTextColor) })}}
		}},
	}}
}

func (m *printModel) render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	list := workList("print", m.sources, m.selected, m.busy.Get, m.setSelected)
	pageButton := func(id, text string, delta int) ui.Button {
		return ui.Button{TestID: id, Text: text, Variant: ui.ButtonGhost, Style: buttonStyle(), TextStyle: core.Style{FontSize: textSmall},
			Disabled: func() bool {
				n := m.pageNumber() + delta
				return m.loading.Get() || m.busy.Get() || n < 1 || n > m.selectedCount()
			},
			OnPress: func() { m.movePage(delta) }}
	}
	smallButton := func(id, text string, press func()) ui.Button {
		return ui.Button{TestID: id, Text: text, Variant: ui.ButtonGhost, Style: buttonStyle(),
			TextStyle: core.Style{FontSize: textSmall}, Disabled: m.busy.Get, OnPress: press}
	}
	paperSelect := ui.Select[string]{TestID: "print-paper", Value: m.paper.Get, OnChange: m.paper.Set,
		Options: []ui.Option[string]{{Value: "a4", Label: locales.PrintPaperA4(cx)}, {Value: "a3", Label: locales.PrintPaperA3(cx)}, {Value: "letter", Label: locales.PrintPaperLetter(cx)}},
		Style:   fieldStyle(96), Disabled: m.busy.Get, Label: locales.PrintPaper(cx)}
	marginSelect := ui.Select[int]{TestID: "print-margin", Value: m.margin.Get, OnChange: m.margin.Set,
		Options: []ui.Option[int]{{Value: 0, Label: locales.PrintMarginNone(cx)}, {Value: 10, Label: locales.PrintMarginNarrow(cx)}, {Value: 18, Label: locales.PrintMarginStandard(cx)}},
		Style:   fieldStyle(160), Disabled: m.busy.Get, Label: locales.PrintMargin(cx)}
	orientationSelect := ui.Select[string]{TestID: "print-orientation", Value: m.orientation.Get, OnChange: m.orientation.Set,
		Options: []ui.Option[string]{{Value: "auto", Label: locales.PrintAuto(cx)}, {Value: "portrait", Label: locales.PrintPortrait(cx)}, {Value: "landscape", Label: locales.PrintLandscape(cx)}},
		Style:   fieldStyle(124), Disabled: m.busy.Get, Label: locales.PrintOrientation(cx)}
	control := func(label string, selectNode core.Node) core.Node {
		return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{workLabel(cx, label), selectNode}}
	}
	progress := core.Show{When: func() bool { return m.progress.Get().Total > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Gap: 4, Width: core.Pt(120), FlexShrink: core.Shrink(1)}, Children: []core.Node{
			ui.Progress{TestID: "print-progress", Label: locales.PrintWorking(cx), Value: func() float32 {
				p := m.progress.Get()
				if p.Total == 0 {
					return 0
				}
				return float32(float64(p.Done) * 100 / float64(p.Total))
			}},
		}}
	}}
	root := workRootStyle(cx, m.v)
	return core.View{Style: root, Children: []core.Node{
		core.View{TestID: "print-sidebar", StyleFunc: func() core.Style {
			return core.Style{Width: core.Pt(300), FlexShrink: core.NoShrink, Background: cx.Palette().Surface, Padding: core.All(20), Gap: 12}
		}, Children: []core.Node{
			workHeading(cx, locales.PrintSelect(cx)),
			core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
				smallButton("print-current", locales.ExportCurrent(cx), m.selectCurrent),
				smallButton("print-all", locales.ExportAll(cx), m.selectAll),
			}},
			ui.Tabular(ui.Textf(func() string {
				return locales.PrintCount(cx, fmt.Sprint(m.selectedCount()))
			}, textSmall, ui.Regular, colors.Muted)),
			list,
		}},
		workVerticalLine(cx),
		core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
			core.View{Style: core.Style{Padding: core.Edges{Top: 20, Right: 24, Bottom: 16, Left: 24}, Gap: 16}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 16}, Children: []core.Node{
					workHeading(cx, locales.PrintPreview(cx)),
					progress,
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
						pageButton("print-previous", locales.PrintPrevious(cx), -1),
						ui.Tabular(ui.Textf(func() string { return fmt.Sprintf("%d / %d", m.pageNumber(), m.selectedCount()) }, textSmall, ui.Regular, colors.Text)),
						pageButton("print-next", locales.PrintNext(cx), 1),
					}},
				}},
				core.View{Style: core.Style{Direction: core.Row, Gap: 12, AlignItems: core.AlignEnd}, Children: []core.Node{
					control(locales.PrintPaper(cx), paperSelect),
					control(locales.PrintMargin(cx), marginSelect),
					control(locales.PrintOrientation(cx), orientationSelect),
					control(locales.PrintScale(cx), ui.Select[bool]{TestID: "print-scale", Value: m.fill.Get, OnChange: m.fill.Set,
						Options: []ui.Option[bool]{{Value: false, Label: locales.PrintFit(cx)}, {Value: true, Label: locales.PrintFill(cx)}},
						Style:   fieldStyle(124), Disabled: m.busy.Get, Label: locales.PrintScale(cx)}),
				}},
				core.View{Style: core.Style{Gap: 3}, Children: []core.Node{
					workLabel(cx, locales.PrintPreviewNote(cx)),
				}},
			}},
			m.previewNode(cx),
			core.View{Style: core.Style{Padding: core.Edges{Top: 14, Right: 24, Bottom: 16, Left: 24}, Gap: 10}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 16}, Children: []core.Node{
					core.Text{Content: locales.PrintPrinterHint(cx), Style: core.Style{FontSize: textSmall, LineHeight: 20, FlexShrink: core.Shrink(1)},
						StyleFunc: ui.Colored(colors.Muted)},
					ui.Button{TestID: "print-start", Text: locales.PrintAction(cx), Variant: ui.ButtonPrimary,
						Busy: m.busy.Get, BusyLabelFunc: func() string { return locales.PrintWorking(cx) },
						Disabled: m.cannotPrint,
						Style:    buttonStyle(), TextStyle: core.Style{FontSize: textBody}, OnPress: m.start},
				}},
				core.Show{When: func() bool { return m.status.Get().Text != "" }, Then: func(cx *core.Scope) core.Node {
					return core.Text{TestID: "print-status", ContentFunc: func() string { return m.status.Get().Text },
						Style: core.Style{FontSize: textSmall, LineHeight: 20}, StyleFunc: func() core.Style {
							if m.status.Get().Err {
								return core.Style{Color: colors.Danger()}
							}
							return core.Style{Color: colors.Muted()}
						}}
				}},
			}},
		}},
	}}
}
