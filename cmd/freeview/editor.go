package main

import (
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/imageedit"
)

type editorModel struct {
	cx           *core.Scope
	v            *viewer
	source       workSource
	original     []byte
	ratio        *core.Signal[float64]
	previewBase  *image.RGBA
	options      *core.Signal[imageedit.Options]
	format       *core.Signal[string]
	quality      *core.Signal[int]
	preview      *core.Signal[*image.RGBA]
	previewSize  *core.Signal[core.Size]
	loading      *core.Signal[bool]
	saving       *core.Signal[bool]
	status       *core.Signal[dialogStatus]
	previewSeq   uint64
	previewTimer *time.Timer
	dragging     bool
	dragStartX   float64
	dragStartY   float64
	dragBefore   imageedit.Crop
}

func (v *viewer) openEditor() {
	source, ok := v.currentWorkSource()
	if !ok {
		return
	}
	v.openWorkWindow("editor", locales.EditorTitle(v.cx), 1040, 720, 820, 560, func(cx *core.Scope) core.Node {
		model := newEditorModel(cx, v, source)
		model.load()
		return model.render(cx)
	})
}

func newEditorModel(cx *core.Scope, v *viewer, source workSource) *editorModel {
	model := &editorModel{cx: cx, v: v, source: source}
	model.ratio = core.NewSignal(cx, 0.0)
	model.options = core.NewSignal(cx, imageedit.DefaultOptions())
	model.format = core.NewSignal(cx, "png")
	model.quality = core.NewSignal(cx, 90)
	model.preview = core.NewSignal(cx, (*image.RGBA)(nil))
	model.previewSize = core.NewSignal(cx, core.Size{})
	model.loading = core.NewSignal(cx, true)
	model.saving = core.NewSignal(cx, false)
	model.status = core.NewSignal(cx, dialogStatus{})
	cx.Cleanup(func() {
		model.previewSeq++
		if model.previewTimer != nil {
			model.previewTimer.Stop()
		}
	})
	return model
}

func (m *editorModel) load() {
	m.loading.Set(true)
	go func() {
		data, err := m.source.read()
		var previewBase *image.RGBA
		if err == nil {
			previewBase, err = decodeWorkPreview(data, m.source.item.Name, 1200)
		}
		m.cx.Post(func() {
			m.loading.Set(false)
			if err != nil {
				m.status.Set(dialogStatus{Text: locales.EditorLoadFailed(m.cx, err.Error()), Err: true})
				return
			}
			// Keep the original bytes pinned, but only decode full pixels on save.
			m.original, m.previewBase = data, previewBase
			m.preview.Set(previewBase)
		})
	}()
}

func (m *editorModel) schedulePreview() {
	if m.previewBase == nil {
		return
	}
	m.previewSeq++
	seq := m.previewSeq
	options := m.options.Get()
	options.Crop = imageedit.FullCrop()
	if m.previewTimer != nil {
		m.previewTimer.Stop()
	}
	m.previewTimer = time.AfterFunc(24*time.Millisecond, func() {
		pixels := imageedit.Render(m.previewBase, options)
		m.cx.Post(func() {
			if seq == m.previewSeq {
				m.preview.Set(pixels)
			}
		})
	})
}

func (m *editorModel) update(fn func(*imageedit.Options), preview bool) {
	if m.saving.Get() || m.previewBase == nil {
		return
	}
	options := m.options.Get()
	fn(&options)
	m.options.Set(imageedit.NormalizeOptions(options))
	m.status.Set(dialogStatus{})
	if preview {
		m.schedulePreview()
	}
}

func (m *editorModel) rotate(delta int) {
	m.update(func(o *imageedit.Options) {
		o.Rotate = (o.Rotate + delta + 360) % 360
		c := o.Crop
		if delta > 0 {
			o.Crop = imageedit.Crop{Left: 1 - c.Bottom, Top: c.Left, Right: 1 - c.Top, Bottom: c.Right}
		} else {
			o.Crop = imageedit.Crop{Left: c.Top, Top: 1 - c.Right, Right: c.Bottom, Bottom: 1 - c.Left}
		}
		if r := m.ratio.Get(); r > 0 {
			m.ratio.Set(1 / r)
		}
	}, true)
}

