package main

// The features off the fast path. Showing an image stays what it was:
// read the file, decode for display, show it; none of this file runs
// before the image is on screen, and nothing here blocks the engine's
// goroutine. Enhancement work (thumbnails, animation frames, metadata) runs on at most
// heavyWorkers goroutines, starts only when its feature is on and needed,
// and its result is dropped when the user has moved on; queued work is canceled.

import (
	"context"
	"image"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/OUBIGFA/FreeView/internal/anim"
	"github.com/OUBIGFA/FreeView/internal/meta"
	"github.com/OUBIGFA/FreeView/internal/picture"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

const (
	// heavyWorkers bounds the goroutines doing heavy work, leaving the
	// other cores to nsgo's decoding and drawing of the shown image.
	heavyWorkers = 2
	// settleDelay is how long the view must stay still before it is
	// resampled: zooming and panning use Direct2D's quick filtering.
	settleDelay = 250 * time.Millisecond
	// navSize is the overview's longest side in points.
	navSize = 180
	// stripHeight, stripCell and thumbSize lay out the strip of
	// thumbnails; thumbCache is how many thumbnails stay.
	stripHeight = 96
	stripCell   = 80
	thumbSize   = 144
	thumbCache  = 400
	// stripPrefetchDelay is how long an image stays shown before the
	// hidden strip's thumbnails are made.
	stripPrefetchDelay = 600 * time.Millisecond
	// typeBadgeSize is the side of the type icon on a design thumbnail,
	// a quarter of the cell, as Explorer's overlay is of a thumbnail.
	typeBadgeSize = 20
	// promptShown bounds the prompt in the information overlay.
	promptShown = 600
)

var heavy = make(chan struct{}, heavyWorkers)

// background runs fn on a heavy worker, waiting for one to be free, at
// below-normal priority: the fast path never waits for a core behind it.
func background(ctx context.Context, fn func()) {
	go func() {
		select {
		case heavy <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-heavy }()
		if ctx.Err() != nil {
			return
		}
		lowPriority(fn)
	}()
}

// background captures the image lifetime on the engine goroutine. Work
// waiting for a slot is discarded when the image is replaced or closed.
func (v *viewer) background(fn func()) { background(v.extras.work, fn) }

// animatedPicture reports whether p is an animated GIF, APNG or WebP.
func animatedPicture(p picture.Picture) bool {
	return (p.Format == "gif" || p.Format == "png" || p.Format == "webp") && anim.IsAnimated(p.Data)
}

func (v *viewer) cancelExtras() {
	if v.extras.cancel != nil {
		v.extras.cancel()
	}
}

// extras is the state of the features off the fast path; the engine's
// goroutine owns it.
type extras struct {
	work        context.Context
	cancel      context.CancelFunc
	thumbWork   context.Context // thumbnail requests belong to the catalog, not one selected image
	thumbCancel context.CancelFunc
	seq         uint64 // bumped for every image committed; results check it
	animated    bool   // the shown image is an animated GIF, APNG or WebP

	nav    *core.Signal[navThumb]
	navSeq uint64 // the image nav is for or being made for

	meta    *core.Signal[details]
	metaSeq uint64

	stripOn     *core.Signal[bool]
	thumbs      map[string]*image.RGBA
	thumbOrder  []string
	thumbAsked  map[string]bool
	thumbsAdded *core.Signal[int]
	// typeIcons are the file type icons by extension, nil while asked.
	typeIcons map[string]*image.RGBA

	player   *anim.Player
	frames   *anim.Animation
	paused   bool
	tickAt   time.Time
	tickSeq  uint64
	decoding bool
	pending  []func()

	renaming *core.Signal[bool]

	display     []byte // the monitor's ICC profile, nil for sRGB
	displayRead bool
}

// navThumb is the overview's picture: upright when it came from the
// shell, which applies the EXIF orientation, else as the file stores it.
type navThumb struct {
	src     core.ImageSource
	upright bool
	seq     uint64
}

// details are what the information overlay adds once it opens.
type details struct {
	info meta.Info
	live bool
	seq  uint64
}

func (v *viewer) initExtras(cx *core.Scope) {
	e := &v.extras
	e.work, e.cancel = context.WithCancel(context.Background())
	e.thumbWork, e.thumbCancel = context.WithCancel(context.Background())
	e.nav = core.NewSignalFunc(cx, navThumb{}, never[navThumb])
	e.meta = core.NewSignalFunc(cx, details{}, never[details])
	e.stripOn = core.NewSignal(cx, false)
	e.thumbsAdded = core.NewSignal(cx, 0)
	e.renaming = core.NewSignal(cx, false)
	e.thumbs, e.thumbAsked, e.typeIcons = map[string]*image.RGBA{}, map[string]bool{}, map[string]*image.RGBA{}
	cx.Effect(v.wantNav)
	cx.Effect(v.wantDetails)
}

// commitExtras starts over for the image just committed.
func (v *viewer) commitExtras(s shown) {
	e := &v.extras
	v.cancelExtras()
	e.work, e.cancel = context.WithCancel(context.Background())
	e.seq++
	e.player, e.frames, e.paused, e.decoding, e.pending = nil, nil, false, false, nil
	e.tickSeq++
	e.renaming.Set(false)
	p := s.pic
	e.animated = s.err == nil && animatedPicture(p)
	if s.err != nil || s.src.Empty() {
		return
	}
	switch {
	case e.animated:
		// All animation formats share one decoder and controlled player.
		v.withAnimation(func() {})

	}
}

// edgeAction is what a click at p does with edge clicks on: the left and
// right sixths move, their top corners turn the image.
func (v *viewer) edgeAction(p core.Point) settings.Action {
	vp := v.viewport.Get()
	x, y := float64(p.X)/float64(vp.Width), float64(p.Y)/float64(vp.Height)
	corner := y < 0.15
	switch {
	case x < 1.0/6 && corner:
		return settings.RotateLeft
	case x > 5.0/6 && corner:
		return settings.RotateRight
	case x < 1.0/6:
		return settings.Previous
	case x > 5.0/6:
		return settings.Next
	}
	return settings.None
}
