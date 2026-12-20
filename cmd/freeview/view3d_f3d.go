package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/scene3d"
)

const (
	f3dIdleShutdown  = 30 * time.Second
	f3dSettleDelay   = 120 * time.Millisecond
	f3dAnimInterval  = 33 * time.Millisecond
	f3dLoadTimeout   = 60 * time.Second
	f3dRenderTimeout = 15 * time.Second
)

// openF3DClient creates the F3D rendering session; tests may replace it when
// running in environments without the bundled native F3D runtime.
var openF3DClient = func() scene3d.F3DClient {
	return scene3d.NewF3DSession("")
}

func (v *viewer) init3DF3D(cx *core.Scope) {
	s := &v.view3d
	s.f3dFrame = core.NewSignalFunc[*image.RGBA](cx, nil, never[*image.RGBA])
	s.f3dOpts = core.NewSignal(cx, scene3d.DefaultF3DOptions(""))
	s.f3dLoading = core.NewSignal(cx, false)
	s.f3dErr = core.NewSignal(cx, "")
	s.f3dPlaying = core.NewSignal(cx, false)
	s.f3dAnimIdx = core.NewSignal(cx, 0)
	s.f3dAnimTime = core.NewSignal(cx, 0.0)
	s.f3dMetaRev = core.NewSignal(cx, 0)

	var lastSize core.Size
	cx.Effect(func() {
		sz := v.viewport.Get()
		sc := s.scene.Get()
		if sc == nil || !sc.IsF3D() || sz.Width <= 0 || sz.Height <= 0 {
			lastSize = sz
			return
		}
		if sz != lastSize {
			lastSize = sz
			v.scheduleF3DSettle()
		}
	})
	cx.Cleanup(v.closeF3DNow)
}

func (v *viewer) enterF3D(sc *scene3d.Scene) {
	s := &v.view3d
	v.stopF3DTimers()
	if s.f3dCancel != nil {
		s.f3dCancel()
		s.f3dCancel = nil
	}
	s.f3dSeq++
	s.f3dPendingLoad = sc
	s.f3dPendingRender = false
	s.f3dPendingCam = scene3d.F3DCameraDelta{}
	s.f3dPendingNodes = nil
	s.f3dPendingAnimIdx = nil
	s.f3dPendingAnimTime = nil
	s.f3dPendingOpts = false
	s.f3dPendingHighRes = true

	opts := scene3d.DefaultF3DOptions(sc.F3DPath)
	s.f3dOpts.Set(opts)
	s.f3dFrame.Set(nil)
	s.f3dErr.Set("")
	s.f3dLoading.Set(true)
	s.f3dPlaying.Set(false)
	s.f3dAnimIdx.Set(0)
	s.f3dAnimTime.Set(0)
	s.f3dMetaRev.Update(func(n int) int { return n + 1 })
	v.flushF3D()
}

func (v *viewer) leaveF3D() {
	s := &v.view3d
	v.stopF3DTimers()
	if s.f3dCancel != nil {
		s.f3dCancel()
		s.f3dCancel = nil
	}
	s.f3dSeq++
	s.f3dPendingLoad = nil
	s.f3dPendingRender = false
	s.f3dPendingCam = scene3d.F3DCameraDelta{}
	s.f3dPendingNodes = nil
	s.f3dPendingAnimIdx = nil
	s.f3dPendingAnimTime = nil
	s.f3dPendingOpts = false
	s.f3dFrame.Set(nil)
	s.f3dErr.Set("")
	s.f3dLoading.Set(false)
	s.f3dPlaying.Set(false)
	if s.f3dClient != nil {
		seq := s.f3dSeq
		s.f3dIdleTimer = time.AfterFunc(f3dIdleShutdown, func() {
			v.cx.Post(func() {
				if s.f3dSeq == seq && (s.scene.GetUntracked() == nil || !s.scene.GetUntracked().IsF3D()) {
					v.closeF3DClient()
				}
			})
		})
	}
}

func (v *viewer) stopF3DTimers() {
	s := &v.view3d
	if s.f3dSettleTimer != nil {
		s.f3dSettleTimer.Stop()
		s.f3dSettleTimer = nil
	}
	if s.f3dIdleTimer != nil {
		s.f3dIdleTimer.Stop()
		s.f3dIdleTimer = nil
	}
	if s.f3dAnimTimer != nil {
		s.f3dAnimTimer.Stop()
		s.f3dAnimTimer = nil
	}
}

