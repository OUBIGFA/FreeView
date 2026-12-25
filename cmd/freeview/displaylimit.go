package main

import "math"

const (
	// defaultMaxDisplayBitmapSide is Direct3D 11 Feature Level 11_0+'s 2D
	// texture dimension limit, which bounds Direct2D's CreateBitmap calls.
	defaultMaxDisplayBitmapSide = 16384
	// minSafeDisplayBitmapSide is Direct3D 11 Feature Level 9_1's limit.
	// Requests within this bound never need a GPU capability query.
	minSafeDisplayBitmapSide = 2048
)

// clampBitmapSize scales w × h proportionally so neither side exceeds limit,
// keeping at least 1 pixel on each axis.
func clampBitmapSize(w, h, limit int) (int, int) {
	if limit <= 0 || w <= 0 || h <= 0 || (w <= limit && h <= limit) {
		return w, h
	}
	scale := math.Min(float64(limit)/float64(w), float64(limit)/float64(h))
	cw := min(limit, max(1, int(math.Round(float64(w)*scale))))
	ch := min(limit, max(1, int(math.Round(float64(h)*scale))))
	return cw, ch
}

func fitsDisplayBitmap(w, h, limit int) bool {
	return w > 0 && h > 0 && (limit <= 0 || (w <= limit && h <= limit))
}

func maxBitmapSideForFeatureLevel(level uint32) int {
	switch {
	case level >= 0xb000: // D3D_FEATURE_LEVEL_11_0 and newer
		return 16384
	case level >= 0xa000: // D3D_FEATURE_LEVEL_10_0 / 10_1
		return 8192
	case level >= 0x9300: // D3D_FEATURE_LEVEL_9_3
		return 4096
	default: // D3D_FEATURE_LEVEL_9_1 / 9_2
		return 2048
	}
}
