//go:build windows

package thumbs

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestBundledProviderSVGAlphaAndInvalidData(t *testing.T) {
	dir := os.Getenv("FREEVIEW_DESIGN_RUNTIME")
	if dir == "" {
		t.Skip("set FREEVIEW_DESIGN_RUNTIME to the verified upstream DLL folder")
	}
	for _, fill := range []string{"red", "none"} {
		data := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="40" height="20" fill="` + fill + `"/></svg>`)
		img, err := Provider(filepath.Join(dir, "thumb_viewer.dll"), data, 32)
		if err != nil {
			t.Fatal(err)
		}
		bundled, err := providerWithClass(filepath.Join(dir, "FreeViewDesign.dll"), data, 32, guid{0xc86cfac4, 0x676a, 0x4c90, [8]byte{0xa1, 0x98, 0x9a, 0xac, 0xa4, 0x90, 0x3f, 0x12}})
		if err != nil || !bundled.Bounds().Eq(img.Bounds()) || !bytes.Equal(bundled.Pix, img.Pix) {
			t.Fatalf("Explorer thumbnail differs from app: %v", err)
		}
		if img.Bounds().Dx() != 32 || img.Bounds().Dy() != 32 {
			t.Fatalf("aspect: %v", img.Bounds())
		}
		p := img.RGBAAt(16, 8)
		if img.RGBAAt(0, 0).A != 0 {
			t.Fatal("upstream letterbox must stay transparent")
		}
		if fill == "none" && p.A != 0 {
			t.Fatalf("lost transparent alpha: %v", p)
		}
		if fill == "red" && (p.R < 240 || p.G > 10 || p.A != 255) {
			t.Fatalf("bad pixel: %v", p)
		}
	}
	if _, err := Provider(filepath.Join(dir, "thumb_viewer.dll"), []byte("broken"), 64); err == nil {
		t.Fatal("invalid data succeeded")
	}
}
