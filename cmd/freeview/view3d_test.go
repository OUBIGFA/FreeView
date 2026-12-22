package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/scene3d"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

func makeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			im.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeTestZTLWithLayer(t *testing.T, path string) {
	t.Helper()
	le := binary.LittleEndian
	wrap := func(typ uint16, payload []byte) []byte {
		var b bytes.Buffer
		_ = binary.Write(&b, le, uint32(0x00018003))
		_ = binary.Write(&b, le, typ)
		_ = binary.Write(&b, le, uint32(10+len(payload)+4))
		b.Write(payload)
		_ = binary.Write(&b, le, uint32(0x00008803))
		return b.Bytes()
	}
	var f bytes.Buffer
	hdr := make([]byte, 0x5c)
	copy(hdr, "ZBrush File")
	copy(hdr[0x54:], "20250001")
	f.Write(hdr)
	var name bytes.Buffer
	_ = binary.Write(&name, le, uint16(0))
	name.WriteString("Bust\x00")
	f.Write(wrap(0x0c, name.Bytes()))

	var zmsh bytes.Buffer
	zmsh.WriteString("ZMSH")
	_ = binary.Write(&zmsh, le, uint32(3))
	_ = binary.Write(&zmsh, le, uint32(3))
	_ = binary.Write(&zmsh, le, uint32(1))
	for _, p := range [][3]float32{{0, 1, 0}, {-1, -1, 0}, {1, -1, 0}} {
		for _, c := range p {
			_ = binary.Write(&zmsh, le, math.Float32bits(c))
		}
	}
	for _, idx := range []uint32{0, 1, 2} {
		_ = binary.Write(&zmsh, le, idx)
	}
	zmsh.Write([]byte{255, 80, 60, 255, 60, 220, 80, 255, 60, 120, 255, 255})
	for _, gid := range []uint32{1, 1, 2} {
		_ = binary.Write(&zmsh, le, gid)
	}
	f.Write(wrap(92, zmsh.Bytes()))

	var zlyr bytes.Buffer
	zlyr.WriteString("ZLYR")
	_ = binary.Write(&zlyr, le, math.Float32bits(0.5))
	_ = binary.Write(&zlyr, le, uint32(len("Detail")))
	zlyr.WriteString("Detail")
	_ = binary.Write(&zlyr, le, uint32(3))
	for _, d := range [][3]float32{{0, 0.4, 0}, {0, 0, 0}, {0, 0, 0}} {
		for _, c := range d {
			_ = binary.Write(&zlyr, le, math.Float32bits(c))
		}
	}
	f.Write(wrap(3, zlyr.Bytes()))
	f.Write(makeTestPNG(t, 64, 48, color.RGBA{126, 108, 84, 255}))

	if err := os.WriteFile(path, f.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeTestC4D(t *testing.T, dir string) string {
	t.Helper()
	texDir := filepath.Join(dir, "tex")
	if err := os.MkdirAll(texDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(texDir, "albedo.png"), makeTestPNG(t, 24, 24, color.RGBA{180, 140, 90, 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	le := binary.LittleEndian
	b.WriteString("C4DC4D2025\x00\x00\x00\x00")
	b.Write(makeTestPNG(t, 48, 36, color.RGBA{50, 90, 180, 255}))
	b.Write(makeTestPNG(t, 32, 32, color.RGBA{180, 70, 50, 255}))
	b.WriteString("\x00tex/albedo.png\x00tex/missing_norm.png\x00")
	b.WriteString("C4DM")
	_ = binary.Write(&b, le, uint32(len("Panel")))
	b.WriteString("Panel")
	_ = binary.Write(&b, le, uint32(3))
	for _, p := range [][3]float32{{0, 1, 0}, {-1, -1, 0}, {1, -1, 0}} {
		for _, c := range p {
			_ = binary.Write(&b, le, math.Float32bits(c))
		}
	}
	_ = binary.Write(&b, le, uint32(0)) // no UV
	_ = binary.Write(&b, le, uint32(1)) // 1 tri
	for _, idx := range []uint32{0, 1, 2} {
		_ = binary.Write(&b, le, idx)
	}
	p := filepath.Join(dir, "scene.c4d")
	if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestViewer3DOpensByDefaultAndSwitchesModesShadingLayersAndRefs(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	ztlPath := filepath.Join(dir, "01_sculpt.ztl")
	writeTestZTLWithLayer(t, ztlPath)
	c4dPath := writeTestC4D(t, dir)
	_ = c4dPath

	var v *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newViewer(cx)
		return v.render(cx)
	}, nsgotest.Size(1100, 760))

	app.Post(func() { v.open(ztlPath) })
	app.WaitUntil(3*time.Second, func() bool {
		return v.activeScene3D() != nil && v.img.Get().item.Name == "01_sculpt.ztl"
	})
	if v.count.Get() != 2 {
		t.Fatalf("catalog count = %d, want 2 (ztl + c4d listed by default)", v.count.Get())
	}
	if !v.in3DSceneMode() {
		t.Fatalf("expected 3D scene mode active by default, got %s", v.view3d.mode.Get())
	}
	// Inspector auto-opened because the ZTL has a Sculpt Layer.
	if !v.view3d.inspectorOn.Get() {
		t.Fatal("expected 3D inspector to open for ZTL with Sculpt Layer")
	}
	app.Resize(560, 440)
	app.Settle()
	bar := app.Find("id:bar-3d").Bounds()
	panel := app.Find("id:inspector-3d").Bounds()
	if panel.Origin.Y < bar.Origin.Y+bar.Size.Height || panel.Origin.Y+panel.Size.Height > 440 {
		t.Errorf("inspector overlaps wrapped controls or leaves window: bar=%v panel=%v", bar, panel)
	}
	app.Resize(1100, 760)
	app.Settle()
	// Switch shading mode: Polypaint -> PolyGroups -> MatCap
	app.Press("id:shade-polygroups")
	app.Settle()
	if v.view3d.shading.Get() != scene3d.ShadingPolyGroups {
		t.Fatalf("shading = %d, want PolyGroups", v.view3d.shading.Get())
	}
	app.Press("id:shade-matcap")
	app.Settle()
	if v.view3d.shading.Get() != scene3d.ShadingMatCap {
		t.Fatalf("shading = %d, want MatCap", v.view3d.shading.Get())
	}
	// Adjust Sculpt Layer intensity programmatically and verify vertex deforms live.
	app.Post(func() { v.set3DLayerIntensity(0, 0, 1.0) })
	app.Settle()
	if got := v.activeScene3D().Meshes[0].Vertices[0].Pos[1]; math.Abs(float64(got-1.4)) > 1e-4 {
		t.Fatalf("sculpt layer deformed Y = %f, want 1.4", got)
	}
	// Switch view mode: 3D Scene -> Embedded Thumbnail -> Asset Gallery -> back to 3D Scene
	app.Press("id:mode-3d-thumb")
	app.Settle()
	if v.view3d.mode.Get() != scene3d.ViewModeThumbnail {
		t.Fatalf("mode = %s, want thumbnail", v.view3d.mode.Get())
	}
	app.Press("id:mode-3d-gallery")
	app.Settle()
	if v.view3d.mode.Get() != scene3d.ViewModeGallery {
		t.Fatalf("mode = %s, want gallery", v.view3d.mode.Get())
	}
	app.Press("id:mode-3d-scene")
	app.Settle()
	if !v.in3DSceneMode() {
		t.Fatalf("expected return to 3D scene mode")
	}

	// Step to the Cinema 4D scene and verify tex/ audit & material gallery.
	app.Post(func() { v.step(1) })
	app.WaitUntil(3*time.Second, func() bool {
		return v.activeScene3D() != nil && v.img.Get().item.Name == "scene.c4d"
	})
	c4dScene := v.activeScene3D()
	if c4dScene.Kind != scene3d.KindCinema4D || c4dScene.Stats.ExternalRefCount != 2 || c4dScene.Stats.MissingRefCount != 1 {
		t.Fatalf("unexpected C4D scene stats: %+v", c4dScene.Stats)
	}
	app.Press("id:mode-3d-gallery")
	app.Settle()
	if app.Exists("id:inspector-3d") {
		t.Error("scene inspector covers gallery cards")
	}
	app.Press("id:gallery-3d-item-1")
	app.Settle()
	if !v.in3DSceneMode() || v.activeScene3D() == c4dScene {
		t.Fatal("material preview did not open")
	}
	app.Press("id:mode-3d-scene")
	app.Settle()
	if v.activeScene3D() != c4dScene {
		t.Fatal("scene button did not restore the original model")
	}
}

func TestViewerProjectOffersOnlyAvailableModes(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	model := filepath.Join(dir, "01-model.ztl")
	writeTestZTLWithLayer(t, model)
	preview := filepath.Join(dir, "02-preview.c4d")
	data := append([]byte("QC4DC4D6"), makeTestPNG(t, 48, 32, color.RGBA{80, 100, 90, 255})...)
	data = append(data, makeTestPNG(t, 32, 32, color.RGBA{150, 90, 40, 255})...)
	if err := os.WriteFile(preview, data, 0o644); err != nil {
		t.Fatal(err)
	}
	var viewer *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		viewer = newViewer(cx)
		return viewer.render(cx)
	}, nsgotest.Size(960, 640))
	app.Post(func() { viewer.open(preview) })
	app.WaitUntil(3*time.Second, func() bool { return app.Exists("id:mode-3d-thumb") })
	if app.Exists("id:mode-3d-scene") || app.Exists("id:gpu-3d-view") || viewer.view3d.mode.Get() != scene3d.ViewModeThumbnail {
		t.Fatal("a preview-only document offered a 3D model")
	}
	app.Press("id:mode-3d-gallery")
	app.Settle()
	app.Press("id:gallery-3d-item-1")
	app.Settle()
	if !viewer.in3DSceneMode() || app.Exists("id:mode-3d-scene") {
		t.Fatal("material preview should be temporary")
	}
	app.Press("id:mode-3d-thumb")
	app.Settle()
	app.Post(func() { viewer.step(-1) })
	app.WaitUntil(3*time.Second, func() bool { return viewer.in3DSceneMode() })
	if !app.Exists("id:mode-3d-scene") || viewer.activeScene3D().Kind != scene3d.KindZBrush {
		t.Fatal("switching to a model should restore the scene controls")
	}
}

func TestViewerThreeOpensMainstreamFormatsAndDisplayModes(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())

	prevAvail := threeRuntimeAvailable
	threeRuntimeAvailable = func() bool { return true }
	t.Cleanup(func() { threeRuntimeAvailable = prevAvail })

	dir := t.TempDir()
	glbPath := filepath.Join(dir, "01_hero.glb")
	stlPath := filepath.Join(dir, "02_bracket.stl")
	if err := os.WriteFile(glbPath, []byte("glTF"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stlPath, []byte("solid test\nendsolid test\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var v *viewer
	var posted []string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newViewer(cx)
		v.view3d.threePostHook = func(msg string) {
			posted = append(posted, msg)
		}
		return v.render(cx)
	}, nsgotest.Size(1100, 760))

	app.Post(func() { v.open(glbPath) })
	app.WaitUntil(3*time.Second, func() bool {
		return v.activeScene3D().IsThree() && app.Exists("id:three-3d-view")
	})
	if v.count.Get() != 2 {
		t.Fatalf("catalog count = %d, want 2 (glb + stl)", v.count.Get())
	}
	// Default display mode must be Material.
	if got := v.view3d.threeOpts.Get().DisplayMode; got != scene3d.ThreeDisplayMaterial {
		t.Fatalf("default display mode = %q, want %q", got, scene3d.ThreeDisplayMaterial)
	}

	// Simulate WebView ready + loaded response from viewer.js.
	app.Post(func() {
		v.onThreeMessage(`{"type":"ready","rayTracingAvailable":true,"renderer":"WebGPU"}`)
		tok := v.view3d.threeToken
		loaded, _ := json.Marshal(map[string]any{
			"type":          "loaded",
			"token":         tok,
			"meshCount":     3,
			"vertexCount":   2048,
			"triangleCount": 1024,
			"materialCount": 2,
			"renderer":      "WebGPU",
			"rayTracingAvailable": true,
			"nodes": []scene3d.ThreeNode{
				{ID: 1, Label: "Body", Level: 0, Visible: true},
				{ID: 2, Label: "Wheel", Level: 1, Visible: true},
			},
			"animations": []scene3d.ThreeAnimation{
				{Name: "Idle", Duration: 2.0},
				{Name: "Spin", Duration: 1.5},
			},
		})
		v.onThreeMessage(string(loaded))
	})
	app.Settle()
	if v.view3d.threeLoading.Get() {
		t.Fatal("expected threeLoading to clear after loaded event")
	}
	if got := v.activeScene3D().Stats.TriangleCount; got != 1024 {
		t.Fatalf("triangle count = %d, want 1024", got)
	}

	// Switch across all professional display modes.
	for _, tc := range []struct {
		id   string
		want scene3d.ThreeDisplayMode
	}{
		{"id:btn-three-mode-material-wire", scene3d.ThreeDisplayMaterialWire},
		{"id:btn-three-mode-clay", scene3d.ThreeDisplayClay},
		{"id:btn-three-mode-clay-wire", scene3d.ThreeDisplayClayWire},
		{"id:btn-three-mode-wireframe", scene3d.ThreeDisplayWireframe},
		{"id:btn-three-mode-unlit", scene3d.ThreeDisplayUnlit},
		{"id:btn-three-mode-normals", scene3d.ThreeDisplayNormals},
		{"id:btn-three-mode-matcap", scene3d.ThreeDisplayMatCap},
		{"id:btn-three-mode-uv", scene3d.ThreeDisplayUV},
		{"id:btn-three-mode-material", scene3d.ThreeDisplayMaterial},
	} {
		app.Press(tc.id)
		app.Settle()
		if got := v.view3d.threeOpts.Get().DisplayMode; got != tc.want {
			t.Fatalf("pressing %s: DisplayMode = %q, want %q", tc.id, got, tc.want)
		}
	}

	// Open Inspector and verify animation, viewport toggles, lighting, camera view, and hierarchy controls.
	if !app.Exists("id:btn-three-raytracing") {
		t.Fatal("expected top bar ray tracing button when WebGPU is available")
	}
	app.Press("id:btn-three-raytracing")
	app.Settle()
	if !v.view3d.threeOpts.Get().RayTracing {
		t.Fatal("pressing btn-three-raytracing did not enable RayTracing")
	}
	app.Post(func() {
		tok := v.view3d.threeToken
		msg, _ := json.Marshal(map[string]any{
			"type":       "rtStatus",
			"token":      tok,
			"stage":      "complete",
			"samples":    48,
			"maxSamples": 48,
		})
		v.onThreeMessage(string(msg))
		v.onThreeMessage(`{"type":"envRotation","envRotation":120}`)
	})
	app.Settle()
	if v.view3d.threeRayStatus.Get() == "" {
		t.Fatal("expected non-empty ray tracing status after complete message")
	}
	if v.view3d.threeOpts.Get().EnvRotation != 120 {
		t.Fatalf("EnvRotation = %v, want 120", v.view3d.threeOpts.Get().EnvRotation)
	}

	app.Press("id:btn-3d-inspector")
	app.Settle()
	if !app.Exists("id:inspector-3d") || !app.Exists("id:btn-three-play") {
		t.Fatal("expected Three.js inspector and animation play button")
	}
	app.Press("id:toggle-three-rt-denoise")
	app.Press("id:toggle-three-ao")
	app.Press("id:btn-three-tone-neutral")
	app.Press("id:toggle-three-env-backdrop")
	app.Press("id:toggle-three-ortho")
	app.Press("id:toggle-three-backface")
	app.Press("id:toggle-three-autorotate")
	app.Press("id:btn-three-light-outdoor")
	app.Press("id:btn-three-view-front")
	app.Press("id:toggle-three-node-2")
	app.Settle()

	opts := v.view3d.threeOpts.Get()
	if !opts.Orthographic || !opts.BackfaceCulling || !opts.AutoRotate || opts.Lighting != scene3d.ThreeLightingOutdoor || opts.ToneMapping != scene3d.ThreeToneMappingNeutral || opts.AmbientOcclusion || opts.RayTracingDenoise || !opts.EnvBackdrop {
		t.Fatalf("inspector options did not apply: %+v", opts)
	}
	if v.activeScene3D().ThreeNodes[1].Visible {
		t.Fatal("node 2 visibility toggle did not hide Wheel")
	}
	if !strings.Contains(strings.Join(posted, "\n"), `"preset":"front"`) {
		t.Fatal("camera preset command was not posted to Three.js view")
	}

	// Verify narrow window layout keeps inspector below wrapped bar without clipping out of window.
	app.Resize(560, 440)
	app.Settle()
	bar := app.Find("id:bar-3d").Bounds()
	panel := app.Find("id:inspector-3d").Bounds()
	if panel.Origin.Y < bar.Origin.Y+bar.Size.Height || panel.Origin.Y+panel.Size.Height > 440 {
		t.Errorf("Three.js inspector overlaps bar or leaves window: bar=%v panel=%v", bar, panel)
	}

	// Verify keyboard forwarding from WebView (ArrowRight steps to 02_bracket.stl).
	app.Post(func() {
		v.onThreeMessage(`{"type":"keydown","key":"ArrowRight","code":"ArrowRight"}`)
	})
	app.WaitUntil(3*time.Second, func() bool {
		return v.img.Get().item.Name == "02_bracket.stl"
	})
	stlOpts := v.view3d.threeOpts.Get()
	if stlOpts.DisplayMode != scene3d.ThreeDisplayMaterial || stlOpts.UpDirection != "+Z" {
		t.Fatalf("STL defaults not applied: %+v", stlOpts)
	}

	// Verify mouse side button (Back = button 3) steps back to 01_hero.glb.
	app.Post(func() {
		v.onThreeMessage(`{"type":"mouseButton","button":3,"x":200,"y":200}`)
	})
	app.WaitUntil(3*time.Second, func() bool {
		return v.img.Get().item.Name == "01_hero.glb"
	})

	// Verify right-click context menu bridge opens FreeView's native menu.
	app.Post(func() {
		v.onThreeMessage(`{"type":"contextMenu","x":120,"y":140}`)
	})
	app.Settle()
	if !v.menuOpen.Get() {
		t.Fatal("expected contextMenu bridge message to open viewer context menu")
	}
}

func TestRotating3DSuppressesSyntheticCtrlCWhileExplicitCopyCapturesView(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())

	prevAvail := threeRuntimeAvailable
	threeRuntimeAvailable = func() bool { return true }
	t.Cleanup(func() { threeRuntimeAvailable = prevAvail })

	dir := t.TempDir()
	ztlPath := filepath.Join(dir, "01_sculpt.ztl")
	writeTestZTLWithLayer(t, ztlPath)
	glbPath := filepath.Join(dir, "02_model.glb")
	if err := os.WriteFile(glbPath, []byte("glTF"), 0o644); err != nil {
		t.Fatal(err)
	}

	var v *viewer
	var posted []string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newViewer(cx)
		v.view3d.threePostHook = func(msg string) {
			posted = append(posted, msg)
		}
		return v.render(cx)
	}, nsgotest.Size(960, 640))

	// 1. Native 3D: synthetic Ctrl+C right after camera orbit drag must NOT copy or toast.
	app.Post(func() { v.open(ztlPath) })
	app.WaitUntil(3*time.Second, func() bool {
		return v.activeScene3D() != nil && v.img.Get().item.Name == "01_sculpt.ztl"
	})
	app.Pan("id:viewport-3d-input", core.Point{X: 36, Y: -18})
	app.Settle()
	app.Key("ctrl+c")
	app.Settle()
	if got := v.message.Get(); got != "" {
		t.Fatalf("synthetic Ctrl+C after native 3D orbit showed toast %q, want empty", got)
	}
	if len(app.ClipboardImage) != 0 {
		t.Fatal("synthetic Ctrl+C after native 3D orbit unexpectedly wrote ClipboardImage")
	}

	// After the post-drag guard window expires, intentional Ctrl+C copies the 3D view.
	app.Advance(700 * time.Millisecond)
	app.Key("ctrl+c")
	app.WaitUntil(3*time.Second, func() bool {
		return v.message.Get() == locales.CopiedImage(v.cx)
	})
	if len(app.ClipboardImage) == 0 {
		t.Fatal("intentional Ctrl+C after guard window did not write ClipboardImage")
	}
	app.ClipboardImage = nil
	app.Post(func() { v.message.Set("") })

	// 2. Three.js 3D: synthetic Ctrl+C after WebView drag must be suppressed on both bridges.
	app.Post(func() { v.step(1) })
	app.WaitUntil(3*time.Second, func() bool {
		return v.activeScene3D().IsThree() && v.img.Get().item.Name == "02_model.glb"
	})
	app.Post(func() {
		v.onThreeMessage(`{"type":"ready","rayTracingAvailable":false,"renderer":"WebGL2"}`)
		tok := v.view3d.threeToken
		loaded, _ := json.Marshal(map[string]any{
			"type":          "loaded",
			"token":         tok,
			"meshCount":     4,
			"vertexCount":   512,
			"triangleCount": 256,
		})
		v.onThreeMessage(string(loaded))
		posted = nil
		v.onThreeMessage(`{"type":"interaction","active":true}`)
		v.onThreeMessage(`{"type":"interaction","active":false}`)
		v.onThreeMessage(`{"type":"keydown","key":"c","code":"KeyC","ctrl":true}`)
	})
	app.Settle()
	app.Key("ctrl+c")
	app.Settle()
	if got := v.message.Get(); got != "" {
		t.Fatalf("synthetic Ctrl+C after Three.js orbit showed toast %q, want empty", got)
	}
	if strings.Contains(strings.Join(posted, "\n"), `"captureImage"`) {
		t.Fatalf("synthetic Ctrl+C unexpectedly requested captureImage: %v", posted)
	}
	if len(app.ClipboardImage) != 0 {
		t.Fatal("synthetic Ctrl+C after Three.js orbit unexpectedly wrote ClipboardImage")
	}

	// Explicit CopyImage on Three.js 3D requests a real viewport PNG capture and toasts on reply.
	pngSample := base64.StdEncoding.EncodeToString(makeTestPNG(t, 16, 16, color.RGBA{90, 140, 210, 255}))
	app.Post(func() { v.run(settings.CopyImage, nil) })
	app.Settle()
	if !strings.Contains(strings.Join(posted, "\n"), `"captureImage"`) {
		t.Fatalf("explicit CopyImage did not request captureImage: %v", posted)
	}
	app.Post(func() {
		reply, _ := json.Marshal(map[string]any{
			"type":  "capturedImage",
			"token": v.view3d.threeToken,
			"data":  pngSample,
		})
		v.onThreeMessage(string(reply))
	})
	app.WaitUntil(3*time.Second, func() bool {
		return v.message.Get() == locales.CopiedImage(v.cx)
	})
}

