package scene3d

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"math"
	"testing"

	"github.com/klauspost/compress/zstd"
)

// buildSyntheticBlend constructs a minimal valid .blend file (supporting both
// classic 12-byte SmallBHead8 and Blender 5.0 17-byte LargeBHead8) with:
// - TEST thumbnail (8x8 RGBA)
// - Material (MA) + PreviewImage
// - Mesh (ME) with CustomData "position" + ".corner_vert" + face_offset_indices (Blender 4/5 layout)
// - Object (OB) referencing the Mesh with a 4x4 obmat
// - Camera Object (OB type=11)
// - SDNA (DNA1) self-describing table
func buildSyntheticBlend(t *testing.T, blender5, attributes bool) []byte {
	t.Helper()
	le := binary.LittleEndian
	var buf bytes.Buffer

	writeBlock := func(code string, sdnaNr int32, oldPtr uint64, count int64, payload []byte) {
		var code4 [4]byte
		copy(code4[:], code)
		buf.Write(code4[:])
		if blender5 {
			_ = binary.Write(&buf, le, sdnaNr)
			_ = binary.Write(&buf, le, oldPtr)
			_ = binary.Write(&buf, le, int64(len(payload)))
			_ = binary.Write(&buf, le, count)
		} else {
			_ = binary.Write(&buf, le, int32(len(payload)))
			_ = binary.Write(&buf, le, oldPtr)
			_ = binary.Write(&buf, le, sdnaNr)
			_ = binary.Write(&buf, le, int32(count))
		}
		buf.Write(payload)
	}

	if blender5 {
		buf.WriteString("BLENDER17-01v0500")
	} else {
		buf.WriteString("BLENDER-v402")
	}

	// 1. TEST thumbnail (8x8 red-green gradient)
	var thumb bytes.Buffer
	_ = binary.Write(&thumb, le, int32(8))
	_ = binary.Write(&thumb, le, int32(8))
	for y := range 8 {
		for x := range 8 {
			thumb.Write([]byte{uint8(x * 32), uint8(y * 32), 180, 255})
		}
	}
	writeBlock("TEST", 0, 0, 1, thumb.Bytes())

	// Struct indices in our SDNA:
	// 0: CustomDataLayer { int type; char name[64]; void *data; } => size = 4+64+8 = 76
	// 1: CustomData { int totlayer; void *layers; } => size = 4+8 = 12
	// 2: Material { char name[64]; float r; float g; float b; float a; float metallic; float roughness; void *nodetree; void *preview; } => 64+24+16 = 104
	// 3: Mesh { char name[64]; int totvert; int totpoly; int totloop; void *face_offset_indices; CustomData vdata; CustomData ldata; void *mat; } => 64+12+8+12+12+8 = 116
	// 4: Object { char name[64]; short type; float obmat[16]; void *data; void *mat; } => 64+2+64+8+8 = 146

	// Material block at ptr 0x1000
	var matBuf bytes.Buffer
	var matName [64]byte
	copy(matName[:], "MACopper")
	matBuf.Write(matName[:])
	for _, f := range []float32{0.85, 0.45, 0.25, 1.0, 0.9, 0.25} {
		_ = binary.Write(&matBuf, le, f)
	}
	_ = binary.Write(&matBuf, le, uint64(0)) // nodetree
	_ = binary.Write(&matBuf, le, uint64(0)) // preview
	writeBlock("MA", 2, 0x1000, 1, matBuf.Bytes())

	// Material pointer array at 0x1100
	var matArr [8]byte
	le.PutUint64(matArr[:], 0x1000)
	writeBlock("DATA", 0, 0x1100, 1, matArr[:])

	// Pyramid positions (4 vertices) at 0x2000
	var posBuf bytes.Buffer
	for _, p := range [][3]float32{{0, 0, 1}, {-1, -1, 0}, {1, -1, 0}, {0, 1, 0}} {
		for _, c := range p {
			_ = binary.Write(&posBuf, le, math.Float32bits(c))
		}
	}
	writeBlock("DATA", 0, 0x2000, 4, posBuf.Bytes())

	// Corner verts (12 corners = 4 triangles) at 0x2100
	var loopBuf bytes.Buffer
	for _, idx := range []int32{0, 1, 2, 0, 2, 3, 0, 3, 1, 1, 3, 2} {
		_ = binary.Write(&loopBuf, le, idx)
	}
	writeBlock("DATA", 0, 0x2100, 12, loopBuf.Bytes())

	// Face offsets (4 faces -> 5 offsets) at 0x2200
	var foBuf bytes.Buffer
	for _, off := range []int32{0, 3, 6, 9, 12} {
		_ = binary.Write(&foBuf, le, off)
	}
	writeBlock("DATA", 0, 0x2200, 5, foBuf.Bytes())

	// vdata CustomDataLayer ("position", type 48, data=0x2000) at 0x2300
	var vLayer bytes.Buffer
	_ = binary.Write(&vLayer, le, int32(48))
	var ln [64]byte
	copy(ln[:], "position")
	vLayer.Write(ln[:])
	_ = binary.Write(&vLayer, le, uint64(0x2000))
	writeBlock("DATA", 0, 0x2300, 1, vLayer.Bytes())

	// ldata CustomDataLayer (".corner_vert", type 11, data=0x2100) at 0x2400
	var lLayer bytes.Buffer
	_ = binary.Write(&lLayer, le, int32(11))
	var cn [64]byte
	copy(cn[:], ".corner_vert")
	lLayer.Write(cn[:])
	_ = binary.Write(&lLayer, le, uint64(0x2100))
	writeBlock("DATA", 0, 0x2400, 1, lLayer.Bytes())

	// Mesh block at 0x3000
	var meBuf bytes.Buffer
	var meName [64]byte
	copy(meName[:], "MEPyramid")
	meBuf.Write(meName[:])
	_ = binary.Write(&meBuf, le, int32(4))    // totvert
	_ = binary.Write(&meBuf, le, int32(4))    // totpoly
	_ = binary.Write(&meBuf, le, int32(12))   // totloop
	_ = binary.Write(&meBuf, le, uint64(0x2200))
	// vdata
	_ = binary.Write(&meBuf, le, int32(1))
	_ = binary.Write(&meBuf, le, uint64(0x2300))
	// ldata
	_ = binary.Write(&meBuf, le, int32(1))
	_ = binary.Write(&meBuf, le, uint64(0x2400))
	// mat ptr
	_ = binary.Write(&meBuf, le, uint64(0x1100))
	if attributes {
		mesh := append([]byte{}, meBuf.Bytes()[:84]...)
		mesh = le.AppendUint64(mesh, 0x5000)
		mesh = le.AppendUint32(mesh, 2)
		for index := range 2 {
			writeBlock("ME", 3, 0x3000+uint64(index), 1, mesh)
			writeBlock("DATA", 5, 0x5000, 2, []byte{
				0, 0x51, 0, 0, 0, 0, 0, 0, 0, 0x53, 0, 0, 0, 0, 0, 0,
				0, 0x52, 0, 0, 0, 0, 0, 0, 0, 0x54, 0, 0, 0, 0, 0, 0,
			})
			writeBlock("DATA", 0, 0x5100, 1, []byte("position\x00"))
			writeBlock("DATA", 0, 0x5200, 1, []byte(".corner_vert\x00"))
			writeBlock("DATA", 6, 0x5300, 1, le.AppendUint64(nil, 0x2000))
			writeBlock("DATA", 6, 0x5400, 1, le.AppendUint64(nil, 0x2100))
			positions := append([]byte{}, posBuf.Bytes()...)
			le.PutUint32(positions, math.Float32bits(float32(index+1)))
			writeBlock("DATA", 0, 0x2000, 4, positions)
			writeBlock("DATA", 0, 0x2100, 12, loopBuf.Bytes())
			writeBlock("DATA", 0, 0x2200, 5, foBuf.Bytes())
		}
	} else {
		writeBlock("ME", 3, 0x3000, 1, meBuf.Bytes())
	}

	// Mesh Object block at 0x4000
	var obBuf bytes.Buffer
	var obName [64]byte
	copy(obName[:], "OBPyramidObj")
	obBuf.Write(obName[:])
	_ = binary.Write(&obBuf, le, int16(1)) // OB_MESH
	ident := [16]float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
	for _, f := range ident {
		_ = binary.Write(&obBuf, le, f)
	}
	_ = binary.Write(&obBuf, le, uint64(0x3000))
	_ = binary.Write(&obBuf, le, uint64(0))
	writeBlock("OB", 4, 0x4000, 1, obBuf.Bytes())
	if attributes {
		le.PutUint64(obBuf.Bytes()[130:], 0x3001)
		writeBlock("OB", 4, 0x4001, 1, obBuf.Bytes())
	}

	// Camera Object block at 0x4100
	var camBuf bytes.Buffer
	var camName [64]byte
	copy(camName[:], "OBMainCam")
	camBuf.Write(camName[:])
	_ = binary.Write(&camBuf, le, int16(11)) // OB_CAMERA
	camMat := [16]float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 3, -4, 2, 1}
	for _, f := range camMat {
		_ = binary.Write(&camBuf, le, f)
	}
	_ = binary.Write(&camBuf, le, uint64(0))
	_ = binary.Write(&camBuf, le, uint64(0))
	writeBlock("OB", 4, 0x4100, 1, camBuf.Bytes())

	// Build SDNA (DNA1)
	names := []string{
		"type", "name[64]", "*data",
		"totlayer", "*layers",
		"r", "g", "b", "a", "metallic", "roughness", "*nodetree", "*preview",
		"totvert", "totpoly", "totloop", "*face_offset_indices", "vdata", "ldata", "*mat",
		"obmat[16]", "*name", "*dna_attributes", "dna_attributes_num", "attribute_storage",
	}
	types := []string{
		"char", "short", "int", "float", "void",
		"CustomDataLayer", "CustomData", "Material", "Mesh", "Object",
		"Attribute", "AttributeArray", "AttributeStorage",
	}
	tlens := []uint16{1, 2, 4, 4, 0, 76, 12, 104, 116, 146, 16, 8, 12}
	type fieldSpec struct{ t, n uint16 }
	structs := []struct {
		typeIdx uint16
		fields  []fieldSpec
	}{
		{5, []fieldSpec{{2, 0}, {0, 1}, {4, 2}}},
		{6, []fieldSpec{{2, 3}, {4, 4}}},
		{7, []fieldSpec{{0, 1}, {3, 5}, {3, 6}, {3, 7}, {3, 8}, {3, 9}, {3, 10}, {4, 11}, {4, 12}}},
		{8, []fieldSpec{{0, 1}, {2, 13}, {2, 14}, {2, 15}, {4, 16}, {6, 17}, {6, 18}, {4, 19}}},
		{9, []fieldSpec{{0, 1}, {1, 0}, {3, 20}, {4, 2}, {4, 19}}},
		{10, []fieldSpec{{0, 21}, {4, 2}}},
		{11, []fieldSpec{{4, 2}}},
		{12, []fieldSpec{{10, 22}, {2, 23}}},
	}
	if attributes {
		names[16] = "*poly_offset_indices"
		tlens[8] = 96
		structs[3].fields = []fieldSpec{{0, 1}, {2, 13}, {2, 14}, {2, 15}, {4, 16}, {12, 24}}
	}

	var dna bytes.Buffer
	align4 := func() {
		for dna.Len()%4 != 0 {
			dna.WriteByte(0)
		}
	}
	dna.WriteString("SDNA")
	dna.WriteString("NAME")
	_ = binary.Write(&dna, le, uint32(len(names)))
	for _, s := range names {
		dna.WriteString(s)
		dna.WriteByte(0)
	}
	align4()
	dna.WriteString("TYPE")
	_ = binary.Write(&dna, le, uint32(len(types)))
	for _, s := range types {
		dna.WriteString(s)
		dna.WriteByte(0)
	}
	align4()
	dna.WriteString("TLEN")
	for _, l := range tlens {
		_ = binary.Write(&dna, le, l)
	}
	align4()
	dna.WriteString("STRC")
	_ = binary.Write(&dna, le, uint32(len(structs)))
	for _, s := range structs {
		_ = binary.Write(&dna, le, s.typeIdx)
		_ = binary.Write(&dna, le, uint16(len(s.fields)))
		for _, f := range s.fields {
			_ = binary.Write(&dna, le, f.t)
			_ = binary.Write(&dna, le, f.n)
		}
	}
	writeBlock("DNA1", 0, 0, 1, dna.Bytes())
	writeBlock("ENDB", 0, 0, 0, nil)
	return buf.Bytes()
}

