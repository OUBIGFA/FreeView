package designpreview

import (
	"bytes"
	"encoding/hex"
	"image"
	"image/draw"
	"image/jpeg"
	"strings"
	"unicode/utf8"

	"github.com/OUBIGFA/FreeView/internal/thumbs"
)

// legacyAIThumbnail ports extract_ai_thumbnail from ai-psd-thumbnails v0.4.0,
// crates/core/src/ai.rs (MIT, Copyright (c) 2026 Tam L (teexiii)).
// Its released COM dispatcher routes every PostScript file through EPS and
// never reaches this upstream path. Reusing it here fills that entry-point gap.
// Invalid thumbnail data falls through to the original XMP/Ghostscript decoder.
func legacyAIThumbnail(data []byte, size int) *image.RGBA {
	if !bytes.HasPrefix(data, []byte("%!PS-Adobe-")) || !utf8.Valid(data) {
		return nil
	}
	text := string(data)
	_, after, ok := strings.Cut(text, "%AI_Thumbnail:")
	if !ok {
		return nil
	}
	_, after, ok = strings.Cut(after, "%%BeginData:")
	if !ok {
		return nil
	}
	_, after, ok = strings.Cut(after, "\n")
	if !ok {
		return nil
	}
	payload, _, ok := strings.Cut(after, "%%EndData")
	if !ok {
		return nil
	}
	encoded := make([]byte, 0, len(payload))
	for i := range len(payload) {
		c := payload[i]
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' {
			encoded = append(encoded, c)
		}
	}
	// The upstream iterator accepts a final single hex digit as one byte.
	decoded := make([]byte, hex.DecodedLen(len(encoded))+len(encoded)%2)
	even := len(encoded) &^ 1
	if _, err := hex.Decode(decoded, encoded[:even]); err != nil {
		return nil
	}
	if even < len(encoded) {
		var pair = [2]byte{'0', encoded[even]}
		hex.Decode(decoded[even/2:], pair[:])
	}
	if len(decoded) < 3 {
		return nil
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(decoded))
	if err != nil || int64(config.Width)*int64(config.Height) > 64<<20 {
		return nil
	}
	img, err := jpeg.Decode(bytes.NewReader(decoded))
	if err != nil {
		return nil
	}
	rgba := image.NewRGBA(img.Bounds())
	draw.Draw(rgba, rgba.Rect, img, img.Bounds().Min, draw.Src)
	return thumbs.Image(rgba, size)
}
