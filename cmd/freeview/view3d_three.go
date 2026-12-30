package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/scene3d"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

// threeRuntimeAvailable checks whether the bundled Three.js runtime exists.
// Tests may replace this hook to verify behavior without extracting assets.
var threeRuntimeAvailable = scene3d.ThreeAvailable

type threeInboundMessage struct {
	Type                string                   `json:"type"`
	Token               uint64                   `json:"token"`
	MeshCount           int                      `json:"meshCount"`
	VertexCount         int                      `json:"vertexCount"`
	TriangleCount       int                      `json:"triangleCount"`
	MaterialCount       int                      `json:"materialCount"`
	Renderer            string                   `json:"renderer"`
	RayTracingAvailable bool                     `json:"rayTracingAvailable"`
	Stage               string                   `json:"stage"`
	Samples             int                      `json:"samples"`
	MaxSamples          int                      `json:"maxSamples"`
	EnvRotation         float64                  `json:"envRotation"`
	Nodes               []scene3d.ThreeNode      `json:"nodes"`
	Animations          []scene3d.ThreeAnimation `json:"animations"`
	Time                float64                  `json:"time"`
	Message             string                   `json:"message"`
	Data                string                   `json:"data"`
	Active              bool                     `json:"active"`
	X                   float64                  `json:"x"`
	Y                   float64                  `json:"y"`
	Button              int                      `json:"button"`
	Key                 string                   `json:"key"`
	Code                string                   `json:"code"`
	Ctrl                bool                     `json:"ctrl"`
	Shift               bool                     `json:"shift"`
	Alt                 bool                     `json:"alt"`
	Repeat              bool                     `json:"repeat"`
}

type threePendingLoad struct {
	token    uint64
	url      string
	fileName string
	options  scene3d.ThreeOptions
}

func (v *viewer) init3DThree(cx *core.Scope) {
	s := &v.view3d
	s.threeOpts = core.NewSignal(cx, scene3d.DefaultThreeOptions(""))
	s.threeLoading = core.NewSignal(cx, false)
	s.threeErr = core.NewSignal(cx, "")
	s.threePlaying = core.NewSignal(cx, false)
	s.threeAnimIdx = core.NewSignal(cx, 0)
	s.threeAnimTime = core.NewSignal(cx, 0.0)
	s.threeMetaRev = core.NewSignal(cx, 0)
	s.threeRayAvail = core.NewSignal(cx, false)
	s.threeRayStatus = core.NewSignal(cx, "")
	s.threeAssets = scene3d.NewThreeAssetStore("")
	_ = cx.ServeSchemeRequest(scene3d.ThreeScheme, s.threeAssets.Serve)
	cx.Cleanup(v.closeThreeNow)
}

func (v *viewer) enterThree(sc *scene3d.Scene) {
	s := &v.view3d
	opts := scene3d.DefaultThreeOptions(sc.ThreePath)
	s.threeOpts.Set(opts)
	s.threeErr.Set("")
	s.threePlaying.Set(false)
	s.threeAnimIdx.Set(0)
	s.threeAnimTime.Set(0)
	s.threeRayStatus.Set("")
	s.threePendingLoad = nil

	if !threeRuntimeAvailable() {
		s.threeToken = 0
		s.threeLoading.Set(false)
		s.threeErr.Set(locales.ThreeEngineMissing(v.cx))
		s.threeMetaRev.Update(func(n int) int { return n + 1 })
		return
	}

	token, modelURL := s.threeAssets.Register(sc)
	s.threeToken = token
	s.threeLoading.Set(true)
	s.threeMetaRev.Update(func(n int) int { return n + 1 })

	pending := &threePendingLoad{
		token:    token,
		url:      modelURL,
		fileName: sc.Title,
		options:  opts,
	}
	if s.threeReady {
		v.sendThreeLoad(pending)
	} else {
		s.threePendingLoad = pending
	}
}

func (v *viewer) leaveThree() {
	s := &v.view3d
	v.viewportDrag = false
	s.threeToken = 0
	s.threeReady = false
	s.threePendingLoad = nil
	s.threeLoading.Set(false)
	s.threeErr.Set("")
	s.threePlaying.Set(false)
	s.threeRayStatus.Set("")
	if s.threeAssets != nil {
		s.threeAssets.Clear()
	}
}

func (v *viewer) closeThreeNow() {
	s := &v.view3d
	s.threeToken = 0
	s.threeReady = false
	s.threePendingLoad = nil
	if s.threeAssets != nil {
		s.threeAssets.Clear()
	}
}