func (m *editorModel) flip(horizontal bool) {
	m.update(func(o *imageedit.Options) {
		// Render mirrors the source before rotating it. Match the visible axis.
		if horizontal != (o.Rotate%180 != 0) {
			o.FlipH = !o.FlipH
		} else {
			o.FlipV = !o.FlipV
		}
		if horizontal {
			left, right := o.Crop.Left, o.Crop.Right
			o.Crop.Left, o.Crop.Right = 1-right, 1-left
		} else {
			top, bottom := o.Crop.Top, o.Crop.Bottom
			o.Crop.Top, o.Crop.Bottom = 1-bottom, 1-top
		}
	}, true)
}

func (m *editorModel) reset() {
	if m.saving.Get() || m.previewBase == nil {
		return
	}
	m.ratio.Set(0)
	m.options.Set(imageedit.DefaultOptions())
	m.status.Set(dialogStatus{})
	m.schedulePreview()
}

func (m *editorModel) save() {
	if m.previewBase == nil || m.saving.Get() {
		return
	}
	m.saving.Set(true)
	m.status.Set(dialogStatus{})
	options, format, quality := m.options.Get(), m.format.Get(), m.quality.Get()
	originalData, source := m.original, m.source
	go func() {
		base, err := decodeWorkImage(originalData, source.item.Name)
		var data []byte
		if err == nil {
			data, err = imageedit.Encode(imageedit.Render(base, options), format, quality)
		}
		m.cx.Post(func() {
			if err != nil {
				m.saving.Set(false)
				m.status.Set(dialogStatus{Text: locales.EditorSaveFailed(m.cx, err.Error()), Err: true})
				return
			}
			ext := "." + format
			if format == "jpeg" {
				ext = ".jpg"
			}
			stem := strings.TrimSuffix(filepath.Base(source.item.Name), filepath.Ext(source.item.Name))
			name := stem + "-edited" + ext
			sameSource := locales.EditorSameSource(m.cx)
			m.cx.SaveFile(core.SaveOptions{Name: name, Start: source.dir(), Data: data,
				Accept: func(path string) error {
					original := source.originalPath()
					if sameWorkFile(original, path) {
						return errors.New(sameSource)
					}
					return nil
				}}, func(saved bool, path string, err error) {
				m.saving.Set(false)
				switch {
				case err != nil:
					m.status.Set(dialogStatus{Text: locales.EditorSaveFailed(m.cx, err.Error()), Err: true})
				case saved:
					m.status.Set(dialogStatus{Text: locales.EditorSaved(m.cx, path)})
				}
			})
		})
	}()
}

func sameWorkFile(original, path string) bool {
	if original == "" {
		return false
	}
	if strings.EqualFold(filepath.Clean(path), filepath.Clean(original)) {
		return true
	}
	dst, err := os.Stat(path)
	if err != nil {
		return false
	}
	src, err := os.Stat(original)
	return err == nil && os.SameFile(src, dst)
}

const editorInset = 24

func (m *editorModel) previewRect() previewRect {
	pixels := m.preview.Get()
	if pixels == nil {
		return previewRect{}
	}
	area := m.previewSize.Get()
	return fitRect(float32(area.Width), float32(area.Height), float32(pixels.Rect.Dx()), float32(pixels.Rect.Dy()), editorInset)
}

// Constrain the crop in image space while dragging in any direction.
func dragCrop(x0, y0, x, y, ratio float64, rect previewRect) imageedit.Crop {
	if ratio > 0 {
		r := ratio * float64(rect.Height) / float64(rect.Width)
		dx, dy := x-x0, y-y0
		w := min(math.Abs(dx), math.Abs(dy)*r)
		x, y = x0+math.Copysign(w, dx), y0+math.Copysign(w/r, dy)
	}
	return imageedit.Crop{Left: min(x0, x), Top: min(y0, y), Right: max(x0, x), Bottom: max(y0, y)}
}

