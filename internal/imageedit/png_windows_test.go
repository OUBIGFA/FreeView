package imageedit

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func TestEditorAndBatchPNGMatchFinPNG(t *testing.T) {
	engine, err := finPNGPath()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("TMP", dir)
	src := image.NewRGBA(image.Rect(0, 0, 256, 64))
	for y := range src.Rect.Dy() {
		for x := range src.Rect.Dx() {
			src.SetRGBA(x, y, color.RGBA{R: byte(x % 113), G: byte(y), A: 128})
		}
	}
	got, err := Encode(src, "png", 0)
	if err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("temporary files left after export: %v, %v", files, err)
	}
	// Give the CLI an independently encoded reference containing the same pixels.
	var input bytes.Buffer
	if err := png.Encode(&input, src); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "source.png"), input.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(engine, "-o2", "--verify", "source.png", "--out", "reference.png")
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(dir, "reference.png"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) || bytes.Equal(got, input.Bytes()) {
		t.Fatalf("PNG export differs from FinPNG or kept the Go encoding (got %d bytes, FinPNG %d, Go %d)", len(got), len(want), input.Len())
	}
}
