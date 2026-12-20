package scene3d

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

func wrapZBlock(typ uint16, payload []byte) []byte {
	var buf bytes.Buffer
	le := binary.LittleEndian
	total := uint32(10 + len(payload) + 4)
	_ = binary.Write(&buf, le, zbrushBlockStart)
	_ = binary.Write(&buf, le, typ)
	_ = binary.Write(&buf, le, total)
	buf.Write(payload)
	_ = binary.Write(&buf, le, zbrushBlockEnd)
	return buf.Bytes()
}

func encodeZBrushPlanarRLE(r, g, b uint8, w, h int) []byte {
	var out []byte
	plane := w * h
	for _, val := range []uint8{r, g, b} {
		rem := plane
		for rem > 0 {
			run := min(rem, 127)
			out = append(out, uint8(run), val)
			rem -= run
		}
	}
	return out
}

func TestZBrushPlanarSubTools(t *testing.T) {
	order := binary.LittleEndian
	array := func(stride int, values []uint32) []byte {
		var raw bytes.Buffer
		if err := binary.Write(&raw, order, values); err != nil {
			t.Fatal(err)
		}
		count := raw.Len() / stride
		header := make([]byte, 18)
		order.PutUint32(header, 1024)
		order.PutUint32(header[4:], uint32(stride))
		header[8], header[17] = 1, 1
		order.PutUint32(header[9:], uint32(count))
		order.PutUint32(header[13:], uint32(count))
		chunkSize := 2 * stride
		slots := (raw.Len()+chunkSize-1)/chunkSize + 1
		packed := make([]byte, 20+4*slots)
		order.PutUint32(packed, uint32(raw.Len()))
		order.PutUint32(packed[4:], uint32(stride)*65537)
		order.PutUint32(packed[8:], 1)
		order.PutUint32(packed[12:], uint32(chunkSize))
		order.PutUint32(packed[16:], uint32(slots))
		for part := range slots - 1 {
			chunk := raw.Next(chunkSize)
			order.PutUint32(packed[20+part*4:], uint32(5+len(chunk)))
			packed = append(packed, 1, 0, 0, 0, byte(256-len(chunk)))
			for column := range stride {
				for offset := column; offset < len(chunk); offset += stride {
					packed = append(packed, chunk[offset])
				}
			}
		}
		return wrapZBlock(4, append(header, wrapZBlock(6, packed)...))
	}
	one := math.Float32bits(1)
	points := array(12, []uint32{0, 0, 0, one, 0, 0, one, one, 0, 0, one, 0, one, one, one})
	faces := array(16, []uint32{0, 1, 2, 3, 0, 2, 4, math.MaxUint32})
	tool := append(wrapZBlock(75, points), wrapZBlock(18, faces)...)
	data := append(make([]byte, 0x5c), wrapZBlock(12, []byte("\x00\x00Mask\x00"))...)
	data = append(data, wrapZBlock(11, tool)...)
	for _, name := range []string{"project.zpr", "tool.ztl"} {
		scene, err := Parse(data, name)
		if err != nil {
			t.Fatal(err)
		}
		if scene.DefaultMode != ViewModeScene || len(scene.Meshes) != 1 || scene.Meshes[0].Name != "Mask" ||
			scene.Stats.VertexCount != 5 || scene.Stats.TriangleCount != 3 || scene.BoundsMin != [3]float32{0, -1, -1} {
			t.Fatalf("%s: %+v, bounds %v", name, scene.Stats, scene.BoundsMin)
		}
	}
	if _, err := Parse(data[:len(data)-12], "truncated.ztl"); err != ErrNoPreview {
		t.Fatalf("truncated SubTool returned %v", err)
	}
}

