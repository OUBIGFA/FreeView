package scene3d

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"unicode/utf16"
)

func makePNGBytes(t *testing.T, w, h int, c color.RGBA) []byte {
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

func TestParseCinema4DThumbnailMaterialSpheresTexAuditAnd3D(t *testing.T) {
	dir := t.TempDir()
	texDir := filepath.Join(dir, "tex")
	if err := os.MkdirAll(texDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Present external texture in tex/
	if err := os.WriteFile(filepath.Join(texDir, "wood_albedo.png"), makePNGBytes(t, 32, 32, color.RGBA{180, 120, 60, 255}), 0o644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	le := binary.LittleEndian
	buf.WriteString("C4DC4D2025\x00\x00\x00\x00")
	// Embedded scene thumbnail PNG (64x48)
	buf.Write(makePNGBytes(t, 64, 48, color.RGBA{40, 120, 200, 255}))
	// Embedded material preview sphere PNG (32x32)
	buf.Write(makePNGBytes(t, 32, 32, color.RGBA{200, 70, 50, 255}))
	// External tex/ references (one present, one missing)
	buf.WriteString("\x00tex/wood_albedo.png\x00")
	buf.WriteString("\x00tex/missing_bump.png\x00")
	// Embedded 3D polygon object
	buf.WriteString("C4DM")
	_ = binary.Write(&buf, le, uint32(len("TableTop")))
	buf.WriteString("TableTop")
	_ = binary.Write(&buf, le, uint32(4)) // verts
	for _, p := range [][3]float32{{-1, 0, -1}, {1, 0, -1}, {1, 0, 1}, {-1, 0, 1}} {
		for _, c := range p {
			_ = binary.Write(&buf, le, math.Float32bits(c))
		}
	}
	_ = binary.Write(&buf, le, uint32(1)) // hasUV
	for _, uv := range [][2]float32{{0, 0}, {1, 0}, {1, 1}, {0, 1}} {
		_ = binary.Write(&buf, le, math.Float32bits(uv[0]))
		_ = binary.Write(&buf, le, math.Float32bits(uv[1]))
	}
	_ = binary.Write(&buf, le, uint32(2)) // tris
	for _, idx := range []uint32{0, 1, 2, 0, 2, 3} {
		_ = binary.Write(&buf, le, idx)
	}

	c4dPath := filepath.Join(dir, "studio.c4d")
	if err := os.WriteFile(c4dPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	sc, err := Parse(buf.Bytes(), c4dPath)
	if err != nil {
		t.Fatalf("Parse(c4d): %v", err)
	}
	if sc.Kind != KindCinema4D || sc.Version != "Cinema 4D 2025" {
		t.Fatalf("kind=%s ver=%q", sc.Kind, sc.Version)
	}
	if sc.Thumbnail == nil || sc.Thumbnail.Bounds().Dx() != 64 {
		t.Fatalf("expected 64x48 embedded thumbnail, got %v", sc.Thumbnail)
	}
	if len(sc.Meshes) != 1 || sc.Meshes[0].Name != "TableTop" {
		t.Fatalf("unexpected meshes: %+v", sc.Meshes)
	}
	if sc.Stats.ExternalRefCount != 2 || sc.Stats.MissingRefCount != 1 {
		t.Fatalf("expected 2 tex refs (1 missing), got stats=%+v refs=%+v", sc.Stats, sc.ExternalRefs)
	}
	if len(sc.Gallery) < 2 {
		t.Fatalf("expected thumbnail + material sphere/texture gallery items, got %d", len(sc.Gallery))
	}
	// An archive entry carries only a name. Its tex/ must not fall back to
	// files in the application's working directory.
	t.Chdir(dir)
	archived, err := Parse(buf.Bytes(), "studio.c4d")
	if err != nil || archived.Stats.MissingRefCount != 2 {
		t.Fatalf("archive texture references: scene=%v err=%v", archived, err)
	}
	if _, err := RenderOffscreen(sc, 64, 64, ShadingPBR); err != nil {
		t.Fatalf("RenderOffscreen(c4d): %v", err)
	}
}

func TestNoPlaceholderForUnreadableScenes(t *testing.T) {
	for _, name := range []string{"empty.ztl", "empty.c4d", "empty.spp"} {
		if _, err := Parse(make([]byte, 128), name); err != ErrNoPreview {
			t.Errorf("%s: got %v, want no preview", name, err)
		}
	}
}

func TestNativeProjectWithoutMeshShowsSavedPreview(t *testing.T) {
	preview := makePNGBytes(t, 48, 32, color.RGBA{70, 102, 113, 255})
	for _, name := range []string{"Project.C4D", "Project.SPP", "Sculpt.ZPR", "Sculpt.ZTL"} {
		data := append(make([]byte, 100), preview...)
		data = append(data, makePNGBytes(t, 20, 20, color.RGBA{50, 0, 222, 255})...)
		scene, err := Parse(data, name)
		if err != nil {
			t.Fatal(name, err)
		}
		if scene.DefaultMode != ViewModeThumbnail || scene.Thumbnail.Bounds().Dx() != 48 ||
			len(scene.Meshes) != 0 || slices.Contains(scene.AvailableModes, ViewModeScene) {
			t.Errorf("%s: modes %v, meshes %d", name, scene.AvailableModes, len(scene.Meshes))
		}
	}
}

func TestCinema4DCachedPolygonReplacesSourcePrimitive(t *testing.T) {
	var file bytes.Buffer
	file.WriteString("QC4DC4D6")
	write := func(value any) {
		if err := binary.Write(&file, binary.BigEndian, value); err != nil {
			t.Fatal(err)
		}
	}
	object := func(kind uint32, name string) {
		text := utf16.Encode([]rune(name))
		file.WriteByte(0x82)
		write(uint32(len(text) * 2))
		write(text)
		for _, value := range []uint32{0, 1, 0} {
			file.WriteByte(15)
			write(value)
		}
		file.WriteByte(0x80)
		write(uint32(14))
		file.Write([]byte{1, 0, 1, 0xad, 0xf0, 0, 0, 0, 0, 15})
		write(kind)
	}
	transform := func(horizontal float64) {
		file.Write([]byte{1, 0, 1, 0xad, 0xe4, 0, 0, 0, 10})
		for _, vector := range [][3]float64{{horizontal, 0, 0}, {1, 1, 1}, {}} {
			file.WriteByte(0x17)
			write(vector)
		}
	}
	file.Write([]byte{1, 0, 1, 0xad, 0xe2, 15, 0, 0, 4, 0x4c, 15, 0, 0, 0, 23, 23})
	write([3]float64{10, 2, 3})
	object(5159, "变形")
	transform(0)
	primitive, err := Parse(file.Bytes(), "sample.c4d")
	if err != nil || primitive.Stats.TriangleCount != 12 || primitive.BoundsMin[0] != -5 {
		t.Fatalf("primitive: %v, %v", primitive, err)
	}
	file.Write([]byte{15, 0x80, 0, 0, 0, 15, 0, 0, 0x13, 0xec, 1, 0, 15, 0x46, 0x83, 0, 0, 0, 0})
	file.Write([]byte{1, 0, 1, 0xad, 0xe2})
	object(5100, "变形")
	file.Write([]byte{1, 0, 0, 0x15, 0xe4, 0, 0, 0, 0, 15})
	write(uint32(1))
	for _, corner := range []uint32{0, 1, 2, 3} {
		file.Write([]byte{0x8c, 0, 0, 0, 5, 3})
		write(corner)
	}
	file.Write([]byte{1, 0, 0, 0x15, 0xe0, 0, 0, 0, 0, 15})
	write(uint32(4))
	for _, plane := range [][4]float64{{0, 1, 1, 0}, {0, 0, 2, 2}, {0, 0, 1, 1}} {
		file.Write([]byte{0x8c, 0, 0, 0, 33, 6})
		write(plane)
	}
	transform(5)
	scene, err := Parse(file.Bytes(), "sample.c4d")
	if err != nil {
		t.Fatal(err)
	}
	if scene.DefaultMode != ViewModeScene || !slices.Equal(scene.AvailableModes, []ViewMode{ViewModeScene}) ||
		scene.Thumbnail == nil || len(scene.Meshes) != 1 || scene.Stats.TriangleCount != 2 ||
		scene.Meshes[0].Name != "变形" || scene.BoundsMin != [3]float32{5, 0, -1} || scene.BoundsMax != [3]float32{6, 2, 0} {
		t.Fatalf("cached geometry: %+v, bounds %v - %v", scene.Stats, scene.BoundsMin, scene.BoundsMax)
	}
}

func TestScanC4DTextureRefsASCIIAndUTF16(t *testing.T) {
	var buf bytes.Buffer
	buf.Write([]byte{0, 0, 0})
	buf.WriteString("tex/body_albedo.png")
	buf.WriteByte(0)
	for _, r := range utf16.Encode([]rune("tex/coat_roughness.jpeg")) {
		_ = binary.Write(&buf, binary.LittleEndian, r)
	}
	buf.Write([]byte{0, 0})
	for _, r := range utf16.Encode([]rune("tex/studio_light.hdr")) {
		_ = binary.Write(&buf, binary.BigEndian, r)
	}
	buf.Write([]byte{0, 0})

	got := scanC4DTextureRefs(buf.Bytes(), nil)
	want := []string{
		"tex/body_albedo.png",
		"tex/coat_roughness.jpeg",
		"tex/studio_light.hdr",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("scanC4DTextureRefs = %v, want %v", got, want)
	}
}
