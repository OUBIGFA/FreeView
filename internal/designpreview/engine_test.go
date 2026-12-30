package designpreview

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"testing"
	"time"

	"golang.org/x/image/tiff"
)

func fixtureJPEG(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 24, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 24; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func fixturePSD(t *testing.T, version uint16, embedded bool) []byte {
	var b bytes.Buffer
	put := func(v any) { binary.Write(&b, binary.BigEndian, v) }
	b.WriteString("8BPS")
	put(version)
	b.Write(make([]byte, 6))
	put(uint16(3))
	put(uint32(16))
	put(uint32(24))
	put(uint16(8))
	put(uint16(3))
	put(uint32(0))
	if embedded {
		jpeg := fixtureJPEG(t)
		var resource bytes.Buffer
		binary.Write(&resource, binary.BigEndian, []uint32{1, 24, 16, 72, 72 * 16, uint32(len(jpeg))})
		binary.Write(&resource, binary.BigEndian, []uint16{24, 1})
		resource.Write(jpeg)
		length := resource.Len()
		put(uint32(12 + length + length%2))
		b.WriteString("8BIM")
		put(uint16(1036))
		put(uint16(0))
		put(uint32(length))
		b.Write(resource.Bytes())
		if length%2 != 0 {
			b.WriteByte(0)
		}
	} else {
		put(uint32(0))
	}
	if version == 2 {
		put(uint64(0))
	} else {
		put(uint32(0))
	}
	put(uint16(0))
	b.Write(bytes.Repeat([]byte{255}, 24*16))
	b.Write(make([]byte, 24*16*2))
	return b.Bytes()
}

func fixturePDF() []byte {
	stream := "1 0 0 rg 0 0 72 48 re f\n"
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 72 48] /Resources << >> /Contents 4 0 R >>", fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream)}
	return pdfObjects(objects)
}

// AI saved without PDF compatibility has a page of repeated text forms.
// Its embedded red artwork should win over the black notice text.
func fixtureAINotice(t *testing.T) []byte {
	ops := "q /Notice Do Q q 1 0 0 1 0 24 cm /Notice Do Q"
	form := "BT /Font 9 Tf 2 10 Td (No artwork) Tj ET"
	xmp := "<xmpGImg:image>" + base64.StdEncoding.EncodeToString(fixtureJPEG(t)) + "</xmpGImg:image>"
	stream := func(props, content string) string {
		return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", props, len(content), content)
	}
	return pdfObjects([]string{
		"<< /Type /Catalog /Pages 2 0 R /Metadata 7 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 72 48] /Resources << /XObject << /Notice 5 0 R >> >> /Contents 4 0 R >>",
		stream("", ops),
		stream("/Type /XObject /Subtype /Form /BBox [0 0 72 24] /Resources << /Font << /Font 6 0 R >> >>", form),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		stream("/Type /Metadata /Subtype /XML", xmp),
	})
}

func pdfObjects(objects []string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	for i, s := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, s)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 5\n0000000000 65535 f \n")
	for _, off := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size 5 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", start)
	return b.Bytes()
}

func fixtureEPS(t *testing.T) []byte {
	var b bytes.Buffer
	img, err := jpeg.Decode(bytes.NewReader(fixtureJPEG(t)))
	if err != nil {
		t.Fatal(err)
	}
	if err = tiff.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	file.Write([]byte{0xc5, 0xd0, 0xd3, 0xc6})
	binary.Write(&file, binary.LittleEndian, []uint32{30, 0, 0, 0, 30, uint32(b.Len())})
	binary.Write(&file, binary.LittleEndian, uint16(0xffff))
	file.Write(b.Bytes())
	return file.Bytes()
}

func TestPackagedWorkerAllFormats(t *testing.T) {
	exe := os.Getenv("FREEVIEW_DESIGN_EXE")
	if exe == "" {
		t.Skip("set FREEVIEW_DESIGN_EXE to a packaged FreeView executable")
	}
	fixtures := map[string][]byte{
		"ai-without-pdf-content": fixtureAINotice(t),
		"ai-hex":                 []byte(fmt.Sprintf("%%!PS-Adobe-3.0\n%%AI_Thumbnail: 24 16 8\n%%%%BeginData: 1 Hex Bytes\n%x\n%%%%EndData\n", fixtureJPEG(t))),
		"pdf":                    fixturePDF(), "ai-pdf": fixturePDF(), "psd-embedded": fixturePSD(t, 1, true), "psb-embedded": fixturePSD(t, 2, true),
		"psd-composite": fixturePSD(t, 1, false), "psb-composite": fixturePSD(t, 2, false), "eps-tiff": fixtureEPS(t),
		"svg":     []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="16"><rect width="24" height="16" fill="red"/></svg>`),
		"eps-xmp": []byte("%!PS-Adobe-3.0 EPSF-3.0\n<xmpGImg:image>" + base64.StdEncoding.EncodeToString(fixtureJPEG(t)) + "</xmpGImg:image>"),
	}
	for name, data := range fixtures {
		t.Run(name, func(t *testing.T) {
			img, err := decode(context.Background(), exe, data, 128)
			if err != nil {
				t.Fatal(err)
			}
			p := img.RGBAAt(img.Bounds().Dx()/2, img.Bounds().Dy()/2)
			if p.R < 220 || p.G > 40 || p.B > 40 || p.A < 240 {
				t.Fatalf("wrong pixels: %v", p)
			}
		})
	}
	t.Run("invalid", func(t *testing.T) {
		if _, err := decode(context.Background(), exe, []byte("invalid"), 64); err == nil {
			t.Fatal("broken input accepted")
		}
	})
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		start := time.Now()
		if _, err := decode(ctx, exe, fixturePDF(), 128); err == nil {
			t.Fatal("canceled worker succeeded")
		}
		if time.Since(start) > time.Second {
			t.Fatal("cancellation waited")
		}
	})
}

func TestPackagedWorkerGhostscript(t *testing.T) {
	exe := os.Getenv("FREEVIEW_DESIGN_EXE")
	if exe == "" || GhostscriptPath() == "" {
		t.Skip("requires packaged worker and Ghostscript")
	}
	data := []byte("%!PS-Adobe-3.0 EPSF-3.0\n%%BoundingBox: 0 0 72 72\n1 0 0 setrgbcolor 0 0 72 72 rectfill showpage\n")
	img, err := decode(context.Background(), exe, data, 128)
	if err != nil {
		t.Fatal(err)
	}
	p := img.RGBAAt(64, 64)
	if p.R < 220 || p.G > 40 || p.B > 40 {
		t.Fatalf("bad Ghostscript pixels: %v", p)
	}
}