func (v *viewer) postThreeCommand(payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	text := string(raw)
	if hook := v.view3d.threePostHook; hook != nil {
		hook(text)
	}
	v.view3d.threeRef.PostMessage(text)
}

func (v *viewer) sendThreeLoad(req *threePendingLoad) {
	if req == nil {
		return
	}
	v.postThreeCommand(struct {
		Type     string               `json:"type"`
		Token    uint64               `json:"token"`
		URL      string               `json:"url"`
		FileName string               `json:"fileName"`
		Options  scene3d.ThreeOptions `json:"options"`
	}{
		Type:     "load",
		Token:    req.token,
		URL:      req.url,
		FileName: req.fileName,
		Options:  req.options,
	})
}

func (v *viewer) updateThreeOptions(mutate func(*scene3d.ThreeOptions)) {
	s := &v.view3d
	opts := s.threeOpts.GetUntracked()
	mutate(&opts)
	s.threeOpts.Set(opts)
	v.postThreeCommand(struct {
		Type    string               `json:"type"`
		Options scene3d.ThreeOptions `json:"options"`
	}{
		Type:    "options",
		Options: opts,
	})
}

func (v *viewer) setThreeDisplayMode(mode scene3d.ThreeDisplayMode) {
	v.updateThreeOptions(func(o *scene3d.ThreeOptions) {
		o.DisplayMode = mode
	})
}

func (v *viewer) toggleThreeRayTracing() {
	if !v.view3d.threeRayAvail.GetUntracked() {
		return
	}
	v.updateThreeOptions(func(o *scene3d.ThreeOptions) {
		o.RayTracing = !o.RayTracing
		if o.RayTracing && o.DisplayMode != scene3d.ThreeDisplayMaterial && o.DisplayMode != scene3d.ThreeDisplayClay {
			o.DisplayMode = scene3d.ThreeDisplayMaterial
		}
	})
}

func (v *viewer) setThreeCameraPreset(preset scene3d.ThreeCameraPreset) {
	v.postThreeCommand(struct {
		Type   string                    `json:"type"`
		Preset scene3d.ThreeCameraPreset `json:"preset"`
	}{
		Type:   "camera",
		Preset: preset,
	})
}

func (v *viewer) resetThreeCamera() {
	v.setThreeCameraPreset(scene3d.ThreeCameraReset)
}

func (v *viewer) zoomThree(in bool) {
	preset := scene3d.ThreeCameraPreset("zoomOut")
	if in {
		preset = "zoomIn"
	}
	v.setThreeCameraPreset(preset)
}

func (v *viewer) copyThreeImage() {
	s := &v.view3d
	if s.threeToken == 0 {
		return
	}
	v.postThreeCommand(struct {
		Type  string `json:"type"`
		Token uint64 `json:"token"`
	}{
		Type:  "captureImage",
		Token: s.threeToken,
	})
}

func (v *viewer) toggleThreeNode(nodeID int) {
	s := &v.view3d
	sc := s.scene.GetUntracked()
	if sc == nil || !sc.IsThree() {
		return
	}
	var nextVisible bool
	found := false
	for i := range sc.ThreeNodes {
		if sc.ThreeNodes[i].ID == nodeID {
			sc.ThreeNodes[i].Visible = !sc.ThreeNodes[i].Visible
			nextVisible = sc.ThreeNodes[i].Visible
			found = true
			break
		}
	}
	if !found {
		return
	}
	s.threeMetaRev.Update(func(n int) int { return n + 1 })
	v.postThreeCommand(struct {
		Type    string `json:"type"`
		ID      int    `json:"id"`
		Visible bool   `json:"visible"`
	}{
		Type:    "nodeVisibility",
		ID:      nodeID,
		Visible: nextVisible,
	})
}

func (v *viewer) selectThreeAnimation(idx int) {
	s := &v.view3d
	sc := s.scene.GetUntracked()
	if sc == nil || !sc.IsThree() || idx < 0 || idx >= len(sc.ThreeAnimations) {
		return
	}
	playing := s.threePlaying.GetUntracked()
	s.threeAnimIdx.Set(idx)
	s.threeAnimTime.Set(0)
	v.postThreeCommand(struct {
		Type    string `json:"type"`
		Index   int    `json:"index"`
		Playing bool   `json:"playing"`
	}{
		Type:    "animation",
		Index:   idx,
		Playing: playing,
	})
}

