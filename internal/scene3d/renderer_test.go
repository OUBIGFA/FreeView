package scene3d

import (
	"image"
	"image/color"
	"testing"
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
