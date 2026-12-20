package main

// The thumbnail strip requests only visible entries and owns its bounded cache.
import (
	"context"
	"image"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/OUBIGFA/FreeView/internal/anim"
	"github.com/OUBIGFA/FreeView/internal/catalog"
	"github.com/OUBIGFA/FreeView/internal/designpreview"
	"github.com/OUBIGFA/FreeView/internal/picture"
	"github.com/OUBIGFA/FreeView/internal/scene3d"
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
				badge := v.typeBadge(j, item.Name)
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
					}, Style: core.Style{Width: core.Pct(100), Height: core.Pct(100), PointerEvents: core.PointerEventsNone}}, badge}})
			}
			return core.Group(cells)
		})}}
}

// prefetchStrip makes the thumbnails the strip would show, nearest the
// shown image first, once that image stays shown for stripPrefetchDelay,
// so the strip has them when the mouse opens it: made only on opening,
// a cold 26 MP JPEG took the shell about 140 ms each. Waiting keeps quick
// browsing and the settled resample ahead of it on the heavy workers.
func (v *viewer) prefetchStrip() {
	if !v.cfg.Get().Filmstrip {
		return
	}
	seq := v.extras.seq
	v.cx.AfterFunc(stripPrefetchDelay, func() {
		if seq != v.extras.seq || v.cat == nil || !v.cfg.Get().Filmstrip {
			return
		}
		from, to := v.stripRange()
		i := v.index.Get()
		order := make([]int, 0, to-from)
		for j := from; j < to && j < len(v.cat.Items); j++ {
			order = append(order, j)
		}
		slices.SortStableFunc(order, func(a, b int) int { return abs(a-i) - abs(b-i) })
		for _, j := range order {
			v.wantThumb(v.cat, v.cat.Items[j])
		}
	})
}

func abs(n int) int { return max(n, -n) }

// typeBadge marks a design file's thumbnail with its type's icon, as
// Explorer lays the associated program's icon over the lower right corner
// of a thumbnail (TypeOverlay), so a PSD, AI, EPS, PDF or SVG tells its
// format. Other images get none, as Explorer's photo thumbnails do not.
func (v *viewer) typeBadge(j int, name string) core.Node {
	if !designpreview.Supports(name) && !catalog.IsModel3D(name) {
		return nil
	}
	e := &v.extras
	ext := strings.ToLower(filepath.Ext(name))
	if _, asked := e.typeIcons[ext]; !asked {
		e.typeIcons[ext] = nil
		background(context.Background(), func() {
			icon, err := thumbs.TypeIcon(name)
			v.cx.Post(func() {
				if err == nil {
					e.typeIcons[ext] = icon
					e.thumbsAdded.Update(func(n int) int { return n + 1 })
				}
			})
		})
	}
	return core.Image{TestID: "strip-badge-" + strconv.Itoa(j), ResizeMode: core.Contain, SourceFunc: func() core.ImageSource {
		e.thumbsAdded.Get()
		if icon := e.typeIcons[ext]; icon != nil {
			return core.ImageSource{Pixels: icon}
		}
		return core.ImageSource{}
	}, Style: core.Style{Position: core.Absolute, Right: core.Pt(2), Bottom: core.Pt(2), Width: core.Pt(typeBadgeSize), Height: core.Pt(typeBadgeSize), PointerEvents: core.PointerEventsNone}}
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
			img, err = makeThumbContext(ctx, cat, item)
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
	return makeThumbContext(context.Background(), cat, item)
}

func makeThumbContext(ctx context.Context, cat *catalog.Catalog, item catalog.Item) (*image.RGBA, error) {
	if cat.Archive == "" {
		if img, err := thumbs.File(item.Path, thumbSize); err == nil {
			return img, nil
		}
	}
	if scene3d.IsF3D(item.Name) {
		if !scene3d.F3DAvailable() {
			return nil, scene3d.ErrF3DMissing
		}
		var archiveData []byte
		pathHint := item.Name
		if cat.Archive == "" && item.Path != "" {
			pathHint = item.Path
		} else {
			var err error
			archiveData, err = cat.Read(item)
			if err != nil {
				return nil, err
			}
		}
		return scene3d.RenderF3DThumbnail(ctx, pathHint, archiveData, thumbSize)
	}
	pic, err := readPicture(cat, item)
	if err != nil {
		return nil, err
	}
	if animatedPicture(pic) {
		img, err := anim.Preview(pic.Data, cacheBytes/2)
		if err != nil {
			return nil, err
		}
		return thumbs.Image(img, thumbSize), nil
	}
	if pic.Scene3D != nil && pic.Pixels != nil {
		return thumbs.Image(pic.Pixels, thumbSize), nil
	}
	scale := min(1, float64(thumbSize)/float64(max(pic.Width, pic.Height)))
	return picture.DecodeDisplay(pic, max(1, int(float64(pic.Width)*scale)), max(1, int(float64(pic.Height)*scale)))
}
