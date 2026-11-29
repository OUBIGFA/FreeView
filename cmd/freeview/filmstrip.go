package main

// The thumbnail strip requests only visible entries and owns its bounded cache.
import (
	"bytes"
	"errors"
	"image"
	"image/draw"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/OUBIGFA/FreeView/internal/anim"
	"github.com/OUBIGFA/FreeView/internal/catalog"
	"github.com/OUBIGFA/FreeView/internal/designpreview"
	"github.com/OUBIGFA/FreeView/internal/thumbs"
)

// stripRange is the items the strip shows: as many as fit, around the
// shown one.
func (v *viewer) stripRange() (from, to int) {
	_, cell := v.stripMetrics()
	n := max(1, int(v.viewport.Get().Width-2*dockMargin-16)/cell)
	count, i := v.count.Get(), v.index.Get()
	from = max(0, min(i-n/2, count-n))
	return from, min(count, from+n)
}

func (v *viewer) filmstrip(cx *core.Scope) core.Node {
	e := &v.extras
	return core.View{TestID: "filmstrip",
		StyleFunc: func() core.Style {
			from, to := v.stripRange()
			height, cell := v.stripMetrics()
			width := core.Points((to-from)*cell + 8)
			return panelStyle().Merge(core.Style{Position: core.Absolute, Left: core.Pt((v.viewport.Get().Width - width) / 2), Bottom: core.Pt(v.stripInset()),
				Width: core.Pt(width), Height: core.Pt(height), Padding: core.All(4), Direction: core.Row, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Gap: 8}).Merge(overlayMotionStyle(v.stripReveal.Get(), v.stripVisible()))
		},
		Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			from, to := v.stripRange()
			cat := v.cat
			_, cell := v.stripMetrics()
			var cells []core.Node
			for j := from; j < to && cat != nil && j < len(cat.Items); j++ {
				item := cat.Items[j]
				v.wantThumb(cat, item)
				cells = append(cells, core.View{TestID: "strip-" + strconv.Itoa(j), Role: core.RoleButton, Label: item.Name,
					Focusable: func() bool { return true }, OnPress: func(core.PressEvent) { v.show(j) },
					OnKeyDown: func(ev core.KeyEvent) bool {
						if ev.Shortcut() == "enter" || ev.Shortcut() == "space" {
							v.show(j)
							return true
						}
						return false
					},
					StyleFunc: func() core.Style {
						border := core.RGBA(0xffffff, 0.15)
						if v.index.Get() == j {
							border = core.RGB(darkFocus)
						}
						return core.Style{Width: core.Pt(core.Points(cell - 8)), Height: core.Pt(core.Points(cell - 8)), CornerRadius: radiusControl, BorderWidth: 2, BorderColor: border,
							FocusVisible: ui.FocusRing(cx, -4),
							AlignItems:   core.AlignCenter, JustifyContent: core.JustifyCenter, Overflow: core.Hidden}
					},
					Children: []core.Node{core.Image{ResizeMode: core.Contain, SourceFunc: func() core.ImageSource {
						e.thumbsAdded.Get()
						if t := e.thumbs[thumbKey(cat, item)]; t != nil {
							return core.ImageSource{Pixels: t}
						}
						return core.ImageSource{}
					}, Style: core.Style{Width: core.Pct(100), Height: core.Pct(100), PointerEvents: core.PointerEventsNone}}}})
			}
			return core.Group(cells)
		})}}
}

func thumbKey(cat *catalog.Catalog, item catalog.Item) string { return cat.Archive + "|" + item.Path }

// wantThumb makes item's thumbnail on a heavy worker unless it is made or
// being made. Files get the shell's; archive entries are decoded here.
func (v *viewer) wantThumb(cat *catalog.Catalog, item catalog.Item) {
	e := &v.extras
	key := thumbKey(cat, item)
	if e.thumbs[key] != nil || e.thumbAsked[key] {
		return
	}
	e.thumbAsked[key] = true
	ctx := e.thumbWork
	design := v.cfg.Get().DesignPreviews
	background(ctx, func() {
		var img *image.RGBA
		var err error
		if design && designpreview.Supports(item.Name) {
			var data []byte
			data, err = cat.Read(item)
			if err == nil {
				img, err = renderDesign(ctx, data, thumbSize)
			}
		}
		if img == nil && ctx.Err() == nil {
			img, err = makeThumb(cat, item)
		}
		v.cx.Post(func() {
			if ctx.Err() != nil || !e.thumbAsked[key] {
				return
			}
			delete(e.thumbAsked, key)
			if err != nil || img == nil {
				return
			}
			e.thumbs[key] = img
			e.thumbOrder = append(e.thumbOrder, key)
			if len(e.thumbOrder) > thumbCache {
				delete(e.thumbs, e.thumbOrder[0])
				e.thumbOrder = e.thumbOrder[1:]
			}
			e.thumbsAdded.Update(func(n int) int { return n + 1 })
		})
	})
}

func makeThumb(cat *catalog.Catalog, item catalog.Item) (*image.RGBA, error) {
	if cat.Archive == "" {
		if img, err := thumbs.File(item.Path, thumbSize); err == nil {
			return img, nil
		}
	}
	pic, err := readPicture(cat, item)
	if err != nil {
		return nil, err
	}
	if pic.Pixels != nil {
		return thumbs.Image(pic.Pixels, thumbSize), nil
	}
	if pic.Format == "webp" && anim.IsAnimated(pic.Data) {
		img, err := anim.WebPPreview(pic.Data, cacheBytes/2)
		if err != nil {
			return nil, err
		}
		return thumbs.Image(img, thumbSize), nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(pic.Data))
	if err != nil {
		return nil, err
	}
	if int64(cfg.Width)*int64(cfg.Height) > 1<<28 {
		return nil, errors.New("too large for a thumbnail")
	}
	m, _, err := image.Decode(bytes.NewReader(pic.Data))
	if err != nil {
		return nil, err
	}
	rgba, ok := m.(*image.RGBA)
	if !ok {
		rgba = image.NewRGBA(m.Bounds())
		draw.Draw(rgba, rgba.Rect, m, m.Bounds().Min, draw.Src)
	}
	return thumbs.Image(rgba, thumbSize), nil
}