func (v *viewer) scrubThreeAnimation(tVal float64) {
	s := &v.view3d
	s.threePlaying.Set(false)
	s.threeAnimTime.Set(tVal)
	v.postThreeCommand(struct {
		Type string  `json:"type"`
		Time float64 `json:"time"`
	}{
		Type: "animation",
		Time: tVal,
	})
}

func (v *viewer) toggleThreePlayback() {
	s := &v.view3d
	sc := s.scene.GetUntracked()
	if sc == nil || !sc.IsThree() || len(sc.ThreeAnimations) == 0 {
		return
	}
	next := !s.threePlaying.GetUntracked()
	s.threePlaying.Set(next)
	v.postThreeCommand(struct {
		Type    string `json:"type"`
		Playing bool   `json:"playing"`
	}{
		Type:    "animation",
		Playing: next,
	})
}

func (v *viewer) onThreeWebError(err error) {
	if err == nil {
		return
	}
	s := &v.view3d
	s.threeLoading.Set(false)
	s.threeErr.Set(err.Error())
}

func (v *viewer) onThreeMessage(raw string) {
	var msg threeInboundMessage
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		return
	}
	s := &v.view3d
	switch msg.Type {
	case "ready":
		s.threeReady = true
		s.threeRayAvail.Set(msg.RayTracingAvailable)
		if pending := s.threePendingLoad; pending != nil && pending.token == s.threeToken {
			s.threePendingLoad = nil
			v.sendThreeLoad(pending)
		}
	case "loaded":
		if msg.Token != s.threeToken {
			return
		}
		sc := s.scene.GetUntracked()
		if sc != nil && sc.IsThree() {
			sc.Stats.MeshCount = msg.MeshCount
			sc.Stats.VertexCount = msg.VertexCount
			sc.Stats.TriangleCount = msg.TriangleCount
			sc.Stats.MaterialCount = msg.MaterialCount
			sc.ThreeRenderer = msg.Renderer
			sc.ThreeNodes = msg.Nodes
			sc.ThreeAnimations = msg.Animations
		}
		if msg.RayTracingAvailable {
			s.threeRayAvail.Set(true)
		}
		s.threeLoading.Set(false)
		s.threeErr.Set("")
		s.threeAnimIdx.Set(0)
		s.threeAnimTime.Set(0)
		s.threePlaying.Set(false)
		s.threeRayStatus.Set("")
		s.threeMetaRev.Update(func(n int) int { return n + 1 })
	case "rtStatus":
		if msg.Token != 0 && msg.Token != s.threeToken {
			return
		}
		switch msg.Stage {
		case "building":
			s.threeRayStatus.Set(locales.ThreeRayBuilding(v.cx))
		case "compiling":
			s.threeRayStatus.Set(locales.ThreeRayCompiling(v.cx))
		case "rendering":
			s.threeRayStatus.Set(locales.ThreeRaySampling(v.cx, strconv.Itoa(msg.Samples), strconv.Itoa(msg.MaxSamples)))
		case "denoising":
			s.threeRayStatus.Set(locales.ThreeRayDenoising(v.cx))
		case "complete":
			s.threeRayStatus.Set(locales.ThreeRayComplete(v.cx, strconv.Itoa(msg.Samples)))
		case "error":
			s.threeRayStatus.Set(msg.Message)
		default:
			s.threeRayStatus.Set("")
		}
	case "envRotation":
		opts := s.threeOpts.GetUntracked()
		opts.EnvRotation = msg.EnvRotation
		s.threeOpts.Set(opts)
	case "error":
		if msg.Token != 0 && msg.Token != s.threeToken {
			return
		}
		s.threeLoading.Set(false)
		s.threeErr.Set(msg.Message)
	case "animTime":
		if msg.Token != s.threeToken {
			return
		}
		s.threeAnimTime.Set(msg.Time)
	case "interaction":
		if msg.Active {
			v.beginViewportDrag()
		} else {
			v.endViewportDrag()
		}
	case "capturedImage":
		if msg.Token != 0 && msg.Token != s.threeToken {
			return
		}
		if msg.Data == "" {
			return
		}
		pngBytes, err := base64.StdEncoding.DecodeString(msg.Data)
		if err != nil || len(pngBytes) == 0 {
			return
		}
		v.cx.SetClipboardImage(pngBytes)
		v.flash(locales.CopiedImage(v.cx))
	case "contextMenu":
		pos := core.Point{X: core.Points(msg.X), Y: core.Points(msg.Y)}
		v.pointer = pos
		v.gesture(settings.RightClick, &pos)
	case "mouseButton":
		pos := core.Point{X: core.Points(msg.X), Y: core.Points(msg.Y)}
		v.pointer = pos
		switch msg.Button {
		case 3:
			v.gesture(settings.BackButton, &pos)
		case 4:
			v.gesture(settings.ForwardButton, &pos)
		}
	case "keydown":
		v.handleThreeKeydown(msg)
	}
}

