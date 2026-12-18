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
	"testing"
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
