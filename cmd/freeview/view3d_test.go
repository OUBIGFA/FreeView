package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/OUBIGFA/FreeView/internal/scene3d"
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

type stubF3DClient struct {
	mu           sync.Mutex
	loads        []string
	lastReq      scene3d.F3DRenderRequest
	renderCount  int
	closed       bool
	nodeToggles  map[int]bool
}

func (s *stubF3DClient) makeFrame(w, h int, c color.RGBA) *image.RGBA {
	if w < 1 {
		w = 64
	}
	if h < 1 {
		h = 64
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func (s *stubF3DClient) Load(_ context.Context, filePath string, _ []byte, width, height int, _ *scene3d.F3DOptions) (scene3d.F3DFrame, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loads = append(s.loads, filepath.Base(filePath))
	sum := &scene3d.F3DSceneSummary{
		Version: "4.0.1",
		Backend: "WGL",
		Actors:  2,
		Points:  1024,
		Cells:   512,
		Nodes: []scene3d.F3DNode{
			{ID: 0, ParentID: -1, Level: 0, Label: "Root", Visible: true, HasChildren: true},
			{ID: 1, ParentID: 0, Level: 1, Label: "Chassis", Visible: true},
		},
		Animations: []string{"Idle", "Run"},
		AnimRange:  [2]float64{0, 2.5},
	}
	return scene3d.F3DFrame{Image: s.makeFrame(width, height, color.RGBA{70, 110, 160, 255}), Summary: sum}, nil
}

func (s *stubF3DClient) Render(_ context.Context, req scene3d.F3DRenderRequest) (scene3d.F3DFrame, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.renderCount++
	s.lastReq = req
	for k, v := range req.NodeVisibility {
		if s.nodeToggles == nil {
			s.nodeToggles = map[int]bool{}
		}
		s.nodeToggles[k] = v
	}
	return scene3d.F3DFrame{Image: s.makeFrame(req.Width, req.Height, color.RGBA{90, 130, 180, 255})}, nil
}

func (s *stubF3DClient) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}

func TestViewerF3DOpensMainstreamFormatsAndControls(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())

	stub := &stubF3DClient{}
	prev := openF3DClient
	openF3DClient = func() scene3d.F3DClient { return stub }
	t.Cleanup(func() { openF3DClient = prev })

	dir := t.TempDir()
	glbPath := filepath.Join(dir, "01_hero.glb")
	stepPath := filepath.Join(dir, "02_bracket.step")
	if err := os.WriteFile(glbPath, []byte("glTF"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stepPath, []byte("ISO-10303-21;"), 0o644); err != nil {
		t.Fatal(err)
	}

	var v *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newViewer(cx)
		return v.render(cx)
	}, nsgotest.Size(1100, 760))

	app.Post(func() { v.open(glbPath) })
	app.WaitUntil(3*time.Second, func() bool {
		return v.activeScene3D().IsF3D() && v.view3d.f3dFrame.Get() != nil
	})
	if v.count.Get() != 2 {
		t.Fatalf("catalog count = %d, want 2 (glb + step)", v.count.Get())
	}
	if got := v.activeScene3D().F3DBackend; got != "WGL" {
		t.Fatalf("backend = %q, want WGL", got)
	}

	// Toggle wireframe, AO, orthographic, and open inspector.
	app.Press("id:btn-f3d-edges")
	app.Press("id:btn-f3d-ao")
	app.Press("id:btn-f3d-ortho")
	app.Press("id:btn-3d-inspector")
	app.Settle()
	opts := v.view3d.f3dOpts.Get()
	if !opts.ShowEdges || !opts.AmbientOcclusion || !opts.Orthographic {
		t.Fatalf("F3D toggles did not apply: %+v", opts)
	}
	if !app.Exists("id:inspector-3d") || !app.Exists("id:btn-f3d-play") {
		t.Fatal("expected F3D inspector and animation play control")
	}
	// Verify hierarchy toggle updates node visibility and sends it to F3D.
	app.Press("id:toggle-f3d-node-1")
	app.WaitUntil(2*time.Second, func() bool {
		stub.mu.Lock()
		defer stub.mu.Unlock()
		vis, ok := stub.nodeToggles[1]
		return ok && !vis
	})

	// Verify narrow window layout keeps inspector below wrapped bar.
	app.Resize(560, 440)
	app.Settle()
	bar := app.Find("id:bar-3d").Bounds()
	panel := app.Find("id:inspector-3d").Bounds()
	if panel.Origin.Y < bar.Origin.Y+bar.Size.Height || panel.Origin.Y+panel.Size.Height > 440 {
		t.Errorf("F3D inspector overlaps bar or leaves window: bar=%v panel=%v", bar, panel)
	}

	// Step to the STEP CAD file and verify format-specific defaults (+Z up, AO enabled).
	app.Post(func() { v.step(1) })
	app.WaitUntil(3*time.Second, func() bool {
		return v.img.Get().item.Name == "02_bracket.step" && v.view3d.f3dFrame.Get() != nil
	})
	stepOpts := v.view3d.f3dOpts.Get()
	if stepOpts.UpDirection != "+Z" || !stepOpts.AmbientOcclusion {
		t.Fatalf("STEP CAD defaults not applied: %+v", stepOpts)
	}
}