func (v *viewer) handleThreeKeydown(msg threeInboundMessage) {
	if v.menuOpen.GetUntracked() || v.extras.renaming.GetUntracked() {
		return
	}
	shortcut := normalizeWebShortcut(msg.Key, msg.Code, msg.Ctrl, msg.Alt, msg.Shift)
	if shortcut == "" {
		return
	}
	for action, keys := range v.cfg.GetUntracked().Keys {
		if !slices.Contains(keys, shortcut) {
			continue
		}
		if v.suppressShortcutCopy(shortcut, action) {
			return
		}
		if msg.Repeat && !repeating[action] {
			return
		}
		v.run(action, nil)
		if shortcut == "tab" && action == settings.Info {
			v.enterDock()
		}
		return
	}
}

func normalizeWebShortcut(key, code string, ctrl, alt, shift bool) string {
	var base string
	switch key {
	case "ArrowRight":
		base = "right"
	case "ArrowLeft":
		base = "left"
	case "ArrowUp":
		base = "up"
	case "ArrowDown":
		base = "down"
	case "PageDown":
		base = "pagedown"
	case "PageUp":
		base = "pageup"
	case "Home":
		base = "home"
	case "End":
		base = "end"
	case "Enter":
		base = "enter"
	case "Escape":
		base = "escape"
	case "Backspace":
		base = "backspace"
	case "Delete":
		base = "delete"
	case "Tab":
		base = "tab"
	case " ":
		base = "space"
	default:
		low := strings.ToLower(key)
		if strings.HasPrefix(low, "f") && len(low) >= 2 && len(low) <= 3 {
			if n, err := strconv.Atoi(low[1:]); err == nil && n >= 1 && n <= 12 {
				base = low
			}
		}
		if base == "" && len(key) == 1 {
			base = low
		}
	}
	if base == "" {
		return ""
	}
	// Ignore shift when the key itself already reflects a shifted symbol like "+" or "*".
	includeShift := shift
	if len(key) == 1 && (key < "a" || key > "z") && (key < "A" || key > "Z") && (key < "0" || key > "9") {
		includeShift = false
	}
	var parts []string
	if ctrl {
		parts = append(parts, "ctrl")
	}
	if alt {
		parts = append(parts, "alt")
	}
	if includeShift {
		parts = append(parts, "shift")
	}
	parts = append(parts, base)
	return strings.Join(parts, "+")
}

func (v *viewer) render3DThreeViewport(cx *core.Scope) core.Node {
	s := &v.view3d
	return core.View{
		TestID: "three-3d-viewport",
		Style: core.Style{
			Position:   core.Absolute,
			Left:       core.Pt(0),
			Right:      core.Pt(0),
			Top:        core.Pt(0),
			Bottom:     core.Pt(0),
			Background: core.RGB(viewportColor),
		},
		Children: []core.Node{
			core.WebView{
				TestID:    "three-3d-view",
				Ref:       &s.threeRef,
				Source:    core.WebSrc(scene3d.ThreeIndexURL),
				Incognito: true,
				Style: core.Style{
					Position: core.Absolute,
					Left:     core.Pt(0),
					Right:    core.Pt(0),
					Top:      core.Pt(0),
					Bottom:   core.Pt(0),
				},
				OnMessage: v.onThreeMessage,
				OnError:   v.onThreeWebError,
			},
			core.Show{
				When: func() bool { return s.threeLoading.Get() && s.threeErr.Get() == "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "three-3d-loading",
						Style: core.Style{
							Position:       core.Absolute,
							Left:           core.Pt(0),
							Right:          core.Pt(0),
							Top:            core.Pt(0),
							Bottom:         core.Pt(0),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							PointerEvents:  core.PointerEventsNone,
						},
						Children: []core.Node{
							core.View{
								Style: panelStyle().Merge(core.Style{Padding: core.Symmetric(10, 16)}),
								Children: []core.Node{
									core.Text{
										Content: locales.ThreeLoading(cx),
										Style:   core.Style{Color: core.RGB(overlayTextColor), FontSize: textBody},
									},
								},
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return s.threeErr.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "three-3d-error",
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
							core.View{
								Style: panelStyle().Merge(core.Style{Padding: core.Symmetric(12, 18), MaxWidth: core.Pt(520)}),
								Children: []core.Node{
									core.Text{
										ContentFunc: s.threeErr.Get,
										Style:       core.Style{Color: core.RGB(overlayTextColor), FontSize: textBody},
									},
								},
							},
						},
					}
				},
			},
		},
	}
}

