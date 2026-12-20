package main

import (
	"context"
	"fmt"
	"image"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/scene3d"
)

// state3D holds interactive 3D viewport state owned by the viewer on the
// engine goroutine. All controls strictly follow docs/ui-design.md grayscale
// lightbox rules (#242424 solid surfaces, #383838 accent fill, neutral borders).
type state3D struct {
	scene        *core.Signal[*scene3d.Scene]
	mode         *core.Signal[scene3d.ViewMode]
	shading      *core.Signal[scene3d.ShadingMode]
	inspectorOn  *core.Signal[bool]
	barHeight    *core.Signal[core.Points]
	hiddenGroups *core.Signal[map[string]bool]
	layerRev     *core.Signal[int]
	camRev       *core.Signal[int]

	camera       scene3d.OrbitCamera
	renderer     *scene3d.Renderer
	renderScene  *scene3d.Scene
	lastPan      core.Point
	panActive    bool
	panShift     bool
	dirty        bool
	gpuUnsupported *core.Signal[bool]

	// F3D interactive worker state (view3d_f3d.go).
	f3dFrame           *core.Signal[*image.RGBA]
	f3dOpts            *core.Signal[scene3d.F3DOptions]
	f3dLoading         *core.Signal[bool]
	f3dErr             *core.Signal[string]
	f3dPlaying         *core.Signal[bool]
	f3dAnimIdx         *core.Signal[int]
	f3dAnimTime        *core.Signal[float64]
	f3dMetaRev         *core.Signal[int]
	f3dClient          scene3d.F3DClient
	f3dSeq             uint64
	f3dBusy            bool
	f3dPendingLoad     *scene3d.Scene
	f3dPendingRender   bool
	f3dPendingCam      scene3d.F3DCameraDelta
	f3dPendingNodes    map[int]bool
	f3dPendingAnimIdx  *int
	f3dPendingAnimTime *float64
	f3dPendingOpts     bool
	f3dPendingHighRes  bool
	f3dSettleTimer     *time.Timer
	f3dIdleTimer       *time.Timer
	f3dAnimTimer       *time.Timer
	f3dAnimTick        time.Time
	f3dCancel          context.CancelFunc
}

func (v *viewer) init3D(cx *core.Scope) {
	s := &v.view3d
	s.scene = core.NewSignalFunc[*scene3d.Scene](cx, nil, never[*scene3d.Scene])
	s.mode = core.NewSignal(cx, scene3d.ViewModeScene)
	s.shading = core.NewSignal(cx, scene3d.ShadingPBR)
	s.inspectorOn = core.NewSignal(cx, false)
	s.barHeight = core.NewSignal(cx, core.Points(46))
	s.hiddenGroups = core.NewSignalFunc(cx, map[string]bool{}, never[map[string]bool])
	s.layerRev = core.NewSignal(cx, 0)
	s.camRev = core.NewSignal(cx, 0)
	s.gpuUnsupported = core.NewSignal(cx, false)
	v.init3DF3D(cx)
}

func (v *viewer) activeScene3D() *scene3d.Scene {
	return v.view3d.scene.Get()
}

func (v *viewer) in3DSceneMode() bool {
	return v.view3d.scene.Get() != nil && v.view3d.mode.Get() == scene3d.ViewModeScene
}

func (v *viewer) in3DGalleryMode() bool {
	return v.view3d.scene.Get() != nil && v.view3d.mode.Get() == scene3d.ViewModeGallery
}