func (v *viewer) closeF3DClient() {
	s := &v.view3d
	client := s.f3dClient
	s.f3dClient = nil
	if client != nil {
		go func() { _ = client.Close() }()
	}
}

func (v *viewer) closeF3DNow() {
	s := &v.view3d
	v.stopF3DTimers()
	if s.f3dCancel != nil {
		s.f3dCancel()
		s.f3dCancel = nil
	}
	s.f3dSeq++
	if client := s.f3dClient; client != nil {
		s.f3dClient = nil
		_ = client.Close()
	}
}

func (v *viewer) f3dTargetSize(highRes bool) (int, int) {
	vp := v.viewport.GetUntracked()
	w := float64(vp.Width)
	h := float64(vp.Height)
	if w < 120 || h < 120 {
		w, h = 960, 640
	}
	if highRes {
		ratio := v.ratio()
		if ratio < 1 {
			ratio = 1
		}
		w *= ratio
		h *= ratio
		if maxDim := math.Max(w, h); maxDim > 2560 {
			scale := 2560.0 / maxDim
			w *= scale
			h *= scale
		}
	} else {
		// Interactive drag stays crisp while bounding per-frame pixel bandwidth.
		if maxDim := math.Max(w, h); maxDim > 1280 {
			scale := 1280.0 / maxDim
			w *= scale
			h *= scale
		}
	}
	return max(64, int(math.Round(w))), max(64, int(math.Round(h)))
}

func (v *viewer) scheduleF3DSettle() {
	s := &v.view3d
	if s.f3dSettleTimer != nil {
		s.f3dSettleTimer.Stop()
	}
	seq := s.f3dSeq
	s.f3dSettleTimer = time.AfterFunc(f3dSettleDelay, func() {
		v.cx.Post(func() {
			if s.f3dSeq != seq || !v.in3DSceneMode() || !v.activeScene3D().IsF3D() {
				return
			}
			s.f3dPendingHighRes = true
			s.f3dPendingRender = true
			v.flushF3D()
		})
	})
}

func (v *viewer) resetF3DCamera() {
	s := &v.view3d
	s.f3dPendingCam = scene3d.F3DCameraDelta{Reset: true}
	s.f3dPendingHighRes = true
	s.f3dPendingRender = true
	v.flushF3D()
}

func (v *viewer) zoomF3D(in bool) {
	s := &v.view3d
	factor := 0.85
	if in {
		factor = 1.18
	}
	if s.f3dPendingCam.Dolly == 0 {
		s.f3dPendingCam.Dolly = factor
	} else {
		s.f3dPendingCam.Dolly *= factor
	}
	s.f3dPendingRender = true
	v.flushF3D()
	v.scheduleF3DSettle()
}

func (v *viewer) updateF3DOptions(mutate func(*scene3d.F3DOptions)) {
	s := &v.view3d
	opts := s.f3dOpts.GetUntracked()
	mutate(&opts)
	s.f3dOpts.Set(opts)
	s.f3dPendingOpts = true
	s.f3dPendingHighRes = true
	s.f3dPendingRender = true
	v.flushF3D()
}

func (v *viewer) toggleF3DNode(nodeID int) {
	s := &v.view3d
	sc := s.scene.GetUntracked()
	if sc == nil || !sc.IsF3D() {
		return
	}
	var nextVisible bool
	found := false
	for i := range sc.F3DNodes {
		if sc.F3DNodes[i].ID == nodeID {
			sc.F3DNodes[i].Visible = !sc.F3DNodes[i].Visible
			nextVisible = sc.F3DNodes[i].Visible
			found = true
			break
		}
	}
	if !found {
		return
	}
	if s.f3dPendingNodes == nil {
		s.f3dPendingNodes = map[int]bool{}
	}
	s.f3dPendingNodes[nodeID] = nextVisible
	s.f3dPendingHighRes = true
	s.f3dPendingRender = true
	s.f3dMetaRev.Update(func(n int) int { return n + 1 })
	v.flushF3D()
}