func TestLargeMultiObject3DSceneCapsInspectorSwitches(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())

	var v *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newViewer(cx)
		return v.render(cx)
	}, nsgotest.Size(1100, 760))

	sc := &scene3d.Scene{
		Kind:           scene3d.KindCinema4D,
		Format:         "C4D",
		Title:          "assembly.c4d",
		AvailableModes: []scene3d.ViewMode{scene3d.ViewModeScene},
		DefaultMode:    scene3d.ViewModeScene,
		DefaultShading: scene3d.ShadingPBR,
	}
	for i := range 200 {
		m := scene3d.MakePreviewSphere(fmt.Sprintf("Part_%03d", i), 8, 12, 1.0, -1)
		sc.Meshes = append(sc.Meshes, m)
	}
	sc.ComputeBoundsAndStats()

	app.Post(func() { v.commit3D(sc) })
	app.Settle()
	if v.view3d.inspectorOn.Get() {
		t.Fatal("200-part assembly should not auto-open the 3D inspector on load")
	}
	app.Press("id:btn-3d-inspector")
	app.Settle()
	if !app.Exists("id:toggle-3d-group-63") || app.Exists("id:toggle-3d-group-64") {
		t.Fatal("inspector did not cap initial group switches to inspectorPageSize")
	}
	if !app.Exists("id:btn-3d-more-groups") {
		t.Fatal("expected load-more button for remaining groups")
	}
	app.Press("id:btn-3d-more-groups")
	app.Settle()
	if !app.Exists("id:toggle-3d-group-127") || app.Exists("id:toggle-3d-group-128") {
		t.Fatal("clicking load-more did not expand next page of group switches")
	}
}