func (v *viewer) commit3D(sc *scene3d.Scene) {
	s := &v.view3d
	s.renderer = nil
	s.renderScene = nil
	s.panActive = false
	if sc == nil {
		v.leaveF3D()
		s.scene.Set(nil)
		s.inspectorOn.Set(false)
		return
	}
	if sc.IsF3D() {
		s.hiddenGroups.Set(map[string]bool{})
		s.mode.Set(scene3d.ViewModeScene)
		s.shading.Set(scene3d.ShadingPBR)
		s.inspectorOn.Set(false)
		s.scene.Set(sc)
		v.enterF3D(sc)
		return
	}
	v.leaveF3D()
	s.camera.FrameBounds(sc.BoundsMin, sc.BoundsMax)
	s.hiddenGroups.Set(map[string]bool{})
	mode := sc.DefaultMode
	if mode == "" {
		mode = scene3d.ViewModeScene
	}
	s.mode.Set(mode)
	s.shading.Set(sc.DefaultShading)
	// Open the inspector automatically only when the file carries Sculpt Layers,
	// multiple Texture Sets, or missing external tex/ references worth surfacing.
	autoInspect := sc.Stats.LayerCount > 0 || sc.Stats.TextureSetCount > 1 || sc.Stats.MissingRefCount > 0
	s.inspectorOn.Set(autoInspect && !v.compactPanels())
	s.dirty = true
	s.scene.Set(sc)
	s.camRev.Update(func(n int) int { return n + 1 })
}

func (v *viewer) reset3DCamera() {
	sc := v.view3d.scene.GetUntracked()
	if sc == nil {
		return
	}
	if sc.IsF3D() {
		v.resetF3DCamera()
		return
	}
	v.view3d.camera.FrameBounds(sc.BoundsMin, sc.BoundsMax)
	v.view3d.dirty = true
	v.view3d.camRev.Update(func(n int) int { return n + 1 })
}

func (v *viewer) zoom3D(in bool) {
	if !v.in3DSceneMode() {
		return
	}
	if sc := v.view3d.scene.GetUntracked(); sc != nil && sc.IsF3D() {
		v.zoomF3D(in)
		return
	}
	if in {
		v.view3d.camera.Zoom(0.84)
	} else {
		v.view3d.camera.Zoom(1.19)
	}
	v.view3d.dirty = true
	v.view3d.camRev.Update(func(n int) int { return n + 1 })
}

func (v *viewer) toggle3DGroup(name string) {
	prev := v.view3d.hiddenGroups.GetUntracked()
	next := make(map[string]bool, len(prev)+1)
	for k, val := range prev {
		next[k] = val
	}
	if next[name] {
		delete(next, name)
	} else {
		next[name] = true
	}
	v.view3d.hiddenGroups.Set(next)
	v.view3d.dirty = true
}

func (v *viewer) set3DLayerIntensity(meshIdx, layerIdx int, intensity float32) {
	sc := v.view3d.scene.GetUntracked()
	if sc == nil || meshIdx < 0 || meshIdx >= len(sc.Meshes) {
		return
	}
	m := &sc.Meshes[meshIdx]
	if layerIdx < 0 || layerIdx >= len(m.Layers) {
		return
	}
	m.Layers[layerIdx].Intensity = intensity
	m.Layers[layerIdx].Enabled = true
	sc.ApplySculptLayers(meshIdx)
	if v.view3d.renderer != nil {
		v.view3d.renderer.UpdateMeshVertices(meshIdx)
	}
	v.view3d.dirty = true
	v.view3d.layerRev.Update(func(n int) int { return n + 1 })
}

// preview3DGalleryMaterial lets clicking a material card in Gallery view
// inspect that material live on a 3D sphere without leaving the file.
func (v *viewer) preview3DGalleryMaterial(item scene3d.GalleryItem) {
	if item.Material == nil {
		return
	}
	mat := *item.Material
	sphere := &scene3d.Scene{
		Kind:           v.view3d.scene.GetUntracked().Kind,
		Format:         v.view3d.scene.GetUntracked().Format,
		Version:        v.view3d.scene.GetUntracked().Version,
		Title:          item.Title,
		Thumbnail:      v.view3d.scene.GetUntracked().Thumbnail,
		MatCap:         v.view3d.scene.GetUntracked().MatCap,
		Meshes:         []scene3d.Mesh{scene3d.MakePreviewSphere(mat.Name, 32, 48, 1.0, 0)},
		Materials:      []scene3d.Material{mat},
		AvailableModes: v.view3d.scene.GetUntracked().AvailableModes,
		DefaultMode:    scene3d.ViewModeScene,
		DefaultShading: scene3d.ShadingPBR,
		Gallery:        v.view3d.scene.GetUntracked().Gallery,
		ExternalRefs:   v.view3d.scene.GetUntracked().ExternalRefs,
	}
	sphere.ComputeBoundsAndStats()
	v.commit3D(sphere)
}