func (v *viewer) selectF3DAnimation(idx int) {
	s := &v.view3d
	sc := s.scene.GetUntracked()
	if sc == nil || !sc.IsF3D() || idx < 0 || idx >= len(sc.F3DAnimations) {
		return
	}
	s.f3dAnimIdx.Set(idx)
	s.f3dAnimTime.Set(sc.F3DAnimRange[0])
	chosen := idx
	tStart := sc.F3DAnimRange[0]
	s.f3dPendingAnimIdx = &chosen
	s.f3dPendingAnimTime = &tStart
	s.f3dPendingHighRes = true
	s.f3dPendingRender = true
	v.flushF3D()
}

func (v *viewer) scrubF3DAnimation(tVal float64) {
	s := &v.view3d
	s.f3dAnimTime.Set(tVal)
	tv := tVal
	s.f3dPendingAnimTime = &tv
	s.f3dPendingRender = true
	v.flushF3D()
}

func (v *viewer) toggleF3DPlayback() {
	s := &v.view3d
	sc := s.scene.GetUntracked()
	if sc == nil || !sc.IsF3D() || len(sc.F3DAnimations) == 0 || sc.F3DAnimRange[1] <= sc.F3DAnimRange[0] {
		return
	}
	playing := !s.f3dPlaying.GetUntracked()
	s.f3dPlaying.Set(playing)
	if playing {
		s.f3dAnimTick = time.Now()
		v.scheduleF3DAnimTick()
	} else if s.f3dAnimTimer != nil {
		s.f3dAnimTimer.Stop()
		s.f3dAnimTimer = nil
		v.scheduleF3DSettle()
	}
}

func (v *viewer) scheduleF3DAnimTick() {
	s := &v.view3d
	if s.f3dAnimTimer != nil {
		s.f3dAnimTimer.Stop()
	}
	seq := s.f3dSeq
	s.f3dAnimTimer = time.AfterFunc(f3dAnimInterval, func() {
		v.cx.Post(func() {
			if s.f3dSeq != seq || !s.f3dPlaying.GetUntracked() {
				return
			}
			sc := s.scene.GetUntracked()
			if sc == nil || !sc.IsF3D() || sc.F3DAnimRange[1] <= sc.F3DAnimRange[0] {
				s.f3dPlaying.Set(false)
				return
			}
			now := time.Now()
			dt := now.Sub(s.f3dAnimTick).Seconds()
			if dt < 0 || dt > 0.25 {
				dt = f3dAnimInterval.Seconds()
			}
			s.f3dAnimTick = now
			minT, maxT := sc.F3DAnimRange[0], sc.F3DAnimRange[1]
			next := s.f3dAnimTime.GetUntracked() + dt
			if next > maxT {
				next = minT + math.Mod(next-minT, maxT-minT)
			}
			s.f3dAnimTime.Set(next)
			tv := next
			s.f3dPendingAnimTime = &tv
			s.f3dPendingHighRes = false
			s.f3dPendingRender = true
			v.flushF3D()
			v.scheduleF3DAnimTick()
		})
	})
}

