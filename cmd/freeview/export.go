package main

import (
	"context"
	"fmt"
	"image"
	"math"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/fileops"
	"github.com/OUBIGFA/FreeView/internal/imageedit"
)

type exportProgress struct {
	Done, Total int
}

type exportModel struct {
	cx       *core.Scope
	v        *viewer
	sources  []workSource
	current  int
	selected *core.Signal[itemSelection]
	format   *core.Signal[string]
	maxSide  *core.Signal[int]
	quality  *core.Signal[int]
	folder   *core.Signal[string]
	busy     *core.Signal[bool]
	status   *core.Signal[dialogStatus]
	progress *core.Signal[exportProgress]
	cancel   context.CancelFunc
}

func (v *viewer) openExport() {
	sources, current := v.catalogWorkSources()
	if current < 0 {
		return
	}
	v.openWorkWindow("export", locales.ExportTitle(v.cx), 960, 680, 760, 520, func(cx *core.Scope) core.Node {
		return newExportModel(cx, v, sources, current).render(cx)
	})
}

func newExportModel(cx *core.Scope, v *viewer, sources []workSource, current int) *exportModel {
	model := &exportModel{cx: cx, v: v, sources: sources, current: current}
	model.selected = core.NewSignal(cx, singleSelection(current))
	model.format = core.NewSignal(cx, "png")
	model.maxSide = core.NewSignal(cx, 0)
	model.quality = core.NewSignal(cx, 90)
	model.folder = core.NewSignal(cx, "")
	model.busy = core.NewSignal(cx, false)
	model.status = core.NewSignal(cx, dialogStatus{})
	model.progress = core.NewSignal(cx, exportProgress{})
	cx.Effect(func() {
		model.format.Get()
		model.maxSide.Get()
		model.quality.Get()
		model.folder.Get()
		model.selected.Get()
		model.status.Set(dialogStatus{})
		model.progress.Set(exportProgress{})
	})
	cx.Cleanup(func() {
		if model.cancel != nil {
			model.cancel()
		}
	})
	return model
}

func (m *exportModel) selectedCount() int { return m.selected.Get().count() }

func (m *exportModel) setSelected(index int, on bool) {
	if m.busy.Get() {
		return
	}
	m.selected.Set(m.selected.Get().with(index, on))
}

func (m *exportModel) selectCurrent() {
	if m.busy.Get() {
		return
	}
	m.selected.Set(singleSelection(m.current))
}

func (m *exportModel) selectAll() {
	if m.busy.Get() {
		return
	}
	m.selected.Set(allSelection(len(m.sources)))
}

func (m *exportModel) chooseFolder() {
	m.cx.PickDirectories(core.PickDirectoriesOptions{Title: locales.ExportChooseFolder(m.cx), Start: m.sources[m.current].dir()},
		func(dirs []core.Directory, err error) {
			if err != nil {
				m.status.Set(dialogStatus{Text: locales.ExportFailed(m.cx, err.Error()), Err: true})
				return
			}
			if len(dirs) > 0 && dirs[0].Path != "" {
				if m.busy.Get() {
					return
				}
				m.folder.Set(dirs[0].Path)
			}
		})
}

func (m *exportModel) selectedIndices() []int {
	return m.selected.Get().indices()
}

func (m *exportModel) start() {
	if m.busy.Get() {
		return
	}
	indices := m.selectedIndices()
	if len(indices) == 0 {
		m.status.Set(dialogStatus{Text: locales.ExportNoSelection(m.cx), Err: true})
		return
	}
	folder := strings.TrimSpace(m.folder.Get())
	if folder == "" {
		m.status.Set(dialogStatus{Text: locales.ExportNoFolder(m.cx), Err: true})
		return
	}
	sources := make([]workSource, len(indices))
	for i, index := range indices {
		sources[i] = m.sources[index]
	}
	format, quality, maxSide := m.format.Get(), m.quality.Get(), m.maxSide.Get()
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.busy.Set(true)
	m.status.Set(dialogStatus{})
	m.progress.Set(exportProgress{Total: len(sources)})
	go func() {
		defer cancel()
		m.run(ctx, sources, folder, format, quality, maxSide)
	}()
}