func (v *viewer) show3DMode(mode scene3d.ViewMode) {
	// A material sphere is a temporary view of the file in the gallery.
	if original := v.img.Get().pic.Scene3D; original != nil && original != v.activeScene3D() {
		v.commit3D(original)
	}
	v.view3d.mode.Set(mode)
	v.view3d.dirty = true
}

func (v *viewer) bar3DTop() core.Points {
	if v.cfg.Get().ShowTitleBar {
		return 12
	}
	return 36
}

func (v *viewer) render3DLayer(cx *core.Scope) core.Node {
	cx.SetSubtreeAppearance(core.AppearanceDark)
	return core.View{
		TestID: "viewport-3d-root",
		Style: core.Style{
			Position: core.Absolute,
			Left:     core.Pt(0),
			Right:    core.Pt(0),
			Top:      core.Pt(0),
			Bottom:   core.Pt(0),
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return v.in3DSceneMode() && !v.activeScene3D().IsF3D() },
				Then: v.render3DGPUViewport,
			},
			core.Show{
				When: func() bool { return v.in3DSceneMode() && v.activeScene3D().IsF3D() },
				Then: v.render3DF3DViewport,
			},
			core.Show{
				When: func() bool { return v.in3DGalleryMode() },
				Then: v.render3DGallery,
			},
			v.render3DModeBar(cx),
			core.Show{
				When: func() bool { return v.in3DSceneMode() && v.view3d.inspectorOn.Get() && !v.extras.renaming.Get() },
				Then: v.render3DInspector,
			},
		},
	}
}

func (v *viewer) render3DGPUViewport(cx *core.Scope) core.Node {
	s := &v.view3d
	return core.Dynamic(func(cx *core.Scope) core.Node {
		sc := s.scene.Get()
		if sc == nil {
			return core.Group{}
		}
		var activeDev *gpu.Device
		var renderer *scene3d.Renderer

		ensureRenderer := func(dev *gpu.Device) {
			if dev == nil {
				return
			}
			r, err := scene3d.NewRenderer(cx, dev, sc)
			if err != nil {
				return
			}
			renderer = r
			s.renderer = r
			s.renderScene = sc
			s.dirty = true
		}

		// Render the native Direct3D 11 GPU surface via nsgo/gpu.
		gpuNode := gpu.View(cx, gpu.ViewProps{
			TestID:      "gpu-3d-view",
			DepthFormat: gpu.FormatDepth24Plus,
			Style: core.Style{
				Position: core.Absolute,
				Left:     core.Pt(0),
				Right:    core.Pt(0),
				Top:      core.Pt(0),
				Bottom:   core.Pt(0),
			},
			OnReady: func(dev *gpu.Device) {
				activeDev = dev
				s.gpuUnsupported.Set(false)
				ensureRenderer(dev)
			},
			OnResize: func(int, int) {
				s.dirty = true
			},
			OnDeviceLost: func(gpu.DeviceLostEvent) {
				renderer = nil
				s.renderer = nil
			},
			OnError: func(err gpu.Error) {
				if err.Code == gpu.ErrUnsupported {
					s.gpuUnsupported.Set(true)
				}
			},
			OnFrame: func(_ *gpu.Frame) {
				if activeDev == nil || renderer == nil {
					return
				}
				if !s.dirty {
					return
				}
				s.dirty = false
				renderer.Render(s.camera, s.shading.GetUntracked(), s.hiddenGroups.GetUntracked())
			},
		})

		// Interactive gesture capture layer over the GPU surface (orbit on drag,
		// pan on Shift+drag, zoom on wheel/Ctrl+wheel, right-click menu).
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
					dx := float32(e.Translation.X - s.lastPan.X)
					dy := float32(e.Translation.Y - s.lastPan.Y)
					s.lastPan = e.Translation
					if s.panShift {
						s.camera.Pan(dx, dy)
					} else {
						s.camera.Orbit(dx, dy)
					}
					s.dirty = true
				case core.GestureEnded, core.GestureCancelled:
					s.panActive = false
				}
			},
			OnWheel: func(e core.WheelEvent) {
				if e.Delta.Y == 0 {
					return
				}
				// Plain wheel zooms 3D camera smoothly; use keyboard/side-buttons/bottom bar to step files.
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
			Children: []core.Node{gpuNode, inputOverlay},
		}
	})
}