func (v *viewer) renderThreeBarControls(cx *core.Scope, _ *scene3d.Scene, pillBtn func(id, label string, active func() bool, onPress func()) core.Node) core.Node {
	s := &v.view3d
	modes := []struct {
		id    string
		label string
		mode  scene3d.ThreeDisplayMode
	}{
		{"btn-three-mode-material", locales.ThreeDisplayMaterial(cx), scene3d.ThreeDisplayMaterial},
		{"btn-three-mode-material-wire", locales.ThreeDisplayMaterialWire(cx), scene3d.ThreeDisplayMaterialWire},
		{"btn-three-mode-clay", locales.ThreeDisplayClay(cx), scene3d.ThreeDisplayClay},
		{"btn-three-mode-clay-wire", locales.ThreeDisplayClayWire(cx), scene3d.ThreeDisplayClayWire},
		{"btn-three-mode-wireframe", locales.ThreeDisplayWireframe(cx), scene3d.ThreeDisplayWireframe},
		{"btn-three-mode-unlit", locales.ThreeDisplayUnlit(cx), scene3d.ThreeDisplayUnlit},
		{"btn-three-mode-normals", locales.ThreeDisplayNormals(cx), scene3d.ThreeDisplayNormals},
		{"btn-three-mode-matcap", locales.ThreeDisplayMatCap(cx), scene3d.ThreeDisplayMatCap},
		{"btn-three-mode-uv", locales.ThreeDisplayUV(cx), scene3d.ThreeDisplayUV},
	}
	btns := make([]core.Node, 0, len(modes)+3)
	for _, item := range modes {
		entry := item
		btns = append(btns, pillBtn(entry.id, entry.label,
			func() bool { return s.threeOpts.Get().DisplayMode == entry.mode },
			func() { v.setThreeDisplayMode(entry.mode) }))
	}
	if s.threeRayAvail.Get() {
		btns = append(btns, pillBtn("btn-three-raytracing", locales.ThreeRayTracingShort(cx),
			func() bool { return s.threeOpts.Get().RayTracing },
			v.toggleThreeRayTracing))
	}
	btns = append(btns,
		pillBtn("btn-3d-reset", locales.Panel3DResetCamera(cx), func() bool { return false }, v.resetThreeCamera),
		pillBtn("btn-3d-inspector", locales.Panel3DControls(cx), s.inspectorOn.Get,
			func() { s.inspectorOn.Set(!s.inspectorOn.Get()) }),
	)
	return core.Group(btns)
}