func (v *viewer) flushF3D() {
	s := &v.view3d
	if s.f3dBusy {
		return
	}
	if s.f3dPendingLoad == nil && !s.f3dPendingRender {
		return
	}
	if s.f3dClient == nil {
		s.f3dClient = openF3DClient()
	}
	client := s.f3dClient
	seq := s.f3dSeq

	if sc := s.f3dPendingLoad; sc != nil {
		s.f3dPendingLoad = nil
		s.f3dPendingRender = false
		s.f3dPendingHighRes = false
		s.f3dBusy = true
		w, h := v.f3dTargetSize(true)
		opts := s.f3dOpts.GetUntracked()
		ctx, cancel := context.WithTimeout(context.Background(), f3dLoadTimeout)
		s.f3dCancel = cancel

		go func() {
			frame, err := client.Load(ctx, sc.F3DPath, sc.F3DData, w, h, &opts)
			cancel()
			v.cx.Post(func() {
				s.f3dBusy = false
				if seq != s.f3dSeq {
					v.flushF3D()
					return
				}
				s.f3dLoading.Set(false)
				if err != nil {
					if errors.Is(err, scene3d.ErrF3DMissing) {
						s.f3dErr.Set(locales.F3dEngineMissing(v.cx))
					} else {
						s.f3dErr.Set(err.Error())
					}
				} else {
					s.f3dErr.Set("")
					if frame.Summary != nil {
						applyF3DSummary(sc, frame.Summary)
						if len(sc.F3DAnimations) > 0 {
							s.f3dAnimTime.Set(sc.F3DAnimRange[0])
						}
					}
					if frame.Image != nil {
						sc.Thumbnail = frame.Image
						s.f3dFrame.Set(frame.Image)
					}
					s.f3dMetaRev.Update(func(n int) int { return n + 1 })
				}
				v.flushF3D()
			})
		}()
		return
	}

	if s.f3dPendingRender {
		s.f3dPendingRender = false
		highRes := s.f3dPendingHighRes && !s.panActive && !s.f3dPlaying.GetUntracked()
		s.f3dPendingHighRes = false
		w, h := v.f3dTargetSize(highRes)
		req := scene3d.F3DRenderRequest{
			Width:  w,
			Height: h,
		}
		if s.f3dPendingOpts {
			opts := s.f3dOpts.GetUntracked()
			req.Options = &opts
			s.f3dPendingOpts = false
		}
		if s.f3dPendingCam != (scene3d.F3DCameraDelta{}) {
			cam := s.f3dPendingCam
			req.Camera = &cam
			s.f3dPendingCam = scene3d.F3DCameraDelta{}
		}
		if len(s.f3dPendingNodes) > 0 {
			req.NodeVisibility = s.f3dPendingNodes
			s.f3dPendingNodes = nil
		}
		if s.f3dPendingAnimIdx != nil {
			req.AnimIndex = s.f3dPendingAnimIdx
			s.f3dPendingAnimIdx = nil
		}
		if s.f3dPendingAnimTime != nil {
			req.AnimTime = s.f3dPendingAnimTime
			s.f3dPendingAnimTime = nil
		}
		s.f3dBusy = true
		ctx, cancel := context.WithTimeout(context.Background(), f3dRenderTimeout)
		s.f3dCancel = cancel

		go func() {
			frame, err := client.Render(ctx, req)
			cancel()
			v.cx.Post(func() {
				s.f3dBusy = false
				if seq != s.f3dSeq {
					v.flushF3D()
					return
				}
				if err == nil {
					if frame.Summary != nil {
						if sc := s.scene.GetUntracked(); sc != nil && sc.IsF3D() {
							applyF3DSummary(sc, frame.Summary)
							s.f3dMetaRev.Update(func(n int) int { return n + 1 })
						}
					}
					if frame.Image != nil {
						s.f3dFrame.Set(frame.Image)
					}
				}
				v.flushF3D()
			})
		}()
	}
}

func applyF3DSummary(sc *scene3d.Scene, sum *scene3d.F3DSceneSummary) {
	sc.F3DBackend = sum.Backend
	sc.F3DNodes = sum.Nodes
	sc.F3DAnimations = sum.Animations
	sc.F3DAnimRange = sum.AnimRange
	sc.Stats.MeshCount = sum.Actors
	sc.Stats.VertexCount = int(sum.Points)
	sc.Stats.TriangleCount = int(sum.Cells)
	label := scene3d.F3DFormatLabel(sc.F3DPath)
	if sum.Backend != "" {
		sc.Version = fmt.Sprintf("%s · F3D %s (%s)", label, sum.Version, sum.Backend)
	} else {
		sc.Version = fmt.Sprintf("%s · F3D %s", label, sum.Version)
	}
}