func TestParseZBrushAll11FormatsPolypaintPolyGroupsLayersMatCap(t *testing.T) {
	le := binary.LittleEndian
	// Build a realistic ZTL container with:
	// - 0x5C header (copyright + version "20250001")
	// - Planar RLE 96x96 thumbnail sub-block (type 0x05)
	// - SubTool name block (0x0C) "HeroHead"
	// - Mesh block (type 92) with Polypaint + PolyGroups
	// - Sculpt Layer block (type 3) "Smile"
	var file bytes.Buffer
	hdr := make([]byte, 0x5c)
	copy(hdr[0:], "ZBrush File. Copyright Pixologic")
	copy(hdr[0x4c:], "LTZ ")
	copy(hdr[0x54:], "20250001")
	file.Write(hdr)

	// RLE thumbnail block (type 0x05, 28 byte header + RLE)
	var thumbPayload bytes.Buffer
	_ = binary.Write(&thumbPayload, le, uint32(96*96*3))
	thumbPayload.Write(make([]byte, 24))
	thumbPayload.Write(encodeZBrushPlanarRLE(200, 120, 80, 96, 96))
	file.Write(wrapZBlock(0x05, thumbPayload.Bytes()))

	// SubTool name block
	var namePayload bytes.Buffer
	_ = binary.Write(&namePayload, le, uint16(0))
	namePayload.WriteString("HeroHead\x00")
	file.Write(wrapZBlock(0x0c, namePayload.Bytes()))

	// Mesh block (4-vertex tetrahedron with Polypaint + 2 PolyGroups)
	var zmsh bytes.Buffer
	zmsh.WriteString("ZMSH")
	_ = binary.Write(&zmsh, le, uint32(3)) // hasPolypaint | hasPolyGroups
	_ = binary.Write(&zmsh, le, uint32(4)) // verts
	_ = binary.Write(&zmsh, le, uint32(4)) // tris
	for _, p := range [][3]float32{{0, 1, 0}, {-1, -1, 1}, {1, -1, 1}, {0, -1, -1}} {
		for _, c := range p {
			_ = binary.Write(&zmsh, le, math.Float32bits(c))
		}
	}
	for _, idx := range []uint32{0, 1, 2, 0, 2, 3, 0, 3, 1, 1, 3, 2} {
		_ = binary.Write(&zmsh, le, idx)
	}
	// Polypaint RGBA per vertex
	zmsh.Write([]byte{
		240, 80, 60, 255,
		60, 200, 80, 255,
		60, 120, 240, 255,
		220, 200, 60, 255,
	})
	// PolyGroup IDs per vertex (2 distinct groups)
	for _, g := range []uint32{1, 1, 2, 2} {
		_ = binary.Write(&zmsh, le, g)
	}
	file.Write(wrapZBlock(92, zmsh.Bytes()))

	// Sculpt Layer block ("Smile", intensity 0.75)
	var zlyr bytes.Buffer
	zlyr.WriteString("ZLYR")
	_ = binary.Write(&zlyr, le, math.Float32bits(0.75))
	_ = binary.Write(&zlyr, le, uint32(len("Smile")))
	zlyr.WriteString("Smile")
	_ = binary.Write(&zlyr, le, uint32(4))
	for _, d := range [][3]float32{{0, 0.4, 0}, {0, 0, 0}, {0, 0, 0}, {0, 0, 0}} {
		for _, c := range d {
			_ = binary.Write(&zlyr, le, math.Float32bits(c))
		}
	}
	file.Write(wrapZBlock(3, zlyr.Bytes()))

	sc, err := ParseZBrush(file.Bytes(), "sculpt.ztl")
	if err != nil {
		t.Fatalf("ParseZBrush(ztl): %v", err)
	}
	if sc.Thumbnail == nil || sc.Thumbnail.Bounds().Dx() != 96 {
		t.Fatalf("expected 96x96 RLE thumbnail, got %v", sc.Thumbnail)
	}
	if c := sc.Thumbnail.RGBAAt(10, 10); c.R != 200 || c.G != 120 || c.B != 80 {
		t.Fatalf("unexpected RLE thumbnail color: %+v", c)
	}
	if len(sc.Meshes) != 1 || sc.Meshes[0].Name != "HeroHead" {
		t.Fatalf("unexpected SubTools: %+v", sc.Meshes)
	}
	m := &sc.Meshes[0]
	if !m.HasPolypaint || !m.HasPolyGroups || m.PolyGroupCount != 2 {
		t.Fatalf("polypaint=%v polygroups=%v count=%d", m.HasPolypaint, m.HasPolyGroups, m.PolyGroupCount)
	}
	if len(m.Layers) != 1 || m.Layers[0].Name != "Smile" {
		t.Fatalf("layers = %+v", m.Layers)
	}
	// Verify initial layer intensity (0.75 * 0.4 = +0.30 on vertex 0 Y)
	if math.Abs(float64(m.Vertices[0].Pos[1]-1.3)) > 1e-4 {
		t.Fatalf("deformed vertex 0 Y = %f, want 1.3", m.Vertices[0].Pos[1])
	}
	// Move slider to 0.0 and verify deformation reverts to base 1.0
	m.Layers[0].Intensity = 0
	sc.ApplySculptLayers(0)
	if math.Abs(float64(m.Vertices[0].Pos[1]-1.0)) > 1e-4 {
		t.Fatalf("reverted vertex 0 Y = %f, want 1.0", m.Vertices[0].Pos[1])
	}

	// Render MatCap, Polypaint, and PolyGroups views
	for _, mode := range []ShadingMode{ShadingMatCap, ShadingPolypaint, ShadingPolyGroups} {
		if _, err := RenderOffscreen(sc, 64, 64, mode); err != nil {
			t.Fatalf("RenderOffscreen(%d): %v", mode, err)
		}
	}

	// Verify all 11 ZBrush family formats (including .zmt 3D MatCap sphere)
	zmtData := make([]byte, 0x5c)
	copy(zmtData, "ZBrush Material")
	zmtData = append(zmtData, wrapZBlock(0x05, thumbPayload.Bytes())...)
	for _, ext := range ZBrushExtensions {
		s, err := ParseZBrush(zmtData, "asset"+ext)
		if err != nil {
			t.Fatalf("ParseZBrush(%s): %v", ext, err)
		}
		if ext == ".ztl" || ext == ".zpr" {
			if len(s.Meshes) != 0 || s.DefaultMode != ViewModeThumbnail || s.Thumbnail == nil {
				t.Fatalf("%s without a model should show its saved preview", ext)
			}
			continue
		}
		if s.Kind != KindZBrush || s.MatCap == nil || len(s.Meshes) == 0 {
			t.Fatalf("ParseZBrush(%s) incomplete", ext)
		}
		if ext == ".zmt" && s.DefaultShading != ShadingMatCap {
			t.Fatalf(".zmt default shading = %d, want MatCap", s.DefaultShading)
		}
	}
}
