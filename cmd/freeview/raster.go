package main

// Raster display uses system decoders or the established format libraries. Like
// JPEGView's prepared display cache, slots keep the displayed result as well
// as the original file identity. Zooming asks for more source pixels; it never
// mistakes a fitted image for a full-resolution original.
import (
	"context"
	"image"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/anim"
	"github.com/OUBIGFA/FreeView/internal/colorprofile"
	"github.com/OUBIGFA/FreeView/internal/designpreview"
	"github.com/OUBIGFA/FreeView/internal/picture"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

type rasterRequest struct {
	w, h   int
	manage bool
}

type rasterState struct {
	request rasterRequest
	preview bool
	waiting bool
	cancel  context.CancelFunc
	seq     uint64
}

func (v *viewer) rasterRequest(pic picture.Picture, scale float64) rasterRequest {
	return requestAt(pic, scale, v.cfg.Get())
}

func requestAt(pic picture.Picture, scale float64, cfg settings.Config) rasterRequest {
	if !cfg.SmoothZoom {
		scale = 1 // disabling smooth shrinking uses the original sampling
	}
	scale = math.Min(1, scale)
	w := max(1, int(math.Ceil(float64(pic.Width)*scale)))
	h := max(1, int(math.Ceil(float64(pic.Height)*scale)))
	w, h = clampBitmapSize(w, h, displayBitmapLimit())
	return rasterRequest{w, h, cfg.ColorManagement}
}

// Initial requests use the next image's own dimensions and EXIF orientation,
// not the current image's scale. This also sizes speculative decode correctly.
func (v *viewer) initialRaster(pic picture.Picture) rasterRequest {
	vp, ratio := v.viewport.Get(), v.ratio()
	return fittedRequest(pic, v.cfg.Get(), float64(vp.Width)*ratio, float64(vp.Height)*ratio)
}

func fittedRequest(pic picture.Picture, cfg settings.Config, width, height float64) rasterRequest {
	w, h := float64(pic.Width), float64(pic.Height)
	rot, _ := picture.OrientationTransform(pic.Orientation)
	if rot%180 != 0 {
		w, h = h, w
	}
	scale := 1.0
	if w > 0 && h > 0 && width > 0 && height > 0 && cfg.Fit != settings.FitOriginal {
		scale = math.Min(width/w, height/h)
	}
	return requestAt(pic, scale, cfg)
}

func (v *viewer) slotMatches(k int, src core.ImageSource) bool {
	return sameData(src, v.slotSource[k]) || sameData(src, v.slots[k].Get())
}

func (v *viewer) initialBytes(pic picture.Picture) int64 {
	if rasterPicture(pic) {
		r := v.initialRaster(pic)
		return int64(r.w) * int64(r.h) * 8 // RGBA source and nsgo's BGRA copy
	}
	return decodedBytes(pic)
}

// startSlot replaces a hidden slot. Reading metadata stays cheap; the one
// required display decode replaces nsgo's full decode, rather than preceding it.
func (v *viewer) startSlot(k int, pic picture.Picture, src core.ImageSource) {
	v.clearSlot(k)
	v.slotSource[k] = src
	v.slotBytes[k] = v.initialBytes(pic)
	if rasterPicture(pic) {
		request := v.initialRaster(pic)
		var delay time.Duration
		if k == v.nextSlot && !v.next.src.Empty() && pic.Scene3D == nil &&
			max(request.w, request.h) > thumbSize && !animatedPicture(pic) {
			delay = time.Until(v.settleStep)
			// Explorer can rotate its thumbnails. Only borrow pixels when
			// the display and thumbnail agree about orientation.
			if delay > 0 && pic.Orientation == 1 {
				if thumb := v.extras.thumbs[thumbKey(v.cat, v.next.item)]; thumb != nil {
					v.rasters[k].preview = true
					v.slots[k].Set(core.ImageSource{Pixels: thumb})
				}
			}
		}
		v.decodeRaster(k, pic, request, delay)
		if v.rasters[k].preview {
			// Commit the real file identity, so actions still use the original.
			v.commit(v.next, k)
		}
	} else {
		v.slots[k].Set(src)
	}
	v.cacheChanged()
}

// decodeRaster bounds both navigation and zoom work to two decoders. A slot's
// generation protects against a completed Windows call replacing another image.
// Delayed refinements keep the previous pixels visible while zooming/resizing.
func (v *viewer) decodeRaster(k int, pic picture.Picture, request rasterRequest, delay time.Duration) {
	r := &v.rasters[k]
	if r.cancel != nil {
		r.cancel()
	}
	r.seq++
	seq := r.seq
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel, r.request = cancel, request
	r.waiting = delay > 0
	target := v.colorTarget()
	design := v.cfg.Get().DesignPreviews && designpreview.Supports("image."+pic.Format)
	speculative := k != v.front.Get() && (v.next.src.Empty() || k != v.nextSlot)
	v.slotBytes[k] = max(v.slotBytes[k], int64(request.w)*int64(request.h)*8)
	load := func() {
		go func() {
			defer cancel()
			select {
			case v.rasterSlots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-v.rasterSlots }()
			if ctx.Err() != nil {
				return
			}
			var pixels *image.RGBA
			var err error
			decode := func() {
				limit := resolveDisplayBitmapLimit(request.w, request.h)
				decodeW, decodeH := clampBitmapSize(request.w, request.h, limit)
				if animatedPicture(pic) {
					pixels, err = anim.Preview(pic.Data, cacheBytes/2)
					if err == nil {
						pixels = picture.Scale(pixels, decodeW, decodeH)
					}
					return
				}
				to, converted := target(pic.Data)
				// RAW containers may look like TIFF while requiring an explicit
				// full-image codec; do not send them through generic TIFF color decode.
				profileRaster := pic.Format == "jpeg" || pic.Format == "png" || pic.Format == "webp" || pic.Format == "tiff"
				if converted && profileRaster {
					pixels, err = colorprofile.ConvertScaled(pic.Data, to, decodeW, decodeH)
				} else {
					pixels, err = picture.DecodeDisplayProgress(pic, decodeW, decodeH, func(original *image.RGBA) {
						if speculative || !fitsDisplayBitmap(original.Rect.Dx(), original.Rect.Dy(), limit) {
							return
						}
						v.cx.Post(func() {
							if seq != r.seq || k != v.nextSlot || v.next.src.Empty() {
								return
							}
							// Display the real original while this same worker reduces
							// it; do not decode it twice or retain both in the cache.
							v.slots[k].Set(core.ImageSource{Pixels: original})
							v.slotBytes[k] = int64(len(original.Pix)) * 2
							v.ready[k] = true
							v.commit(v.next, k)
						})
					})
				}
				// A valid PSD header can still lack a usable merged composite.
				// Preserve the explicitly enabled upstream preview fallback.
				if err != nil && design && ctx.Err() == nil {
					pixels, err = renderDesign(ctx, pic.Data, max(decodeW, decodeH))
					if err == nil {
						pixels = picture.Scale(pixels, decodeW, decodeH)
					}
				}
			}
			if speculative {
				lowPriority(decode)
			} else {
				decode()
			}
			v.cx.Post(func() {
				// The worker's deferred cancel may run before this post. The
				// generation, not context lifetime, owns the delivered result.
				v.finishRaster(k, seq, pixels, err)
			})
		}()
	}
	if delay > 0 {
		v.cx.AfterFunc(delay, func() {
			if ctx.Err() == nil {
				r.waiting = false
				load()
			}
		})
	} else {
		load()
	}
}

func (v *viewer) finishRaster(k int, seq uint64, pixels *image.RGBA, err error) {
	r := &v.rasters[k]
	if seq != r.seq {
		return
	}
	r.cancel = nil
	preview := r.preview
	r.preview = false
	if err != nil {
		if preview && k == v.front.Get() {
			s := v.img.Get()
			if s.seq != v.loadSeq {
				r.preview = true // discard when the newer selection commits
				return
			}
			s.err = err
			v.commit(s, k)
			return
		}
		if k == v.front.Get() {
			v.flash(locales.LoadFailed(v.cx, v.img.Get().item.Name, err.Error()))
		} else {
			v.loaded(k, err)
		}
		return
	}
	r.request.w, r.request.h = clampBitmapSize(r.request.w, r.request.h, displayBitmapLimit())
	v.slots[k].Set(core.ImageSource{Pixels: pixels})
	v.slotBytes[k] = int64(len(pixels.Pix)) * 2
	v.loaded(k, nil)
	v.trimDecoded()
	// A progressive original may already be front when its smaller result
	// completes. Resume speculation now that this worker has finished.
	if k == v.front.Get() {
		v.warm()
	}
}

// scheduleRaster follows the actual scale, including rotated and resized views.
// The original remains available to clipboard/export and to 100% zoom.
func (v *viewer) scheduleRaster() {
	s := v.img.Get()
	if s.err != nil || !rasterPicture(s.pic) || animatedPicture(s.pic) {
		return
	}
	k := v.front.Get()
	request := v.rasterRequest(s.pic, v.currentScale())
	if v.rasters[k].request == request {
		return
	}
	v.decodeRaster(k, s.pic, request, settleDelay)
}

// Every raster shares display scheduling. Animations prepare a first frame;
// their subsequent playback has a separate cancellable lifetime. SVG is vector.
func rasterPicture(p picture.Picture) bool {
	return p.Format != "svg" && (p.Data != nil || p.Pixels != nil)
}