func (v *viewer) render3DF3DViewport(cx *core.Scope) core.Node {
	s := &v.view3d
	frameView := core.Image{
		TestID:     "f3d-3d-view",
		ResizeMode: core.Contain,
		SourceFunc: func() core.ImageSource {
			if img := s.f3dFrame.Get(); img != nil {
				return core.ImageSource{Pixels: img}
			}
			return core.ImageSource{}
		},
		Style: core.Style{
			Position:   core.Absolute,
			Left:       core.Pt(0),
			Right:      core.Pt(0),
			Top:        core.Pt(0),
			Bottom:     core.Pt(0),
			Background: core.RGB(viewportColor),
		},
	}

	statusOverlay := core.Show{
		When: func() bool {
			return (s.f3dLoading.Get() && s.f3dFrame.Get() == nil) || s.f3dErr.Get() != ""
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "f3d-status",
				Style: core.Style{
					Position:       core.Absolute,
					Left:           core.Pt(0),
					Right:          core.Pt(0),
					Top:            core.Pt(0),
					Bottom:         core.Pt(0),
					Padding:        core.All(32),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					PointerEvents:  core.PointerEventsNone,
				},
				Children: []core.Node{
					core.Text{
						TestID: "f3d-status-text",
						Style:  overlayStyle().Merge(core.Style{MaxWidth: core.Pct(100)}),
						ContentFunc: func() string {
							if msg := s.f3dErr.Get(); msg != "" {
								return msg
							}
							return locales.F3dLoading(cx)
						},
					},
				},
			}
		},
	}

	inputOverlay := core.View{
		TestID: "viewport-3d-input",
		Style: core.Style{
			Position: core.Absolute,
			Left:     core.Pt(0),
			Right:    core.Pt(0),
			Top:      core.Pt(0),
			Bottom:   core.Pt(0),
			Cursor:   core.CursorGrab,
		},
		OnPressDown: func(e core.PressEvent) {
			s.panShift = e.Modifiers.Shift
		},
		OnMouseMove: func(e core.MouseEvent) {
			s.panShift = e.Modifiers.Shift
		},
		OnPan: func(e core.PanEvent) {
			switch e.Phase {
			case core.GestureBegan:
				s.lastPan = e.Translation
				s.panActive = true
			case core.GestureChanged:
				if !s.panActive {
					return
				}
				dx := float64(e.Translation.X - s.lastPan.X)
				dy := float64(e.Translation.Y - s.lastPan.Y)
				s.lastPan = e.Translation
				if s.panShift {
					s.f3dPendingCam.PanRight -= dx
					s.f3dPendingCam.PanUp += dy
				} else {
					s.f3dPendingCam.AzimuthDeg -= dx * 0.45
					s.f3dPendingCam.ElevationDeg += dy * 0.35
				}
				s.f3dPendingRender = true
				v.flushF3D()
			case core.GestureEnded, core.GestureCancelled:
				s.panActive = false
				v.scheduleF3DSettle()
			}
		},
		OnWheel: func(e core.WheelEvent) {
			if e.Delta.Y == 0 {
				return
			}
			v.zoom3D(e.Delta.Y > 0)
		},
		OnPress: func(e core.PressEvent) {
			if e.Clicks == 2 {
				v.reset3DCamera()
			}
		},
		OnContextMenu: func(e core.ContextMenuEvent) {
			v.pointer = e.Position
			v.menuAt.Set(e.Position)
			v.menuOpen.Set(true)
		},
	}

	return core.View{
		Style: core.Style{
			Position: core.Absolute,
			Left:     core.Pt(0),
			Right:    core.Pt(0),
			Top:      core.Pt(0),
			Bottom:   core.Pt(0),
		},
		Children: []core.Node{frameView, statusOverlay, inputOverlay},
	}
}

func (v *viewer) renderF3DBarControls(
	cx *core.Scope,
	sc *scene3d.Scene,
	pillBtn func(id, label string, active func() bool, onPress func()) core.Node,
) core.Node {
	s := &v.view3d
	s.f3dMetaRev.Get()
	btns := []core.Node{
		pillBtn("btn-f3d-edges", locales.F3dEdges(cx),
			func() bool { return s.f3dOpts.Get().ShowEdges },
			func() { v.updateF3DOptions(func(o *scene3d.F3DOptions) { o.ShowEdges = !o.ShowEdges }) }),
		pillBtn("btn-f3d-grid", locales.F3dGrid(cx),
			func() bool { return s.f3dOpts.Get().Grid },
			func() { v.updateF3DOptions(func(o *scene3d.F3DOptions) { o.Grid = !o.Grid }) }),
		pillBtn("btn-f3d-axis", locales.F3dAxis(cx),
			func() bool { return s.f3dOpts.Get().Axis },
			func() { v.updateF3DOptions(func(o *scene3d.F3DOptions) { o.Axis = !o.Axis }) }),
		pillBtn("btn-f3d-ao", locales.F3dAO(cx),
			func() bool { return s.f3dOpts.Get().AmbientOcclusion },
			func() { v.updateF3DOptions(func(o *scene3d.F3DOptions) { o.AmbientOcclusion = !o.AmbientOcclusion }) }),
		pillBtn("btn-f3d-ortho", locales.F3dOrtho(cx),
			func() bool { return s.f3dOpts.Get().Orthographic },
			func() { v.updateF3DOptions(func(o *scene3d.F3DOptions) { o.Orthographic = !o.Orthographic }) }),
	}
	if len(sc.F3DAnimations) > 0 && sc.F3DAnimRange[1] > sc.F3DAnimRange[0] {
		btns = append(btns, core.Dynamic(func(cx *core.Scope) core.Node {
			label := locales.F3dPlay(cx)
			if s.f3dPlaying.Get() {
				label = locales.F3dPause(cx)
			}
			return pillBtn("btn-f3d-play", label, s.f3dPlaying.Get, v.toggleF3DPlayback)
		}))
	}
	btns = append(btns,
		pillBtn("btn-3d-reset", locales.Panel3DResetCamera(cx), func() bool { return false }, v.reset3DCamera),
		pillBtn("btn-3d-inspector", locales.Panel3DControls(cx), s.inspectorOn.Get,
			func() { s.inspectorOn.Set(!s.inspectorOn.Get()) }),
	)
	return core.Group(btns)
}