func (v *viewer) renderThreeInspectorBody(cx *core.Scope, sc *scene3d.Scene) core.Node {
	s := &v.view3d
	header := sc.Format
	if sc.Version != "" {
		header = sc.Version
	}
	sections := []core.Node{
		labelText(header, textTitle, ui.Semibold, core.ColorText),
		labelText(locales.Panel3DStats(cx, strconv.Itoa(sc.Stats.MeshCount), strconv.Itoa(sc.Stats.VertexCount), strconv.Itoa(sc.Stats.TriangleCount)), textSmall, ui.Regular, core.ColorTextMuted),
		labelText(locales.ThreeHint(cx), textSmall, ui.Regular, core.ColorTextMuted),
	}

	chipBtn := func(id, label string, active func() bool, onPress func()) core.Node {
		return core.View{
			TestID:    id,
			Role:      core.RoleButton,
			Focusable: func() bool { return true },
			Label:     label,
			OnPress:   func(core.PressEvent) { onPress() },
			StyleFunc: func() core.Style {
				bg := core.RGB(overlayColor)
				border := core.RGB(overlayBorder)
				if active() {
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
				core.Text{Content: label, Style: core.Style{Color: core.RGB(overlayTextColor), FontSize: textSmall}},
			},
		}
	}

	// 1. Animation playback & scrubbing
	if len(sc.ThreeAnimations) > 0 {
		sections = append(sections, hairline(cx), labelText(locales.ThreeAnimations(cx), textBody, ui.Semibold, core.ColorText))
		sections = append(sections, core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			Children: []core.Node{
				ui.Button{
					TestID:    "btn-three-play",
					Text:      locales.ThreePlay(cx),
					Variant:   ui.ButtonOutline,
					Style:     core.Style{Height: core.Pt(30), CornerRadius: radiusControl},
					TextStyle: core.Style{FontSize: textSmall},
					TextFunc: func() string {
						if s.threePlaying.Get() {
							return locales.ThreePause(cx)
						}
						return locales.ThreePlay(cx)
					},
					OnPress: v.toggleThreePlayback,
				},
				dynamicText(func() string {
					idx := s.threeAnimIdx.Get()
					dur := 0.0
					if idx >= 0 && idx < len(sc.ThreeAnimations) {
						dur = sc.ThreeAnimations[idx].Duration
					}
					return fmt.Sprintf("%.2fs / %.2fs", s.threeAnimTime.Get(), dur)
				}, textSmall, ui.Regular, core.ColorTextMuted),
			},
		})
		idx := s.threeAnimIdx.GetUntracked()
		dur := 0.0
		if idx >= 0 && idx < len(sc.ThreeAnimations) {
			dur = sc.ThreeAnimations[idx].Duration
		}
		if dur > 0.001 {
			step := max(0.01, dur/200)
			sections = append(sections, ui.Slider{
				TestID:   "slider-three-anim",
				Label:    locales.ThreeAnimations(cx),
				Min:      0,
				Max:      dur,
				Step:     step,
				Value:    s.threeAnimTime.Get,
				OnChange: v.scrubThreeAnimation,
			})
		}
		if len(sc.ThreeAnimations) > 1 {
			for i, clip := range sc.ThreeAnimations {
				clipIdx := i
				label := strings.TrimSpace(clip.Name)
				if label == "" {
					label = fmt.Sprintf("Animation %d", i+1)
				}
				sections = append(sections, chipBtn(
					fmt.Sprintf("btn-three-anim-%d", i),
					label,
					func() bool { return s.threeAnimIdx.Get() == clipIdx },
					func() { v.selectThreeAnimation(clipIdx) },
				))
			}
		}
	}

	// 2. Render Quality (F3D-inspired Ray Tracing, OIDN Denoise, GTAO, Tone Mapping)
	toggleRow := func(id, label string, checked func() bool, onChange func(bool)) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter, MinHeight: core.Pt(32)},
			Children: []core.Node{
				core.Text{Content: label, MaxLines: 1, Style: core.Style{Color: core.RGB(overlayTextColor), FontSize: textSmall, FlexShrink: core.Shrink(1)}},
				ui.Switch{
					TestID:   id,
					Label:    label,
					Checked:  checked,
					OnChange: onChange,
				},
			},
		}
	}

	sections = append(sections,
		hairline(cx),
		labelText(locales.ThreeRenderQuality(cx), textBody, ui.Semibold, core.ColorText),
	)
	if s.threeRayAvail.Get() {
		sections = append(sections,
			toggleRow("toggle-three-raytracing", locales.ThreeRayTracing(cx),
				func() bool { return s.threeOpts.Get().RayTracing },
				func(on bool) {
					v.updateThreeOptions(func(o *scene3d.ThreeOptions) {
						o.RayTracing = on
						if on && o.DisplayMode != scene3d.ThreeDisplayMaterial && o.DisplayMode != scene3d.ThreeDisplayClay {
							o.DisplayMode = scene3d.ThreeDisplayMaterial
						}
					})
				}),
			core.Show{
				When: func() bool { return s.threeOpts.Get().RayTracing },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							toggleRow("toggle-three-rt-denoise", locales.ThreeRayTracingDenoise(cx),
								func() bool { return s.threeOpts.Get().RayTracingDenoise },
								func(on bool) { v.updateThreeOptions(func(o *scene3d.ThreeOptions) { o.RayTracingDenoise = on }) }),
							core.Show{
								When: func() bool { return s.threeRayStatus.Get() != "" },
								Then: func(cx *core.Scope) core.Node {
									return dynamicText(s.threeRayStatus.Get, textSmall, ui.Regular, core.ColorTextMuted)
								},
							},
						},
					}
				},
			},
		)
	} else {
		sections = append(sections, labelText(locales.ThreeRayTracingUnavailable(cx), textSmall, ui.Regular, core.ColorTextMuted))
	}

	sections = append(sections,
		toggleRow("toggle-three-ao", locales.ThreeAmbientOcclusion(cx),
			func() bool { return s.threeOpts.Get().AmbientOcclusion },
			func(on bool) { v.updateThreeOptions(func(o *scene3d.ThreeOptions) { o.AmbientOcclusion = on }) }),
	)

	toneOpts := []struct {
		id    string
		label string
		mode  scene3d.ThreeToneMapping
	}{
		{"btn-three-tone-agx", locales.ThreeToneAgX(cx), scene3d.ThreeToneMappingAgX},
		{"btn-three-tone-neutral", locales.ThreeToneNeutral(cx), scene3d.ThreeToneMappingNeutral},
		{"btn-three-tone-aces", locales.ThreeToneACES(cx), scene3d.ThreeToneMappingACES},
		{"btn-three-tone-none", locales.ThreeToneNone(cx), scene3d.ThreeToneMappingNone},
	}
	var toneBtns []core.Node
	for _, to := range toneOpts {
		entry := to
		toneBtns = append(toneBtns, chipBtn(entry.id, entry.label,
			func() bool { return s.threeOpts.Get().ToneMapping == entry.mode },
			func() { v.updateThreeOptions(func(o *scene3d.ThreeOptions) { o.ToneMapping = entry.mode }) }))
	}
	sections = append(sections, core.View{
		Style: core.Style{Gap: 6},
		Children: []core.Node{
			core.Text{Content: locales.ThreeToneMapping(cx), Style: core.Style{Color: core.RGB(overlayTextColor), FontSize: textSmall}},
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 4}, Children: toneBtns},
		},
	})

	// 2. Display & Viewport toggles
	sections = append(sections,
		hairline(cx),
		labelText(locales.ThreeDisplay(cx), textBody, ui.Semibold, core.ColorText),
		toggleRow("toggle-three-grid", locales.ThreeGrid(cx),
			func() bool { return s.threeOpts.Get().Grid },
			func(on bool) { v.updateThreeOptions(func(o *scene3d.ThreeOptions) { o.Grid = on }) }),
		toggleRow("toggle-three-axis", locales.ThreeAxis(cx),
			func() bool { return s.threeOpts.Get().Axis },
			func(on bool) { v.updateThreeOptions(func(o *scene3d.ThreeOptions) { o.Axis = on }) }),
		toggleRow("toggle-three-shadow", locales.ThreeShadow(cx),
			func() bool { return s.threeOpts.Get().GroundShadow },
			func(on bool) { v.updateThreeOptions(func(o *scene3d.ThreeOptions) { o.GroundShadow = on }) }),
		toggleRow("toggle-three-ortho", locales.ThreeOrtho(cx),
			func() bool { return s.threeOpts.Get().Orthographic },
			func(on bool) { v.updateThreeOptions(func(o *scene3d.ThreeOptions) { o.Orthographic = on }) }),
		toggleRow("toggle-three-backface", locales.ThreeBackface(cx),
			func() bool { return s.threeOpts.Get().BackfaceCulling },
			func(on bool) { v.updateThreeOptions(func(o *scene3d.ThreeOptions) { o.BackfaceCulling = on }) }),
		toggleRow("toggle-three-autorotate", locales.ThreeAutoRotate(cx),
			func() bool { return s.threeOpts.Get().AutoRotate },
			func(on bool) { v.updateThreeOptions(func(o *scene3d.ThreeOptions) { o.AutoRotate = on }) }),
	)

	// 3. Lighting preset selector
	lightOpts := []struct {
		id     string
		label  string
		preset scene3d.ThreeLightingPreset
	}{
		{"btn-three-light-studio", locales.ThreeLightStudio(cx), scene3d.ThreeLightingStudio},
		{"btn-three-light-contrast", locales.ThreeLightContrast(cx), scene3d.ThreeLightingContrast},
		{"btn-three-light-soft", locales.ThreeLightSoft(cx), scene3d.ThreeLightingSoft},
		{"btn-three-light-outdoor", locales.ThreeLightOutdoor(cx), scene3d.ThreeLightingOutdoor},
	}
	var lightBtns []core.Node
	for _, lo := range lightOpts {
		entry := lo
		lightBtns = append(lightBtns, chipBtn(entry.id, entry.label,
			func() bool { return s.threeOpts.Get().Lighting == entry.preset },
			func() { v.updateThreeOptions(func(o *scene3d.ThreeOptions) { o.Lighting = entry.preset }) }))
	}
	sections = append(sections, core.View{
		Style: core.Style{Gap: 6},
		Children: []core.Node{
			core.Text{Content: locales.ThreeLighting(cx), Style: core.Style{Color: core.RGB(overlayTextColor), FontSize: textSmall}},
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 4}, Children: lightBtns},
		},
	})
	sections = append(sections,
		toggleRow("toggle-three-env-backdrop", locales.ThreeEnvBackdrop(cx),
			func() bool { return s.threeOpts.Get().EnvBackdrop },
			func(on bool) { v.updateThreeOptions(func(o *scene3d.ThreeOptions) { o.EnvBackdrop = on }) }),
		core.View{
			Style: core.Style{Gap: 4},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter},
					Children: []core.Node{
						core.Text{Content: locales.ThreeEnvRotation(cx), Style: core.Style{Color: core.RGB(overlayTextColor), FontSize: textSmall}},
						dynamicText(func() string {
							return fmt.Sprintf("%d°", int(s.threeOpts.Get().EnvRotation+0.5)%360)
						}, textSmall, ui.Regular, core.ColorTextMuted),
					},
				},
				ui.Slider{
					TestID: "slider-three-env-rotation",
					Label:  locales.ThreeEnvRotation(cx),
					Min:    0,
					Max:    360,
					Step:   5,
					Value:  func() float64 { return s.threeOpts.Get().EnvRotation },
					OnChange: func(deg float64) {
						v.updateThreeOptions(func(o *scene3d.ThreeOptions) { o.EnvRotation = deg })
					},
				},
			},
		},
	)

	// 4. Quick Camera Views (Front / Right / Top / Back / Left / Bottom)
	viewOpts := []struct {
		id     string
		label  string
		preset scene3d.ThreeCameraPreset
	}{
		{"btn-three-view-front", locales.ThreeViewFront(cx), scene3d.ThreeCameraFront},
		{"btn-three-view-right", locales.ThreeViewRight(cx), scene3d.ThreeCameraRight},
		{"btn-three-view-top", locales.ThreeViewTop(cx), scene3d.ThreeCameraTop},
		{"btn-three-view-back", locales.ThreeViewBack(cx), scene3d.ThreeCameraBack},
		{"btn-three-view-left", locales.ThreeViewLeft(cx), scene3d.ThreeCameraLeft},
		{"btn-three-view-bottom", locales.ThreeViewBottom(cx), scene3d.ThreeCameraBottom},
	}
	var viewBtns []core.Node
	for _, vo := range viewOpts {
		entry := vo
		viewBtns = append(viewBtns, chipBtn(entry.id, entry.label,
			func() bool { return false },
			func() { v.setThreeCameraPreset(entry.preset) }))
	}
	sections = append(sections,
		hairline(cx),
		labelText(locales.ThreeViews(cx), textBody, ui.Semibold, core.ColorText),
		core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 4}, Children: viewBtns},
	)

	// 5. Up axis selector (+Y / +Z / -Y / -Z)
	var upBtns []core.Node
	for _, axis := range []string{"+Y", "+Z", "-Y", "-Z"} {
		dir := axis
		upBtns = append(upBtns, chipBtn(
			"btn-three-up-"+strings.ReplaceAll(strings.ReplaceAll(dir, "+", "pos"), "-", "neg"),
			dir,
			func() bool { return s.threeOpts.Get().UpDirection == dir },
			func() { v.updateThreeOptions(func(o *scene3d.ThreeOptions) { o.UpDirection = dir }) },
		))
	}
	sections = append(sections, core.View{
		Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter, MinHeight: core.Pt(32), Gap: 8},
		Children: []core.Node{
			core.Text{Content: locales.ThreeUpAxis(cx), Style: core.Style{Color: core.RGB(overlayTextColor), FontSize: textSmall}},
			core.View{Style: core.Style{Direction: core.Row, Gap: 4}, Children: upBtns},
		},
	})

	// 6. Scene Hierarchy visibility toggles
	if len(sc.ThreeNodes) > 0 {
		sections = append(sections, hairline(cx), labelText(locales.ThreeHierarchy(cx), textBody, ui.Semibold, core.ColorText))
		limit := min(len(sc.ThreeNodes), 100)
		for i := range limit {
			node := sc.ThreeNodes[i]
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
						TestID:   fmt.Sprintf("toggle-three-node-%d", nodeID),
						Label:    label,
						Checked:  func() bool { return visible },
						OnChange: func(bool) { v.toggleThreeNode(nodeID) },
					},
				},
			})
		}
	}

	return core.View{Style: core.Style{Gap: 8}, Children: sections}
}
