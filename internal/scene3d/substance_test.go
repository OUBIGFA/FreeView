package scene3d

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"

	"github.com/pierrec/lz4/v4"
	"github.com/scigolib/hdf5"
)

func buildQVariantTexBlob(w, h int, glFmt int, rawPixels []byte) []byte {
	var buf bytes.Buffer
	be := binary.BigEndian
	writeQStr := func(s string) {
		u16 := utf16.Encode([]rune(s))
		_ = binary.Write(&buf, be, uint32(len(u16)*2))
		for _, c := range u16 {
			_ = binary.Write(&buf, be, c)
		}
	}
	// Map of 5 entries: width, height, bufferSize, internalFormat, compression
	_ = binary.Write(&buf, be, uint32(5))
	writeInt := func(k string, v int32) {
		writeQStr(k)
		_ = binary.Write(&buf, be, uint32(2)) // QVariant Int
		buf.WriteByte(0)                      // not null
		_ = binary.Write(&buf, be, v)
	}
	writeInt("width", int32(w))
	writeInt("height", int32(h))
	writeInt("bufferSize", int32(len(rawPixels)))
	writeInt("internalFormat", int32(glFmt))
	writeQStr("compression")
	_ = binary.Write(&buf, be, uint32(10)) // QString
	buf.WriteByte(0)
	writeQStr("lz4")

	dst := make([]byte, lz4.CompressBlockBound(len(rawPixels)))
	n, err := lz4.CompressBlock(rawPixels, dst, nil)
	if err != nil {
		panic(err)
	}
	buf.Write(dst[:n])
	return buf.Bytes()
}

func buildSyntheticAssbin(matUID uint64, matName string) []byte {
	le := binary.LittleEndian
	var body bytes.Buffer
	// scene flags (4)
	_ = binary.Write(&body, le, uint32(0))
	// minimal root node chunk (u64 size = 8)
	_ = binary.Write(&body, le, uint64(8))
	// 1 mesh
	_ = binary.Write(&body, le, uint32(1))

	var mesh bytes.Buffer
	name := "BodyMesh"
	_ = binary.Write(&mesh, le, uint32(len(name)))
	mesh.WriteString(name)
	_ = binary.Write(&mesh, le, uint32(4))           // triangle primitive
	_ = binary.Write(&mesh, le, uint32(0))           // material 0
	_ = binary.Write(&mesh, le, uint32(0x1|0x2|0x100)) // pos | normals | uv0
	// 6 verts: 2 triangles (tri 0 in UDIM 1001 u in [0,1], tri 1 in UDIM 1002 u in [1,2])
	positions := [][3]float32{
		{-1, -1, 0}, {0, -1, 0}, {0, 1, 0},
		{0, -1, 0}, {1, -1, 0}, {1, 1, 0},
	}
	_ = binary.Write(&mesh, le, uint32(len(positions)))
	for _, p := range positions {
		for _, c := range p {
			_ = binary.Write(&mesh, le, math.Float32bits(c))
		}
	}
	// normals
	_ = binary.Write(&mesh, le, uint32(len(positions)))
	for range positions {
		for _, c := range [3]float32{0, 0, 1} {
			_ = binary.Write(&mesh, le, math.Float32bits(c))
		}
	}
	// uv0 (component count + vec3 array)
	_ = binary.Write(&mesh, le, uint32(2))
	_ = binary.Write(&mesh, le, uint32(len(positions)))
	uvs := [][3]float32{
		{0.1, 0.1, 0}, {0.9, 0.1, 0}, {0.5, 0.9, 0},
		{1.1, 0.1, 0}, {1.9, 0.1, 0}, {1.5, 0.9, 0},
	}
	for _, u := range uvs {
		for _, c := range u {
			_ = binary.Write(&mesh, le, math.Float32bits(c))
		}
	}
	// 2 triangle faces
	_ = binary.Write(&mesh, le, uint32(2))
	for _, f := range [][3]uint32{{0, 1, 2}, {3, 4, 5}} {
		_ = binary.Write(&mesh, le, uint32(1)) // poly start
		_ = binary.Write(&mesh, le, uint32(3)) // 3 indices
		_ = binary.Write(&mesh, le, f[0])
		_ = binary.Write(&mesh, le, f[1])
		_ = binary.Write(&mesh, le, f[2])
	}
	// write mesh chunk (u64 size incl 8-byte header)
	_ = binary.Write(&body, le, uint64(8+mesh.Len()))
	body.Write(mesh.Bytes())

	// Material properties: ?mat.name and $mat.uid
	body.WriteString("?mat.name")
	_ = binary.Write(&body, le, uint32(0))
	_ = binary.Write(&body, le, uint32(0))
	_ = binary.Write(&body, le, uint32(3))
	_ = binary.Write(&body, le, uint32(4+len(matName)))
	_ = binary.Write(&body, le, uint32(len(matName)))
	body.WriteString(matName)

	body.WriteString("$mat.uid")
	_ = binary.Write(&body, le, uint32(0))
	_ = binary.Write(&body, le, uint32(0))
	_ = binary.Write(&body, le, uint32(5))
	_ = binary.Write(&body, le, uint32(8))
	_ = binary.Write(&body, le, matUID)

	var out bytes.Buffer
	header := make([]byte, 512)
	copy(header, "ASSIMP.binary-dump")
	out.Write(header)
	_ = binary.Write(&out, le, uint64(8+body.Len()))
	out.Write(body.Bytes())
	return out.Bytes()
}