func (v *viewer) render3DGallery(cx *core.Scope) core.Node {
	cx.SetSubtreeAppearance(core.AppearanceDark)
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "gallery-3d",
		Style: core.Style{
			Position:   core.Absolute,
			Left:       core.Pt(0),
			Right:      core.Pt(0),
			Top:        core.Pt(0),
			Bottom:     core.Pt(0),
			Background: core.RGB(viewportColor),
		},
		StyleFunc: func() core.Style {
			top := v.bar3DTop() + v.view3d.barHeight.Get() + 10
			return core.Style{Padding: core.Edges{Top: top, Right: 24, Bottom: v.bottomOverlayInset() + 16, Left: 24}}
		},
		Children: []core.Node{
			core.Scroll{
				Style: ui.FillRest,
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						sc := v.view3d.scene.Get()
						if sc == nil || len(sc.Gallery) == 0 {
							return core.View{
								Style: core.Style{Padding: core.All(32), AlignItems: core.AlignCenter},
								Children: []core.Node{
									ui.Text(locales.Panel3DNoGallery(cx), textBody, ui.Regular, colors.Muted),
								},
							}
						}
						var cards []core.Node
						for i, item := range sc.Gallery {
							it := item
							card := core.View{
								TestID: fmt.Sprintf("gallery-3d-item-%d", i),
								Role:   core.RoleButton,
								Style: core.Style{
									Width:        core.Pt(188),
									Background:   core.RGB(overlayColor),
									CornerRadius: radiusPanel,
									BorderWidth:  1,
									BorderColor:  core.RGB(overlayBorder),
									Padding:      core.All(12),
									Gap:          8,
								},
								OnPress: func(core.PressEvent) {
									if it.Material != nil {
										v.preview3DGalleryMaterial(it)
									} else if it.Category == "thumbnail" {
										v.show3DMode(scene3d.ViewModeThumbnail)
									}
								},
								Children: []core.Node{
									core.Image{
										Source:     core.ImageSource{Pixels: it.Image},
										ResizeMode: core.Contain,
										Style: core.Style{
											Width:        core.Pt(164),
											Height:       core.Pt(128),
											Background:   core.RGB(viewportColor),
											CornerRadius: radiusControl,
										},
									},
									core.Text{
										Content:  it.Title,
										MaxLines: 1,
										Style:    core.Style{Color: core.RGB(overlayTextColor), FontSize: textBody, FontWeight: ui.Semibold},
									},
									core.Text{
										Content:  it.Subtitle,
										MaxLines: 1,
										Style:    core.Style{Color: core.RGB(overlayMutedColor), FontSize: textSmall},
									},
								},
							}
							cards = append(cards, card)
						}
						return core.View{
							Style: core.Style{
								Direction: core.Row,
								Wrap:      core.Wrap,
								Gap:       16,
							},
							Children: cards,
						}
					}),
				},
			},
		},
	}
}

