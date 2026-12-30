//go:build !windows

package imageedit

import (
	"bytes"
	"image"
	"image/png"
)

// The bundled CLI is part of the Windows application only.
func encodePNG(src *image.RGBA) ([]byte, error) {
	var out bytes.Buffer
	err := png.Encode(&out, src)
	return out.Bytes(), err
}
