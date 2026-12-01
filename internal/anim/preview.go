package anim

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"
	"image/gif"
)

// Preview reads only the first composited frame. Browsing never waits for the
// full animation or starts a second native player before controls can use it.
func Preview(data []byte, maxBytes int) (img *image.RGBA, err error) {
	defer func() {
		if recover() != nil {
			img, err = nil, errors.New("anim: damaged first frame")
		}
	}()
	if bytes.HasPrefix(data, gifSignature) {
		c, err := gif.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		if err := checkBudget(c.Width, c.Height, 2, maxBytes); err != nil {
			return nil, err
		}
		m, err := gif.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		canvas := image.NewRGBA(image.Rect(0, 0, c.Width, c.Height))
		draw.Draw(canvas, m.Bounds(), m, m.Bounds().Min, draw.Over)
		return canvas, nil
	}
	if bytes.HasPrefix(data, pngSignature) {
		a, err := decodeAPNG(context.Background(), data, maxBytes, true)
		if err != nil {
			return nil, err
		}
		return a.Frames[0].Image, nil
	}
	return WebPPreview(data, maxBytes)
}