// render3DModeBar renders the compact top-left floating pill strictly adhering
// to FreeView's neutral grayscale lightbox palette:
// - One-click switch between 3D Scene / Embedded Preview / Asset Gallery
// - Quick shading / channel solo buttons tailored to the active 3D family
// - Toggle button for the 3D Inspector drawer (Layers, Texture Sets, tex/ refs)
func (v *viewer) render3DModeBar(cx *core.Scope) core.Node {
	cx.SetSubtreeAppearance(core.AppearanceDark)
	pillBtn := func(id, label string, active func() bool, onPress func()) core.Node {
		return core.View{
			TestID:    id,
			Role:      core.RoleButton,
			Focusable: func() bool { return true },
			Label:     label,
			OnPress:   func(core.PressEvent) { onPress() },
			StyleFunc: func() core.Style {
				bg := core.RGB(overlayColor)
				border := core.RGB(overlayBorder)
				weight := ui.Regular
				if active() {
					bg = core.RGB(accentFill)
					border = core.RGB(darkFocus)
					weight = ui.Semibold
				}
				return core.Style{
					Height:         core.Pt(32),
					Padding:        core.Symmetric(0, 12),
					CornerRadius:   radiusControl,
					Background:     bg,
					BorderWidth:    1,
					BorderColor:    border,
					JustifyContent: core.JustifyCenter,
					AlignItems:     core.AlignCenter,
					FontWeight:     weight,
				}
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{Color: core.RGB(overlayTextColor), FontSize: textSmall, LineHeight: 20},
				},
			},
		}
	}

	return core.View{
		TestID: "bar-3d",
		OnLayout: func(b core.Bounds) { v.view3d.barHeight.Set(b.Size.Height) },
		StyleFunc: func() core.Style {
			return panelStyle().Merge(core.Style{
				Position:   core.Absolute,
				Left:       core.Pt(16),
				Top:        core.Pt(v.bar3DTop()),
				Padding:    core.All(6),
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Wrap:       core.Wrap,
				Gap:        6,
				MaxWidth:   core.Pt(max(240, v.viewport.Get().Width-32)),
			})
		},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				sc := v.view3d.scene.Get()
				if sc == nil {
					return core.Group{}
				}
				if sc.IsF3D() {
					return v.renderF3DBarControls(cx, sc, pillBtn)
				}
				var btns []core.Node
				btns = append(btns,
					pillBtn("mode-3d-scene", locales.Mode3DScene(cx),
						func() bool { return v.in3DSceneMode() && v.activeScene3D() == v.img.Get().pic.Scene3D },
						func() { v.show3DMode(scene3d.ViewModeScene) }),
					pillBtn("mode-3d-thumb", locales.Mode3DThumbnail(cx),
						func() bool { return v.view3d.mode.Get() == scene3d.ViewModeThumbnail },
						func() { v.show3DMode(scene3d.ViewModeThumbnail) }),
					pillBtn("mode-3d-gallery", locales.Mode3DGallery(cx),
						func() bool { return v.view3d.mode.Get() == scene3d.ViewModeGallery },
						func() { v.show3DMode(scene3d.ViewModeGallery) }),
				)
				if v.view3d.mode.Get() != scene3d.ViewModeScene {
					return core.Group(btns)
				}
				type shadeOpt struct {
					id    string
					label string
					mode  scene3d.ShadingMode
				}
				var opts []shadeOpt
				switch sc.Kind {
				case scene3d.KindZBrush:
					opts = []shadeOpt{
						{"shade-matcap", locales.Shade3DMatCap(cx), scene3d.ShadingMatCap},
						{"shade-polypaint", locales.Shade3DPolypaint(cx), scene3d.ShadingPolypaint},
						{"shade-polygroups", locales.Shade3DPolyGroups(cx), scene3d.ShadingPolyGroups},
						{"shade-pbr", locales.Shade3DPBR(cx), scene3d.ShadingPBR},
					}
				case scene3d.KindSubstance:
					opts = []shadeOpt{
						{"shade-pbr", locales.Shade3DPBR(cx), scene3d.ShadingPBR},
						{"shade-albedo", locales.Shade3DAlbedo(cx), scene3d.ShadingAlbedo},
						{"shade-normal", locales.Shade3DNormal(cx), scene3d.ShadingNormal},
						{"shade-rough", locales.Shade3DRoughness(cx), scene3d.ShadingRoughness},
						{"shade-metal", locales.Shade3DMetallic(cx), scene3d.ShadingMetallic},
						{"shade-height", locales.Shade3DHeight(cx), scene3d.ShadingHeight},
						{"shade-ao", locales.Shade3DAO(cx), scene3d.ShadingAO},
						{"shade-emissive", locales.Shade3DEmissive(cx), scene3d.ShadingEmissive},
					}
				default:
					opts = []shadeOpt{
						{"shade-pbr", locales.Shade3DPBR(cx), scene3d.ShadingPBR},
						{"shade-matcap", locales.Shade3DMatCap(cx), scene3d.ShadingMatCap},
						{"shade-wire", locales.Shade3DWire(cx), scene3d.ShadingWireframe},
					}
				}
				for _, o := range opts {
					opt := o
					btns = append(btns, pillBtn(opt.id, opt.label,
						func() bool { return v.view3d.shading.Get() == opt.mode },
						func() { v.view3d.shading.Set(opt.mode); v.view3d.dirty = true }))
				}
				btns = append(btns,
					pillBtn("btn-3d-reset", locales.Panel3DResetCamera(cx), func() bool { return false }, v.reset3DCamera),
					pillBtn("btn-3d-inspector", locales.Panel3DControls(cx), v.view3d.inspectorOn.Get,
						func() { v.view3d.inspectorOn.Set(!v.view3d.inspectorOn.Get()) }))
				return core.Group(btns)
			}),
		},
	}
}