func (m *editorModel) pan(e core.PanEvent) {
	if m.saving.Get() || m.previewBase == nil {
		return
	}
	rect := m.previewRect()
	if rect.Width <= 0 || rect.Height <= 0 {
		return
	}
	switch e.Phase {
	case core.GestureBegan:
		if !rectContains(rect, e.Position.X, e.Position.Y) {
			return
		}
		m.dragging = true
		m.status.Set(dialogStatus{})
		m.dragStartX, m.dragStartY = rectFraction(rect, e.Position.X, e.Position.Y)
		m.dragBefore = m.options.Get().Crop
	case core.GestureChanged:
		if !m.dragging {
			return
		}
		x, y := rectFraction(rect, e.Position.X, e.Position.Y)
		crop := dragCrop(m.dragStartX, m.dragStartY, x, y, m.ratio.Get(), rect)
		if crop.Left < crop.Right && crop.Top < crop.Bottom {
			m.update(func(o *imageedit.Options) { o.Crop = crop }, false)
		}
	case core.GestureEnded, core.GestureCancelled:
		if !m.dragging {
			return
		}
		m.dragging = false
		crop := m.options.Get().Crop
		if e.Phase == core.GestureCancelled || (crop.Right-crop.Left)*float64(rect.Width) < 2 || (crop.Bottom-crop.Top)*float64(rect.Height) < 2 {
			m.update(func(o *imageedit.Options) { o.Crop = m.dragBefore }, false)
		}
	}
}

func (m *editorModel) previewNode(cx *core.Scope) core.Node {
	overlay := core.Canvas{
		Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0)},
		Draw: func(d *core.Drawing, _ core.Size) {
			rect := m.previewRect()
			if rect.Width <= 0 || rect.Height <= 0 {
				return
			}
			crop := m.options.Get().Crop
			x0 := rect.X + float32(crop.Left)*rect.Width
			y0 := rect.Y + float32(crop.Top)*rect.Height
			x1 := rect.X + float32(crop.Right)*rect.Width
			y1 := rect.Y + float32(crop.Bottom)*rect.Height
			if crop == imageedit.FullCrop() {
				return
			}
			shade := core.RGBA(0, 0.58)
			d.SetFillColor(shade)
			d.FillRect(rect.X, rect.Y, rect.Width, y0-rect.Y)
			d.FillRect(rect.X, y1, rect.Width, rect.Y+rect.Height-y1)
			d.FillRect(rect.X, y0, x0-rect.X, y1-y0)
			d.FillRect(x1, y0, rect.X+rect.Width-x1, y1-y0)
			d.SetStrokeColor(core.RGB(0xffffff))
			d.SetLineWidth(2)
			d.StrokeRect(x0, y0, x1-x0, y1-y0)
		},
	}
	return core.View{TestID: "editor-preview",
		Style: core.Style{Position: core.Relative, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0),
			Background: core.RGB(viewportColor)}, OnPan: m.pan,
		OnLayout: func(b core.Bounds) {
			if m.previewSize.GetUntracked() != b.Size {
				m.previewSize.Set(b.Size)
			}
		},
		Children: []core.Node{
			core.Image{TestID: "editor-image", ResizeMode: core.Contain, SourceFunc: func() core.ImageSource {
				return core.ImageSource{Pixels: m.preview.Get()}
			}, Style: core.Style{Position: core.Absolute, Left: core.Pt(editorInset), Right: core.Pt(editorInset), Top: core.Pt(editorInset), Bottom: core.Pt(editorInset)}},
			overlay,
			core.Show{When: m.loading.Get, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0),
					AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{
					ui.Text(locales.EditorLoading(cx), textBody, ui.Regular, func() core.Color { return core.RGB(overlayTextColor) })}}
			}},
		}}
}

func (m *editorModel) adjustment(cx *core.Scope, id, label string, get func(imageedit.Options) float64, set func(*imageedit.Options, float64)) core.Node {
	slider := ui.Slider{TestID: "editor-" + id, Label: label, Min: -100, Max: 100, Step: 1,
		Value: func() float64 { return get(m.options.Get()) },
		OnChange: func(value float64) {
			m.update(func(o *imageedit.Options) { set(o, value) }, true)
		}}
	return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter}, Children: []core.Node{
			workLabel(cx, label),
			ui.Tabular(ui.Textf(func() string {
				return fmt.Sprintf("%+.0f", get(m.options.Get()))
			}, textSmall, ui.Regular, ui.ColorsOf(cx).Muted)),
		}},
		slider,
	}}
}