func (m *exportModel) run(ctx context.Context, sources []workSource, folder, format string, quality, maxSide int) {
	done, failed := 0, 0
	var firstErr error
	canceled := false
	for i, source := range sources {
		if ctx.Err() != nil {
			canceled = true
			break
		}
		err := m.exportOne(source, folder, format, quality, maxSide)
		if err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
		}
		done = i + 1
		progress := exportProgress{Done: done, Total: len(sources)}
		m.cx.Post(func() { m.progress.Set(progress) })
	}
	exported := done - failed
	m.cx.Post(func() {
		m.cancel = nil
		m.busy.Set(false)
		switch {
		case canceled:
			m.status.Set(dialogStatus{Text: locales.ExportCanceled(m.cx, fmt.Sprint(exported)), Err: failed > 0})
		case failed > 0:
			m.status.Set(dialogStatus{Text: locales.ExportPartial(m.cx, fmt.Sprint(exported), fmt.Sprint(failed), firstErr.Error()), Err: true})
		default:
			m.status.Set(dialogStatus{Text: locales.ExportDone(m.cx, fmt.Sprint(exported), folder)})
		}
	})
}

func (m *exportModel) exportOne(source workSource, folder, format string, quality, maxSide int) error {
	wrapped := func(err error) error { return fmt.Errorf("%s: %w", source.label(), err) }
	data, err := source.read()
	if err != nil {
		return wrapped(err)
	}
	var pixels *image.RGBA
	if maxSide > 0 {
		pixels, err = decodeWorkPreview(data, source.item.Name, maxSide)
	} else {
		pixels, err = decodeWorkImage(data, source.item.Name)
	}
	if err != nil {
		return wrapped(err)
	}
	pixels = imageedit.FitMax(pixels, maxSide)
	encoded, err := imageedit.Encode(pixels, format, quality)
	if err != nil {
		return wrapped(err)
	}
	ext := "." + format
	if format == "jpeg" {
		ext = ".jpg"
	}
	stem := strings.TrimSuffix(filepath.Base(source.item.Name), filepath.Ext(source.item.Name))
	_, err = fileops.WriteNew(folder, stem+ext, encoded)
	if err != nil {
		return wrapped(err)
	}
	return nil
}