// render3DInspector displays context-specific controls:
// - Geometry stats (meshes, vertices, triangles, UDIMs, version)
// - ZBrush Sculpt Layers sliders (live vertex deformation)
// - Substance Texture Set / ZBrush SubTool visibility switches
// - Blender embedded camera switcher
// - Cinema 4D tex/ & Blender external file reference audit list
func (v *viewer) render3DInspector(cx *core.Scope) core.Node {
	cx.SetSubtreeAppearance(core.AppearanceDark)
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "inspector-3d",
		StyleFunc: func() core.Style {
			top := v.bar3DTop() + v.view3d.barHeight.Get() + 10
			maxH := max(0, v.viewport.Get().Height-top-v.bottomOverlayInset()-16)
			return panelStyle().Merge(core.Style{
				Position:  core.Absolute,
				Left:      core.Pt(16),
				Top:       core.Pt(top),
				Width:     core.Pt(min(300, max(220, v.viewport.Get().Width-32))),
				MaxHeight: core.Pt(maxH),
				Padding:   core.Symmetric(8, 12),
			})
		},
		Children: []core.Node{
			core.Scroll{
				Style: core.Style{FlexShrink: core.Shrink(1)},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						sc := v.view3d.scene.Get()
						v.view3d.layerRev.Get()
						v.view3d.f3dMetaRev.Get()
						if sc == nil {
							return core.Group{}
						}
						if sc.IsF3D() {
							return v.renderF3DInspectorBody(cx, sc)
						}
						var sections []core.Node
						header := sc.Format
						if sc.Version != "" {
							header = sc.Version
						}
						sections = append(sections,
							ui.Text(header, textTitle, ui.Semibold, colors.Text),
							ui.Text(locales.Panel3DStats(cx, strconv.Itoa(sc.Stats.MeshCount), strconv.Itoa(sc.Stats.VertexCount), strconv.Itoa(sc.Stats.TriangleCount)), textSmall, ui.Regular, colors.Muted),
							ui.Text(locales.Panel3DHint(cx), textSmall, ui.Regular, colors.Muted),
						)

						// 1. ZBrush Sculpt Layers sliders
						var layerNodes []core.Node
						for mi := range sc.Meshes {
							for li := range sc.Meshes[mi].Layers {
								meshIdx, layerIdx := mi, li
								layer := sc.Meshes[mi].Layers[li]
								layerNodes = append(layerNodes, core.View{
									Style: core.Style{Gap: 4},
									Children: []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween},
											Children: []core.Node{
												ui.Text(layer.Name, textSmall, ui.Regular, colors.Text),
												ui.Text(fmt.Sprintf("%.0f%%", layer.Intensity*100), textSmall, ui.Regular, colors.Muted),
											},
										},
										ui.Slider{
											TestID: fmt.Sprintf("sculpt-layer-%d-%d", meshIdx, layerIdx),
											Label:  layer.Name,
											Min:    -1,
											Max:    1,
											Step:   0.05,
											Value:  func() float64 { return float64(sc.Meshes[meshIdx].Layers[layerIdx].Intensity) },
											OnChange: func(val float64) {
												v.set3DLayerIntensity(meshIdx, layerIdx, float32(val))
											},
										},
									},
								})
							}
						}
						if len(layerNodes) > 0 {
							sections = append(sections, hairline(cx), ui.Text(locales.Panel3DLayers(cx), textBody, ui.Semibold, colors.Text))
							sections = append(sections, layerNodes...)
						}

						// 2. Texture Sets / SubTool visibility switches
						if len(sc.TextureSets) > 0 {
							sections = append(sections, hairline(cx), ui.Text(locales.Panel3DTextureSets(cx), textBody, ui.Semibold, colors.Text))
							for i, ts := range sc.TextureSets {
								groupName := ts
								sections = append(sections, core.View{
									Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter, MinHeight: core.Pt(32)},
									Children: []core.Node{
										core.Text{Content: groupName, MaxLines: 1, Style: core.Style{Color: core.RGB(overlayTextColor), FontSize: textSmall, FlexShrink: core.Shrink(1)}},
										ui.Switch{
											TestID:  fmt.Sprintf("toggle-3d-group-%d", i),
											Label:   groupName,
											Checked: func() bool { return !v.view3d.hiddenGroups.Get()[groupName] },
											OnChange: func(bool) { v.toggle3DGroup(groupName) },
										},
									},
								})
							}
						}

						// 3. Blender Scene Cameras
						if len(sc.Cameras) > 0 {
							sections = append(sections, hairline(cx), ui.Text(locales.Panel3DCameras(cx), textBody, ui.Semibold, colors.Text))
							for i, camPreset := range sc.Cameras {
								preset := camPreset
								sections = append(sections, ui.Button{
									TestID:    fmt.Sprintf("camera-3d-%d", i),
									Text:      preset.Name,
									Variant:   ui.ButtonOutline,
									Style:     core.Style{Height: core.Pt(32), CornerRadius: radiusControl},
									TextStyle: core.Style{FontSize: textSmall},
									OnPress: func() {
										v.view3d.camera.ApplyPreset(preset)
										v.view3d.dirty = true
									},
								})
							}
						}

						// 4. External Texture / Library Reference Audit (C4D tex/ & Blender)
						if len(sc.ExternalRefs) > 0 {
							sections = append(sections, hairline(cx), ui.Text(locales.Panel3DExternalRefs(cx), textBody, ui.Semibold, colors.Text))
							for _, ref := range sc.ExternalRefs {
								status := locales.Panel3DRefMissing(cx)
								if ref.Packed {
									status = locales.Panel3DRefPacked(cx)
								} else if ref.Exists {
									status = locales.Panel3DRefOk(cx)
								}
								sections = append(sections, core.View{
									Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, Gap: 8},
									Children: []core.Node{
										core.Text{Content: strings.TrimSpace(ref.Path), MaxLines: 1, Style: core.Style{Color: core.RGB(overlayTextColor), FontSize: textSmall, FlexShrink: core.Shrink(1)}},
										core.Text{Content: status, Style: core.Style{Color: core.RGB(overlayMutedColor), FontSize: textSmall, FlexShrink: core.NoShrink}},
									},
								})
							}
						}

						return core.View{Style: core.Style{Gap: 8}, Children: sections}
					}),
				},
			},
		},
	}
}