func (m *editorModel) render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	button := func(id, text string, press func()) ui.Button {
		return ui.Button{TestID: id, Text: text, Variant: ui.ButtonOutline, Style: buttonStyle().Merge(core.Style{FlexGrow: 1}),
			TextStyle: core.Style{FontSize: textSmall}, OnPress: press}
	}
	formatSelect := ui.Select[string]{TestID: "editor-format", Value: m.format.Get, OnChange: func(format string) {
		if !m.saving.Get() {
			m.format.Set(format)
			m.status.Set(dialogStatus{})
		}
	},
		Options: []ui.Option[string]{{Value: "png", Label: "PNG"}, {Value: "jpeg", Label: "JPEG"}},
		Style:   fieldStyle(120), Label: locales.EditorFormat(cx)}
	quality := core.Show{When: func() bool { return m.format.Get() == "jpeg" }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
				workLabel(cx, locales.EditorQuality(cx)),
				ui.Tabular(ui.Textf(func() string { return fmt.Sprintf("%d", m.quality.Get()) }, textSmall, ui.Regular, colors.Muted)),
			}},
			ui.Slider{TestID: "editor-quality", Label: locales.EditorQuality(cx), Min: 40, Max: 100, Step: 1,
				Value: func() float64 { return float64(m.quality.Get()) }, OnChange: func(value float64) {
					if !m.saving.Get() {
						m.quality.Set(int(math.Round(value)))
						m.status.Set(dialogStatus{})
					}
				}},
		}}
	}}
	side := core.View{TestID: "editor-controls", StyleFunc: func() core.Style {
		return core.Style{Width: core.Pt(330), FlexShrink: core.NoShrink, Background: cx.Palette().Surface}
	}, Children: []core.Node{
		core.View{Style: core.Style{Padding: core.Edges{Top: 20, Right: 20, Bottom: 14, Left: 20}, Gap: 4}, Children: []core.Node{
			workHeading(cx, locales.EditorTitle(cx)),
			core.Text{Content: m.source.label(), MaxLines: 1, Style: core.Style{FontSize: textSmall}, StyleFunc: ui.Colored(colors.Muted)},
		}},
		hairline(cx),
		core.Scroll{Style: ui.FillRest, Children: []core.Node{core.View{Style: core.Style{Padding: core.All(20), Gap: 22}, Children: []core.Node{
			core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				workHeading(cx, locales.EditorTransform(cx)),
				workLabel(cx, locales.EditorHint(cx)),
				core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
					button("editor-rotate-left", locales.EditorRotateLeft(cx), func() { m.rotate(-90) }),
					button("editor-rotate-right", locales.EditorRotateRight(cx), func() { m.rotate(90) }),
				}},
				core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
					button("editor-flip-h", locales.EditorFlipH(cx), func() { m.flip(true) }),
					button("editor-flip-v", locales.EditorFlipV(cx), func() { m.flip(false) }),
				}},
			}},
			core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
					workHeading(cx, locales.EditorCrop(cx)),
					ui.Button{TestID: "editor-crop-reset", Text: locales.EditorCropReset(cx), Variant: ui.ButtonGhost,
						Style: buttonStyle(), TextStyle: core.Style{FontSize: textSmall}, OnPress: func() {
							m.update(func(o *imageedit.Options) { m.ratio.Set(0); o.Crop = imageedit.FullCrop() }, false)
						}},
				}},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
					workLabel(cx, locales.EditorRatio(cx)),
					ui.Select[float64]{TestID: "editor-ratio", Label: locales.EditorRatio(cx), Value: m.ratio.Get,
						Style: fieldStyle(140), Disabled: m.saving.Get,
						Options: []ui.Option[float64]{{Value: 0, Label: locales.EditorFree(cx)}, {Value: 1, Label: "1:1"},
							{Value: 4.0 / 3, Label: "4:3"}, {Value: 3.0 / 4, Label: "3:4"}, {Value: 3.0 / 2, Label: "3:2"}, {Value: 2.0 / 3, Label: "2:3"},
							{Value: 16.0 / 9, Label: "16:9"}, {Value: 9.0 / 16, Label: "9:16"}},
						OnChange: func(r float64) {
							m.update(func(o *imageedit.Options) {
								m.ratio.Set(r)
								if r == 0 {
									return
								}
								rect := m.previewRect()
								c := dragCrop(0, 0, 1, 1, r, rect)
								c.Left, c.Top = (1-c.Right)/2, (1-c.Bottom)/2
								c.Right, c.Bottom = 1-c.Left, 1-c.Top
								o.Crop = c
							}, false)
						}},
				}},
				ui.Tabular(ui.Textf(func() string {
					crop := m.options.Get().Crop
					return locales.EditorCropSize(cx,
						fmt.Sprintf("%.0f%%", (crop.Right-crop.Left)*100),
						fmt.Sprintf("%.0f%%", (crop.Bottom-crop.Top)*100))
				}, textSmall, ui.Regular, colors.Muted)),
			}},
			core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				workHeading(cx, locales.EditorColor(cx)),
				m.adjustment(cx, "brightness", locales.EditorBrightness(cx), func(o imageedit.Options) float64 { return o.Brightness },
					func(o *imageedit.Options, value float64) { o.Brightness = value }),
				m.adjustment(cx, "contrast", locales.EditorContrast(cx), func(o imageedit.Options) float64 { return o.Contrast },
					func(o *imageedit.Options, value float64) { o.Contrast = value }),
				m.adjustment(cx, "saturation", locales.EditorSaturation(cx), func(o imageedit.Options) float64 { return o.Saturation },
					func(o *imageedit.Options, value float64) { o.Saturation = value }),
				core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter}, Children: []core.Node{
					workLabel(cx, locales.EditorGrayscale(cx)),
					ui.Switch{TestID: "editor-grayscale", Label: locales.EditorGrayscale(cx),
						Checked:  func() bool { return m.options.Get().Grayscale },
						OnChange: func(on bool) { m.update(func(o *imageedit.Options) { o.Grayscale = on }, true) }},
				}},
				core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter}, Children: []core.Node{
					workLabel(cx, locales.EditorInvert(cx)),
					ui.Switch{TestID: "editor-invert", Label: locales.EditorInvert(cx),
						Checked:  func() bool { return m.options.Get().Invert },
						OnChange: func(on bool) { m.update(func(o *imageedit.Options) { o.Invert = on }, true) }},
				}},
			}},
			core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				workHeading(cx, locales.EditorOutput(cx)),
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
					workLabel(cx, locales.EditorFormat(cx)), formatSelect,
				}},
				quality,
				workLabel(cx, locales.EditorAnimatedNote(cx)),
			}},
			ui.Button{TestID: "editor-reset", Text: locales.EditorReset(cx), Variant: ui.ButtonGhost, Style: buttonStyle(),
				TextStyle: core.Style{FontSize: textSmall}, OnPress: m.reset},
		}}}},
		hairline(cx),
		core.View{Style: core.Style{Padding: core.All(20), Gap: 12}, Children: []core.Node{
			ui.Button{TestID: "editor-save", Text: locales.EditorSave(cx), Variant: ui.ButtonPrimary,
				Busy: m.saving.Get, BusyLabelFunc: func() string { return locales.EditorSaving(cx) },
				Disabled: func() bool { return m.loading.Get() || m.previewBase == nil || m.saving.Get() }, Style: buttonStyle(),
				TextStyle: core.Style{FontSize: textBody}, OnPress: m.save},
			core.Show{When: func() bool { return m.status.Get().Text != "" }, Then: func(cx *core.Scope) core.Node {
				return core.Text{TestID: "editor-status", ContentFunc: func() string { return m.status.Get().Text },
					Style: core.Style{FontSize: textSmall, LineHeight: 20}, StyleFunc: func() core.Style {
						if m.status.Get().Err {
							return core.Style{Color: colors.Danger()}
						}
						return core.Style{Color: colors.Muted()}
					}}
			}},
		}},
	}}
	root := workRootStyle(cx, m.v)
	return core.View{Style: root, Children: []core.Node{m.previewNode(cx), side}}
}