func TestSubstanceRecoversEmbeddedSceneBeforePreview(t *testing.T) {
	preview := makePNGBytes(t, 32, 32, color.RGBA{160, 40, 100, 255})
	data := append(append([]byte{}, sppHDF5Magic...), preview...)
	dump := buildSyntheticAssbin(1, "Panel")
	scene, err := Parse(append(data, dump...), "project.SPP")
	if err != nil {
		t.Fatal(err)
	}
	if scene.DefaultMode != ViewModeScene || scene.Stats.VertexCount != 6 || scene.Stats.TriangleCount != 2 {
		t.Fatalf("expected the embedded model, got %+v", scene.Stats)
	}
	for _, invalid := range [][]byte{dump[:len(dump)-1], bytes.Repeat(dump, 2)} {
		scene, err := Parse(append(data, invalid...), "project.spp")
		if err != nil || scene.DefaultMode != ViewModeThumbnail || len(scene.Meshes) != 0 {
			t.Fatalf("expected a saved preview, got %v, %v", scene, err)
		}
	}
}

func TestParseSubstanceMultiUDIMSPPAndPresets(t *testing.T) {
	tmp := t.TempDir()
	sppPath := filepath.Join(tmp, "hero.spp")
	fw, err := hdf5.CreateForWrite(sppPath, hdf5.CreateTruncate)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = fw.Close()
		}
	}()
	const matUID uint64 = 424242
	hash1001 := sppHashCombine(0, 0)
	hash1002 := sppHashCombine(1, 0)
	for _, grp := range []string{
		"/paint",
		"/texture-cache",
		fmt.Sprintf("/texture-cache/%d", matUID),
		fmt.Sprintf("/texture-cache/%d/1", matUID),
		fmt.Sprintf("/texture-cache/%d/1/%d", matUID, hash1001),
		fmt.Sprintf("/texture-cache/%d/1/%d", matUID, hash1002),
	} {
		if _, err := fw.CreateGroup(grp); err != nil {
			t.Fatalf("CreateGroup %s: %v", grp, err)
		}
	}
	writeBytes := func(dsPath string, payload []byte) {
		ds, err := fw.CreateDataset(dsPath, hdf5.Uint8, []uint64{uint64(len(payload))})
		if err != nil {
			t.Fatalf("CreateDataset %s: %v", dsPath, err)
		}
		if err := ds.Write(payload); err != nil {
			t.Fatalf("Write %s: %v", dsPath, err)
		}
	}

	writeBytes("/projectsettings.ini", []byte("version=12.1.0\n"))
	writeBytes("/paint/scene.assbin", buildSyntheticAssbin(matUID, "ArmorSet"))

	// Two UDIM tiles: 1001 (red) and 1002 (blue) + roughness channel on 1001
	tile1001 := bytes.Repeat([]byte{220, 40, 40, 255}, 4*4)
	tile1002 := bytes.Repeat([]byte{40, 90, 230, 255}, 4*4)
	rough1001 := bytes.Repeat([]byte{90, 255}, 4*4)
	writeBytes(fmt.Sprintf("/texture-cache/%d/1/%d/1", matUID, hash1001), buildQVariantTexBlob(4, 4, 0x8C43, tile1001))
	writeBytes(fmt.Sprintf("/texture-cache/%d/1/%d/128", matUID, hash1001), buildQVariantTexBlob(4, 4, 0x822B, rough1001))
	writeBytes(fmt.Sprintf("/texture-cache/%d/1/%d/1", matUID, hash1002), buildQVariantTexBlob(4, 4, 0x8C43, tile1002))

	closed = true
	if err := fw.Close(); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(sppPath)
	if err != nil {
		t.Fatal(err)
	}
	sc, err := ParseSubstance(raw, sppPath)
	if err != nil {
		t.Fatalf("ParseSubstance: %v", err)
	}
	if sc.Version != "Substance 3D Painter 12.1.0" {
		t.Fatalf("version = %q", sc.Version)
	}
	if len(sc.TextureSets) != 1 || sc.TextureSets[0] != "ArmorSet" {
		t.Fatalf("textureSets = %v", sc.TextureSets)
	}
	if len(sc.Materials) != 1 || len(sc.Materials[0].Tiles) != 2 {
		t.Fatalf("expected 2 UDIM tiles, got %+v", sc.Materials)
	}
	if sc.Stats.UDIMCount != 2 || len(sc.Meshes) != 2 {
		t.Fatalf("expected 2 UDIM-split meshes, got stats=%+v meshes=%d", sc.Stats, len(sc.Meshes))
	}
	// Verify channel solo renders cleanly for both Albedo and Roughness.
	for _, m := range []ShadingMode{ShadingPBR, ShadingAlbedo, ShadingRoughness} {
		if _, err := RenderOffscreen(sc, 64, 64, m); err != nil {
			t.Fatalf("RenderOffscreen(%d): %v", m, err)
		}
	}

	// Verify all other 5 Substance formats (.spt, .spsm, .spmsk, .sppr, .spexp) parse cleanly.
	for _, ext := range []string{".spt", ".spsm", ".spmsk", ".sppr", ".spexp"} {
		preset := []byte(`{"preset":"test"}`)
		if _, err := ParseSubstance(preset, "sample"+ext); err != ErrNoPreview {
			t.Fatalf("preset without visual data (%s): %v", ext, err)
		}
		preset = append(preset, makePNGBytes(t, 16, 16, color.RGBA{220, 40, 40, 255})...)
		s, err := ParseSubstance(preset, "sample"+ext)
		if err != nil {
			t.Fatalf("ParseSubstance(%s): %v", ext, err)
		}
		if s.Kind != KindSubstance || len(s.Meshes) == 0 || s.Thumbnail == nil || s.DefaultMode != ViewModeThumbnail {
			t.Fatalf("ParseSubstance(%s) produced empty scene", ext)
		}
	}
}
