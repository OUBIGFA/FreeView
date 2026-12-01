package picture

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/blezek/tga"
	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
)

// Metadata cache entries must not own expanded pixels, including the codecs
// that previously decoded eagerly. Display decoding retains alpha and dimensions.
func TestPrepareAndDisplayAcrossCodecFamilies(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 16, 8))
	for y := range 8 {
		for x := range 16 {
			m.SetNRGBA(x, y, color.NRGBA{80, 120, 200, 128})
		}
	}
	encode := func(fn func(*bytes.Buffer) error) []byte {
		var b bytes.Buffer
		if err := fn(&b); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	files := map[string][]byte{
		"a.png":  encode(func(b *bytes.Buffer) error { return png.Encode(b, m) }),
		"a.bmp":  encode(func(b *bytes.Buffer) error { return bmp.Encode(b, m) }),
		"a.tiff": encode(func(b *bytes.Buffer) error { return tiff.Encode(b, m, nil) }),
		"a.tga":  encode(func(b *bytes.Buffer) error { return tga.Encode(b, m) }),
		"a.qoi":  qoiFile(m),
		"a.psd":  psdFile(16, 8, color.RGBA{80, 120, 200, 255}, nil),
		"a.hdr":  hdrFile(t, 16, 8, func(x, y int) float64 { return .25 }),
		"a.exr":  exrFile(t, 16, 8, .4, .2, .1, 1),
		"a.ico":  icoOf(t, m),
		"a.dds":  ddsBC1(),
	}
	// PSB differs by the version and 64-bit layer/mask section length.
	psb := append([]byte{}, files["a.psd"]...)
	binary.BigEndian.PutUint16(psb[4:6], 2)
	psb = append(append(append([]byte{}, psb[:34]...), 0, 0, 0, 0), psb[34:]...)
	files["a.psb"] = psb
	for name, data := range files {
		t.Run(name, func(t *testing.T) {
			p, err := Prepare(data, name)
			if err != nil {
				t.Fatal(err)
			}
			if p.Pixels != nil || !bytes.Equal(p.Data, data) {
				t.Fatal("metadata cache expanded or replaced source pixels")
			}
			full, err := DecodeDisplay(p, p.Width, p.Height)
			if err != nil {
				t.Fatal(err)
			}
			fit, err := DecodeDisplay(p, p.Width/2, p.Height/2)
			if err != nil {
				t.Fatal(err)
			}
			if fit.Bounds() != image.Rect(0, 0, p.Width/2, p.Height/2) || full.Bounds() != image.Rect(0, 0, p.Width, p.Height) {
				t.Fatal("display size or original size changed")
			}
			if name == "a.png" || name == "a.tiff" || name == "a.tga" || name == "a.qoi" || name == "a.ico" {
				c := fit.RGBAAt(1, 1)
				if c.A < 127 || c.A > 129 || c.R < 39 || c.R > 41 || c.B < 99 || c.B > 101 {
					t.Errorf("premultiplied transparency changed: %v", c)
				}
			}
		})
	}
}
