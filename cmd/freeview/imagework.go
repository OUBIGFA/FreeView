package main

import (
	"errors"
	"math"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/catalog"
	"github.com/OUBIGFA/FreeView/internal/imageedit"
)

var (
	decodeWorkImage   = imageedit.Decode
	decodeWorkPreview = imageedit.DecodePreview
)

// workSource pins an image to the catalog and entry that displayed it. Editing,
// exporting and printing may therefore continue while the main viewer moves
// to another file or folder.
type workSource struct {
	cat  *catalog.Catalog
	item catalog.Item
}

func (s workSource) read() ([]byte, error) {
	if s.cat == nil {
		return nil, errors.New("image source has no catalog")
	}
	return s.cat.Read(s.item)
}

func (s workSource) dir() string {
	if s.cat == nil {
		return ""
	}
	return s.cat.Dir
}

func (s workSource) originalPath() string {
	if s.cat == nil {
		return ""
	}
	if s.cat.Archive != "" {
		return s.cat.Archive
	}
	return s.item.Path
}

func (s workSource) label() string {
	if s.cat != nil && s.cat.Archive != "" && s.item.Path != "" {
		return s.item.Path
	}
	return s.item.Name
}

func workableShown(s shown) bool {
	return s.err == nil && s.pic.Format != "" && s.pic.Scene3D == nil && !s.pic.Preview &&
		s.pic.Format != "svg" && imageedit.Supports(s.item.Name)
}

func (v *viewer) currentWorkSource() (workSource, bool) {
	s := v.img.Get()
	if s.cat == nil || s.item.Path == "" || !workableShown(s) {
		return workSource{}, false
	}
	return workSource{cat: s.cat, item: s.item}, true
}

func (v *viewer) catalogWorkSources() ([]workSource, int) {
	s := v.img.Get()
	if s.cat == nil || !workableShown(s) {
		return nil, -1
	}
	out := make([]workSource, 0, len(s.cat.Items))
	current := -1
	for _, item := range s.cat.Items {
		if !catalog.IsImage(item.Name) || !imageedit.Supports(item.Name) {
			continue
		}
		if item.Path == s.item.Path {
			current = len(out)
		}
		out = append(out, workSource{cat: s.cat, item: item})
	}
	return out, current
}

func (v *viewer) openWorkWindow(key, title string, width, height, minWidth, minHeight core.Points, build func(*core.Scope) core.Node) {
	v.cx.Post(func() {
		opts := desktop.WindowOptions{Title: title, Width: width, Height: height, Key: key,
			Constraints: core.WindowConstraints{MinWidth: minWidth, MinHeight: minHeight}}
		if f, ok := frames.frame(key); ok {
			opts.Frame = f
		}
		desktop.OpenWindow(v.cx, opts, func(cx *core.Scope) core.Node {
			frames.remember(cx, key, func(err error) { v.flash(locales.PrefsSaveFailed(v.cx, err.Error())) })
			return build(cx)
		})
	})
}

type previewRect struct {
	X, Y, Width, Height float32
}

// fitRect centers content with aspect ratio contentW/contentH inside area
// after reserving inset on every side.
func fitRect(areaW, areaH, contentW, contentH, inset float32) previewRect {
	availW, availH := max(float32(0), areaW-2*inset), max(float32(0), areaH-2*inset)
	if availW <= 0 || availH <= 0 || contentW <= 0 || contentH <= 0 {
		return previewRect{}
	}
	scale := min(availW/contentW, availH/contentH)
	w, h := contentW*scale, contentH*scale
	return previewRect{X: inset + (availW-w)/2, Y: inset + (availH-h)/2, Width: w, Height: h}
}

func rectContains(r previewRect, x, y core.Points) bool {
	return float32(x) >= r.X && float32(y) >= r.Y && float32(x) <= r.X+r.Width && float32(y) <= r.Y+r.Height
}

func rectFraction(r previewRect, x, y core.Points) (float64, float64) {
	fx := float64((float32(x) - r.X) / max(float32(1), r.Width))
	fy := float64((float32(y) - r.Y) / max(float32(1), r.Height))
	return math.Max(0, math.Min(1, fx)), math.Max(0, math.Min(1, fy))
}
