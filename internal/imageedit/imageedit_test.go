package imageedit

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"testing"
)

func fixture() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.SetRGBA(0, 0, color.RGBA{R: 255, A: 255})
	img.SetRGBA(1, 0, color.RGBA{G: 255, A: 255})
	img.SetRGBA(0, 1, color.RGBA{B: 255, A: 255})
	img.SetRGBA(1, 1, color.RGBA{R: 80, G: 40, B: 20, A: 255})
	return img
}

func pixel(img *image.RGBA, x, y int) color.RGBA {
	return img.RGBAAt(x, y)
}

func TestRenderRotatesFlipsAndCropsWithoutChangingSource(t *testing.T) {
	src := fixture()
	before := append([]byte(nil), src.Pix...)
	got := Render(src, Options{Rotate: 90, FlipH: true, Crop: FullCrop()})
	if got.Bounds().Dx() != 2 || got.Bounds().Dy() != 2 {
		t.Fatalf("rotated bounds %v", got.Bounds())
	}
	// Flip first puts the bottom-right brown pixel at the top-left and the
	// green pixel at the top-right. The clockwise turn keeps that top row.
	if pixel(got, 0, 0) != (color.RGBA{R: 80, G: 40, B: 20, A: 255}) || pixel(got, 1, 0) != (color.RGBA{G: 255, A: 255}) {
		t.Fatalf("unexpected transformed corners: %v %v", pixel(got, 0, 0), pixel(got, 1, 0))
	}
	if !bytes.Equal(src.Pix, before) {
		t.Fatal("render changed its source")
	}

	cropped := Render(src, Options{Crop: Crop{Left: .5, Right: 1, Bottom: .5}})
	if cropped.Bounds().Dx() != 1 || cropped.Bounds().Dy() != 1 || pixel(cropped, 0, 0) != (color.RGBA{G: 255, A: 255}) {
		t.Fatalf("crop = %v, top-right %v", cropped.Bounds(), pixel(cropped, 0, 0))
	}
}

func TestRenderAdjustmentsAndAlpha(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 3, 1))
	src.SetRGBA(0, 0, color.RGBA{R: 100, G: 50, B: 25, A: 255})
	src.SetRGBA(1, 0, color.RGBA{R: 60, G: 30, B: 15, A: 128}) // premultiplied
	src.SetRGBA(2, 0, color.RGBA{})

	gray := Render(src, Options{Crop: FullCrop(), Grayscale: true})
	if r, g, b := gray.RGBAAt(0, 0).R, gray.RGBAAt(0, 0).G, gray.RGBAAt(0, 0).B; r != g || g != b {
		t.Fatalf("grayscale = %v", gray.RGBAAt(0, 0))
	}
	if gray.RGBAAt(2, 0).A != 0 {
		t.Fatal("transparent pixel gained alpha")
	}
	if a := gray.RGBAAt(1, 0).A; a != 128 {
		t.Fatalf("alpha = %d", a)
	}
	inverted := Render(src, Options{Crop: FullCrop(), Invert: true})
	got := inverted.RGBAAt(0, 0)
	if got.R != 155 || got.G != 205 || got.B != 230 {
		t.Fatalf("invert = %v", got)
	}
	brighter := Render(src, Options{Crop: FullCrop(), Brightness: 50})
	if brighter.RGBAAt(0, 0).R != 228 {
		t.Fatalf("brightness = %v", brighter.RGBAAt(0, 0))
	}
}

func TestNormalizeOptionsClampsControls(t *testing.T) {
	got := NormalizeOptions(Options{Rotate: 450, Crop: Crop{Left: .8, Top: -2, Right: .2, Bottom: 9},
		Brightness: math.NaN(), Contrast: 400, Saturation: -400})
	if got.Rotate != 90 || got.Crop != FullCrop() || got.Brightness != 0 || got.Contrast != 100 || got.Saturation != -100 {
		t.Fatalf("normalized = %+v", got)
	}
}

func TestFitMaxScalesLongestSide(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 400, 200))
	got := FitMax(src, 100)
	if got.Bounds().Dx() != 100 || got.Bounds().Dy() != 50 {
		t.Fatalf("fit bounds %v", got.Bounds())
	}
	if FitMax(src, 800) != src {
		t.Fatal("fit copied an image within the limit")
	}
}

func TestEncodePreservesPNGAlphaAndFlattensJPEG(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 8; x++ {
			src.SetRGBA(x, y, color.RGBA{R: 128, G: 64, B: 32, A: 128})
		}
	}
	pngData, err := Encode(src, "png", 0)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, a := decoded.At(15, 15).RGBA(); a != 0 {
		t.Fatalf("PNG alpha = %d", a)
	}
	jpegData, err := Encode(src, "jpeg", 100)
	if err != nil {
		t.Fatal(err)
	}
	jpegDecoded, err := jpeg.Decode(bytes.NewReader(jpegData))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, b, _ := jpegDecoded.At(15, 15).RGBA(); r>>8 < 245 || g>>8 < 245 || b>>8 < 245 {
		t.Fatalf("transparent JPEG pixel was not white: %v", jpegDecoded.At(15, 15))
	}
}

func TestDecodeAppliesEXIFOrientation(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 8, 1))
	for x := 0; x < 8; x++ {
		if x < 4 {
			src.SetRGBA(x, 0, color.RGBA{R: 255, A: 255})
		} else {
			src.SetRGBA(x, 0, color.RGBA{B: 255, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, src, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	data := encoded.Bytes()
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, 6, 0, 0, 0, 0, 0, 0, 0}
	payload := append([]byte("Exif\x00\x00"), tiff...)
	segment := []byte{0xff, 0xe1}
	segment = binary.BigEndian.AppendUint16(segment, uint16(len(payload)+2))
	segment = append(segment, payload...)
	withExif := append(append(append([]byte(nil), data[:2]...), segment...), data[2:]...)
	got, err := Decode(withExif, "photo.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if got.Bounds().Dx() != 1 || got.Bounds().Dy() != 8 {
		t.Fatalf("orientation bounds %v", got.Bounds())
	}
	if r, _, b, _ := got.At(0, 0).RGBA(); r < 0xe000 || b > 0x2000 {
		t.Fatalf("top pixel should be the original left red: %v", got.At(0, 0))
	}
}

func TestSupportsRejectsVectorDocuments(t *testing.T) {
	for _, name := range []string{"a.svg", "A.SVGZ", "document.pdf", "icon.ai"} {
		if Supports(name) {
			t.Errorf("Supports(%q) = true", name)
		}
	}
	for _, name := range []string{"a.jpg", "a.png", "a.livp", "a.webp"} {
		if !Supports(name) {
			t.Errorf("Supports(%q) = false", name)
		}
	}
}

func TestDecodePreviewScalesDuringDecode(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+3] = 255, 255
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, src); err != nil {
		t.Fatal(err)
	}
	got, err := DecodePreview(encoded.Bytes(), "preview.png", 10)
	if err != nil {
		t.Fatal(err)
	}
	if got.Bounds().Dx() != 10 || got.Bounds().Dy() != 5 {
		t.Fatalf("preview bounds = %v", got.Bounds())
	}
	if r, _, _, _ := got.At(9, 4).RGBA(); r < 0xe000 {
		t.Fatalf("scaled preview lost the red corner: %v", got.At(9, 4))
	}
}