func (m *exportModel) render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	selectedList := workList("export", m.sources, m.selected, m.busy.Get, m.setSelected)
	smallButton := func(id, text string, press func()) ui.Button {
		return ui.Button{TestID: id, Text: text, Variant: ui.ButtonGhost, Style: buttonStyle(),
			TextStyle: core.Style{FontSize: textSmall}, Disabled: m.busy.Get, OnPress: press}
	}
	formatSelect := ui.Select[string]{TestID: "export-format", Value: m.format.Get, OnChange: m.format.Set,
		Options: []ui.Option[string]{{Value: "png", Label: "PNG"}, {Value: "jpeg", Label: "JPEG"}},
		Style:   fieldStyle(140), Disabled: m.busy.Get, Label: locales.EditorFormat(cx)}
	sizeOptions := []ui.Option[int]{{Value: 0, Label: locales.ExportOriginalSize(cx)}}
	for _, size := range []int{4096, 2048, 1024} {
		sizeOptions = append(sizeOptions, ui.Option[int]{Value: size, Label: locales.ExportSizeOption(cx, fmt.Sprint(size))})
	}
	sizeSelect := ui.Select[int]{TestID: "export-size", Value: m.maxSide.Get, OnChange: m.maxSide.Set,
		Options: sizeOptions, Style: fieldStyle(170), Disabled: m.busy.Get, Label: locales.ExportSize(cx)}
	folderTitle := dynamicText(func() string {
		if folder := m.folder.Get(); folder != "" {
			return folder
		}
		return locales.ExportFolderUnset(cx)
	}, textSmall, ui.Regular, core.ColorTextMuted)
	folderTitle.MaxLines = 2
	folderTitle.TestID = "export-folder"
	progress := core.Show{When: func() bool { return m.progress.Get().Total > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
			tabular(dynamicText(func() string {
				p := m.progress.Get()
				return locales.ExportProgress(cx, fmt.Sprint(p.Done), fmt.Sprint(p.Total))
			}, textSmall, ui.Regular, core.ColorTextMuted)),
			ui.Progress{TestID: "export-progress", Label: locales.ExportWorking(cx),
				Value: func() float32 {
					p := m.progress.Get()
					if p.Total == 0 {
						return 0
					}
					return float32(float64(p.Done) * 100 / float64(p.Total))
				}},
		}}
	}}
	action := core.Dynamic(func(cx *core.Scope) core.Node {
		if m.busy.Get() {
			return ui.Button{TestID: "export-cancel", Text: locales.ExportCancel(cx), Variant: ui.ButtonOutline,
				Style: buttonStyle(), TextStyle: core.Style{FontSize: textBody}, OnPress: func() {
					if m.cancel != nil {
						m.cancel()
					}
				}}
		}
		return ui.Button{TestID: "export-start", Text: locales.ExportStart(cx), Variant: ui.ButtonPrimary,
			Style: buttonStyle(), TextStyle: core.Style{FontSize: textBody}, OnPress: m.start}
	})
	root := workRootStyle(cx, m.v)
	return core.View{Style: root, Children: []core.Node{
		core.View{TestID: "export-sidebar", StyleFunc: func() core.Style {
			return core.Style{Width: core.Pt(330), FlexShrink: core.NoShrink, Background: cx.Palette().Surface, Padding: core.All(20), Gap: 12}
		}, Children: []core.Node{
			workHeading(cx, locales.ExportSelect(cx)),
			core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
				smallButton("export-current", locales.ExportCurrent(cx), m.selectCurrent),
				smallButton("export-all", locales.ExportAll(cx), m.selectAll),
			}},
			tabular(dynamicText(func() string { return locales.ExportSelectedCount(cx, fmt.Sprint(m.selectedCount())) },
				textSmall, ui.Regular, core.ColorTextMuted)),
			selectedList,
		}},
		workVerticalLine(cx),
		core.Scroll{Style: ui.FillRest, Children: []core.Node{core.View{Style: core.Style{Padding: core.All(28), Gap: 22}, Children: []core.Node{
			workHeading(cx, locales.ExportOutput(cx)),
			core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
				workLabel(cx, locales.ExportFolder(cx)),
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12}, Children: []core.Node{
					core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{folderTitle}},
					ui.Button{TestID: "export-choose-folder", Text: locales.ExportChooseFolder(cx), Variant: ui.ButtonOutline,
						Style: buttonStyle(), TextStyle: core.Style{FontSize: textBody}, Disabled: m.busy.Get, OnPress: m.chooseFolder},
				}},
			}},
			core.View{Style: core.Style{Direction: core.Row, Gap: 28, AlignItems: core.AlignEnd}, Children: []core.Node{
				core.View{Style: core.Style{Gap: 8}, Children: []core.Node{workLabel(cx, locales.EditorFormat(cx)), formatSelect}},
				core.View{Style: core.Style{Gap: 8}, Children: []core.Node{workLabel(cx, locales.ExportSize(cx)), sizeSelect}},
			}},
			core.Show{When: func() bool { return m.format.Get() == "jpeg" }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
						workLabel(cx, locales.EditorQuality(cx)),
						tabular(dynamicText(func() string { return fmt.Sprint(m.quality.Get()) }, textSmall, ui.Regular, core.ColorTextMuted)),
					}},
					ui.Slider{TestID: "export-quality", Label: locales.EditorQuality(cx), Min: 40, Max: 100, Step: 1,
						Value:    func() float64 { return float64(m.quality.Get()) },
						Disabled: m.busy.Get,
						OnChange: func(value float64) { m.quality.Set(int(math.Round(value))) }},
				}}
			}},
			core.Text{Content: locales.ExportNote(cx), Style: core.Style{FontSize: textSmall, LineHeight: 20, Color: core.ColorTextMuted}},
			progress,
			core.Show{When: func() bool { return m.status.Get().Text != "" }, Then: func(cx *core.Scope) core.Node {
				return core.Text{TestID: "export-status", ContentFunc: func() string { return m.status.Get().Text },
					Style: core.Style{FontSize: textSmall, LineHeight: 20}, StyleFunc: func() core.Style {
						if m.status.Get().Err {
							return core.Style{Color: colors.Danger()}
						}
						return core.Style{Color: colors.Muted()}
					}}
			}},
			core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd}, Children: []core.Node{action}},
		}}}},
	}}
}