func (v *viewer) renderF3DInspectorBody(cx *core.Scope, sc *scene3d.Scene) core.Node {
	s := &v.view3d
	colors := ui.ColorsOf(cx)
	header := sc.Version
	if header == "" {
		header = scene3d.F3DFormatLabel(sc.F3DPath) + " · F3D " + scene3d.F3DComponents.Version
	}
	sections := []core.Node{
		ui.Text(header, textTitle, ui.Semibold, colors.Text),
		ui.Text(locales.F3dStats(cx, strconv.Itoa(sc.Stats.MeshCount), strconv.Itoa(sc.Stats.VertexCount), strconv.Itoa(sc.Stats.TriangleCount)), textSmall, ui.Regular, colors.Muted),
		ui.Text(locales.Panel3DHint(cx), textSmall, ui.Regular, colors.Muted),
	}

	// 1. Animations (glTF/GLB, FBX, USD, COLLADA, Alembic, MDL, etc.)
	if len(sc.F3DAnimations) > 0 && sc.F3DAnimRange[1] > sc.F3DAnimRange[0] {
		sections = append(sections, hairline(cx), ui.Text(locales.F3dAnimations(cx), textBody, ui.Semibold, colors.Text))
		minT, maxT := sc.F3DAnimRange[0], sc.F3DAnimRange[1]
		sections = append(sections, core.View{
			Style: core.Style{Gap: 6},
			Children: []core.Node{
				ui.Slider{
					TestID: "slider-f3d-anim",
					Min:    minT,
					Max:    maxT,
					Value:  s.f3dAnimTime.Get,
					OnChange: func(val float64) {
						if s.f3dPlaying.GetUntracked() {
							v.toggleF3DPlayback()
						}
						v.scrubF3DAnimation(val)
					},
				},
			},
		})
		if len(sc.F3DAnimations) > 1 {
			for idx, name := range sc.F3DAnimations {
				animIdx := idx
				label := strings.TrimSpace(name)
				if label == "" {
					label = fmt.Sprintf("Animation %d", idx+1)
				}
				sections = append(sections, ui.Button{
					TestID:    fmt.Sprintf("anim-f3d-%d", idx),
					Text:      label,
					Variant:   ui.ButtonOutline,
					Style:     core.Style{Height: core.Pt(30), CornerRadius: radiusControl},
					TextStyle: core.Style{FontSize: textSmall},
					OnPress:   func() { v.selectF3DAnimation(animIdx) },
				})
			}
		}
	}

	// 2. Display & lighting options
	sections = append(sections, hairline(cx), ui.Text(locales.F3dDisplay(cx), textBody, ui.Semibold, colors.Text))
	switchRow := func(id, label string, checked func() bool, onChange func(bool)) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter, MinHeight: core.Pt(32)},
			Children: []core.Node{
				core.Text{Content: label, MaxLines: 1, Style: core.Style{Color: core.RGB(overlayTextColor), FontSize: textSmall, FlexShrink: core.Shrink(1)}},
				ui.Switch{TestID: id, Label: label, Checked: checked, OnChange: onChange},
			},
		}
	}
	sections = append(sections,
		switchRow("toggle-f3d-tonemap", locales.F3dToneMapping(cx),
			func() bool { return s.f3dOpts.Get().ToneMapping },
			func(on bool) { v.updateF3DOptions(func(o *scene3d.F3DOptions) { o.ToneMapping = on }) }),
		switchRow("toggle-f3d-unlit", locales.F3dUnlit(cx),
			func() bool { return s.f3dOpts.Get().Unlit },
			func(on bool) { v.updateF3DOptions(func(o *scene3d.F3DOptions) { o.Unlit = on }) }),
		switchRow("toggle-f3d-backface", locales.F3dBackfaceHidden(cx),
			func() bool { return s.f3dOpts.Get().BackfaceHidden },
			func(on bool) { v.updateF3DOptions(func(o *scene3d.F3DOptions) { o.BackfaceHidden = on }) }),
	)

	// Up axis quick selector (+Y / +Z / -Y / -Z)
	var upBtns []core.Node
	for _, axis := range []string{"+Y", "+Z", "-Y", "-Z"} {
		dir := axis
		upBtns = append(upBtns, core.View{
			TestID:    "btn-f3d-up-" + strings.ReplaceAll(strings.ReplaceAll(dir, "+", "pos"), "-", "neg"),
			Role:      core.RoleButton,
			Focusable: func() bool { return true },
			Label:     dir,
			OnPress:   func(core.PressEvent) { v.updateF3DOptions(func(o *scene3d.F3DOptions) { o.UpDirection = dir }) },
			StyleFunc: func() core.Style {
				bg := core.RGB(overlayColor)
				border := core.RGB(overlayBorder)
				if s.f3dOpts.Get().UpDirection == dir {
					bg = core.RGB(accentFill)
					border = core.RGB(darkFocus)
				}
				return core.Style{
					Height:         core.Pt(28),
					Padding:        core.Symmetric(0, 10),
					CornerRadius:   radiusControl,
					Background:     bg,
					BorderWidth:    1,
					BorderColor:    border,
					JustifyContent: core.JustifyCenter,
					AlignItems:     core.AlignCenter,
				}
			},
			Children: []core.Node{
				core.Text{Content: dir, Style: core.Style{Color: core.RGB(overlayTextColor), FontSize: textSmall}},
			},
		})
	}
	sections = append(sections, core.View{
		Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter, MinHeight: core.Pt(32), Gap: 8},
		Children: []core.Node{
			core.Text{Content: locales.F3dUpAxis(cx), Style: core.Style{Color: core.RGB(overlayTextColor), FontSize: textSmall}},
			core.View{Style: core.Style{Direction: core.Row, Gap: 4}, Children: upBtns},
		},
	})

	// 3. Scene Hierarchy visibility toggles
	if len(sc.F3DNodes) > 0 {
		sections = append(sections, hairline(cx), ui.Text(locales.F3dHierarchy(cx), textBody, ui.Semibold, colors.Text))
		limit := min(len(sc.F3DNodes), 80)
		for i := range limit {
			node := sc.F3DNodes[i]
			nodeID := node.ID
			visible := node.Visible
			label := strings.TrimSpace(node.Label)
			if label == "" {
				label = fmt.Sprintf("Node %d", node.ID)
			}
			indent := core.Points(min(node.Level, 4) * 10)
			sections = append(sections, core.View{
				Style: core.Style{
					Direction:      core.Row,
					JustifyContent: core.JustifySpaceBetween,
					AlignItems:     core.AlignCenter,
					MinHeight:      core.Pt(30),
					Padding:        core.Edges{Left: indent},
				},
				Children: []core.Node{
					core.Text{Content: label, MaxLines: 1, Style: core.Style{Color: core.RGB(overlayTextColor), FontSize: textSmall, FlexShrink: core.Shrink(1)}},
					ui.Switch{
						TestID:   fmt.Sprintf("toggle-f3d-node-%d", nodeID),
						Label:    label,
						Checked:  func() bool { return visible },
						OnChange: func(bool) { v.toggleF3DNode(nodeID) },
					},
				},
			})
		}
	}

	return core.View{Style: core.Style{Gap: 8}, Children: sections}
}
