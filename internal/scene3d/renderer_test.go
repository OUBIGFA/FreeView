package scene3d

import (
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

func TestStudioShaderAndSoftwareRenderPBRMatCapChannels(t *testing.T) {
	sphere := MakePreviewSphere("Sphere", 16, 24, 1.0, 0)
	// Add polypaint + polygroup colors so every shading mode outputs distinct non-background pixels.
	for i := range sphere.Vertices {
		sphere.Vertices[i].Color = [4]float32{0.9, 0.25, 0.2, 1}
		sphere.Vertices[i].GroupColor = PolyGroupColor(uint32(i%5 + 1))
	}
	sphere.HasPolypaint = true
	sphere.HasPolyGroups = true
	// Add a simple SculptLayer delta.
	sphere.BasePositions = make([][3]float32, len(sphere.Vertices))
	deltas := make([][3]float32, len(sphere.Vertices))
	for i, v := range sphere.Vertices {
		sphere.BasePositions[i] = v.Pos
		deltas[i] = [3]float32{v.Normal[0] * 0.25, v.Normal[1] * 0.25, v.Normal[2] * 0.25}
	}
	sphere.Layers = []SculptLayer{{Name: "Inflate", Intensity: 0.5, Enabled: true, Deltas: deltas}}

	tex := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			tex.SetRGBA(x, y, color.RGBA{R: 60, G: 180, B: 220, A: 255})
		}
	}
	sc := &Scene{
		Kind:      KindZBrush,
		Format:    "ZTL",
		Meshes:    []Mesh{sphere},
		Materials: []Material{{Name: "Mat", BaseColor: [4]float32{0.8, 0.8, 0.8, 1}, Metallic: 0.2, Roughness: 0.35, Tiles: []TextureTile{{UDIM: 1001, BaseColor: tex}}}},
	}
	sc.ApplySculptLayers(0)
	sc.ComputeBoundsAndStats()
	sc.Thumbnail = tex
	sc.Gallery = []GalleryItem{{Image: tex}}
	want := cap(tex.Pix) + cap(sphere.Vertices)*64 + cap(sphere.Indices)*4 + cap(sphere.BasePositions)*12 + cap(deltas)*12
	if got := sc.RetainedBytes(); got != want {
		t.Fatalf("scene buffers including one shared texture: got %d bytes, want %d", got, want)
	}

	for _, mode := range []ShadingMode{ShadingPBR, ShadingMatCap, ShadingPolypaint, ShadingPolyGroups, ShadingAlbedo, ShadingNormal, ShadingRoughness, ShadingMetallic, ShadingHeight, ShadingAO, ShadingEmissive} {
		img, err := RenderOffscreen(sc, 64, 64, mode)
		if err != nil {
			t.Fatalf("RenderOffscreen(mode=%d): %v", mode, err)
		}
		// Center pixel must differ from #181818 background (except emissive when black).
		c := img.RGBAAt(32, 32)
		if mode != ShadingEmissive && c.R == 0x18 && c.G == 0x18 && c.B == 0x18 {
			t.Fatalf("mode %d rendered only background at center", mode)
		}
	}
}

func TestRendererBatchesMeshesAndBuildsInteractiveLOD(t *testing.T) {
	// Build 20 static meshes sharing material 0 with > 600,000 total triangles.
	var meshes []Mesh
	for i := range 20 {
		sp := MakePreviewSphere("Part", 90, 180, 0.8, 0)
		sp.Group = "GroupA"
		if i >= 10 {
			sp.Group = "GroupB"
		}
		meshes = append(meshes, sp)
	}
	sc := &Scene{
		Kind:      KindCinema4D,
		Format:    "C4D",
		Meshes:    meshes,
		Materials: []Material{{Name: "Shared", BaseColor: [4]float32{0.85, 0.75, 0.65, 1}, Roughness: 0.4}},
	}
	sc.ComputeBoundsAndStats()
	if sc.Stats.TriangleCount <= interactiveTriangleBudget {
		t.Fatalf("expected > %d triangles, got %d", interactiveTriangleBudget, sc.Stats.TriangleCount)
	}

	sw := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	defer sw.Close()
	r, err := NewRenderer(nil, sw.Device(), sc)
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	if len(r.batches) != 1 {
		t.Fatalf("batches = %d, want 1 merged material batch", len(r.batches))
	}
	if !r.HasInteractiveLOD() {
		t.Fatal("expected interactive LOD index buffer on dense scene")
	}
	var cam OrbitCamera
	cam.FrameBounds(sc.BoundsMin, sc.BoundsMax)
	r.RenderWithQuality(cam, ShadingPBR, nil, true)
	if err := sw.LastError(); err != nil {
		t.Fatalf("interactive LOD render: %v", err)
	}
	c := sw.Image().RGBAAt(32, 32)
	if c.R == 0x18 && c.G == 0x18 && c.B == 0x18 {
		t.Fatal("interactive LOD rendered only background")
	}
	r.RenderWithQuality(cam, ShadingPBR, map[string]bool{"GroupA": true, "GroupB": true}, false)
	if err := sw.LastError(); err != nil {
		t.Fatalf("hidden-group render: %v", err)
	}
	bg := sw.Image().RGBAAt(32, 32)
	if bg.R != 0x18 || bg.G != 0x18 || bg.B != 0x18 {
		t.Fatalf("expected background when all groups hidden, got %+v", bg)
	}
}
