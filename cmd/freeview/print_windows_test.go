//go:build windows

package main

import (
	"bytes"
	"image"
	"image/color"
	"testing"
)

func TestPrintPlacementAndAlpha(t *testing.T) {
	src := image.Rect(0, 0, 6000, 3000)
	area := image.Rect(20, 40, 820, 840)
	fit, target := printPlacement(src, area, 300, 300, false)
	if fit != src || target != image.Rect(20, 240, 820, 640) {
		t.Fatalf("fit %v => %v", fit, target)
	}
	fill, target := printPlacement(src, area, 300, 300, true)
	if fill != image.Rect(1500, 0, 4500, 3000) || target != area {
		t.Fatalf("fill %v => %v", fill, target)
	}
	fit, target = printPlacement(src, area, 300, 600, false)
	if fit != src || target != area {
		t.Fatalf("unequal printer resolutions %v => %v", fit, target)
	}
	pixels := image.NewRGBA(image.Rect(0, 0, 4, 1))
	pixels.SetRGBA(1, 0, color.RGBA{R: 128, G: 40, B: 15, A: 128})
	got := compositeOnWhite(pixels.SubImage(image.Rect(1, 0, 3, 1)).(*image.RGBA))
	if !bytes.Equal(got, []byte{142, 167, 255, 255, 255, 255, 255, 255}) {
		t.Fatalf("premultiplied BGRA over white: %v", got)
	}
}