func TestBlenderAttributeStorageUsesMeshLocalPointers(t *testing.T) {
	scene, err := Parse(buildSyntheticBlend(t, true, true), "pair.blend1")
	if err != nil {
		t.Fatal(err)
	}
	if scene.DefaultMode != ViewModeScene || len(scene.Meshes) != 2 || scene.Stats.TriangleCount != 8 {
		t.Fatalf("scene stats: %+v", scene.Stats)
	}
	for index, mesh := range scene.Meshes {
		if mesh.Vertices[0].Pos[0] != float32(index+1) {
			t.Fatalf("mesh %d used another object's positions: %v", index, mesh.Vertices[0].Pos)
		}
	}
}

func TestParseBlender4And5AndCompression(t *testing.T) {
	for _, tc := range []struct {
		name     string
		blender5 bool
		compress string
	}{
		{"blend4-raw", false, "raw"},
		{"blend5-largebhead-raw", true, "raw"},
		{"blend4-gzip", false, "gzip"},
		{"blend5-zstd", true, "zstd"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := buildSyntheticBlend(t, tc.blender5, false)
			payload := raw
			switch tc.compress {
			case "gzip":
				var gz bytes.Buffer
				w := gzip.NewWriter(&gz)
				_, _ = w.Write(raw)
				_ = w.Close()
				payload = gz.Bytes()
			case "zstd":
				enc, err := zstd.NewWriter(nil)
				if err != nil {
					t.Fatal(err)
				}
				payload = enc.EncodeAll(raw, nil)
				enc.Close()
			}
			sc, err := ParseBlender(payload, "scene.blend")
			if err != nil {
				t.Fatalf("ParseBlender: %v", err)
			}
			if sc.Kind != KindBlender || sc.DefaultMode != ViewModeScene {
				t.Fatalf("kind=%s mode=%s", sc.Kind, sc.DefaultMode)
			}
			if sc.Thumbnail == nil || sc.Thumbnail.Bounds().Dx() != 8 {
				t.Fatalf("expected 8x8 TEST thumbnail, got %v", sc.Thumbnail)
			}
			if len(sc.Meshes) != 1 || len(sc.Meshes[0].Vertices) != 4 || len(sc.Meshes[0].Indices) != 12 {
				t.Fatalf("unexpected mesh: %+v", sc.Meshes)
			}
			if len(sc.Materials) != 1 || sc.Materials[0].Name != "Copper" || sc.Materials[0].Metallic < 0.8 {
				t.Fatalf("unexpected material: %+v", sc.Materials)
			}
			if len(sc.Cameras) != 1 || sc.Cameras[0].Name != "MainCam" {
				t.Fatalf("unexpected cameras: %+v", sc.Cameras)
			}
			if len(sc.Gallery) < 2 {
				t.Fatalf("expected gallery items (preview + material swatch), got %d", len(sc.Gallery))
			}
			img, err := RenderOffscreen(sc, 64, 64, ShadingPBR)
			if err != nil {
				t.Fatalf("RenderOffscreen: %v", err)
			}
			if img.Bounds().Dx() != 64 {
				t.Fatalf("unexpected rendered image bounds: %v", img.Bounds())
			}
		})
	}
}
