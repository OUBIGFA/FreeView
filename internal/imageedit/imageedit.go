// Package imageedit owns the raster operations used by FreeView's editor,
// batch export and print workflows. Operations never modify their source.
package imageedit

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"path/filepath"
	"strings"

	"github.com/OUBIGFA/FreeView/internal/colorprofile"
	"github.com/OUBIGFA/FreeView/internal/picture"
)

// ErrUnsupported reports a document that does not have a raster original to
// edit, export or print.
var ErrUnsupported = errors.New("imageedit: unsupported image")

// Crop stores the visible portion as fractions of the upright, rotated image.
// Right and Bottom are exclusive.
type Crop struct {
	Left, Top, Right, Bottom float64
}

// FullCrop returns a crop containing the whole image.
func FullCrop() Crop { return Crop{Right: 1, Bottom: 1} }

// Options describes all editable raster operations. Angles are clockwise;
// adjustments use the range -100 to 100.
type Options struct {
	Rotate     int
	FlipH      bool
	FlipV      bool
	Crop       Crop
	Brightness float64
	Contrast   float64
	Saturation float64
	Grayscale  bool
	Invert     bool
}

// DefaultOptions returns the unchanged image.
func DefaultOptions() Options { return Options{Crop: FullCrop()} }

// NormalizeOptions clamps values from controls and metadata at one boundary.
func NormalizeOptions(o Options) Options {
	o.Rotate = ((o.Rotate % 360) + 360) % 360
	o.Rotate -= o.Rotate % 90
	o.Crop.Left = clamp01(o.Crop.Left)
	o.Crop.Top = clamp01(o.Crop.Top)
	o.Crop.Right = clamp01(o.Crop.Right)
	o.Crop.Bottom = clamp01(o.Crop.Bottom)
	if o.Crop.Right <= o.Crop.Left {
		o.Crop.Left, o.Crop.Right = 0, 1
	}
	if o.Crop.Bottom <= o.Crop.Top {
		o.Crop.Top, o.Crop.Bottom = 0, 1
	}
	o.Brightness = clampAdjustment(o.Brightness)
	o.Contrast = clampAdjustment(o.Contrast)
	o.Saturation = clampAdjustment(o.Saturation)
	return o
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampAdjustment(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	if v < -100 {
		return -100
	}
	if v > 100 {
		return 100
	}
	return v
}

// Supports reports whether name belongs to a raster image family that the
// editing, export and print workflows can decode. Vector documents and 3D
// scenes keep their dedicated viewers.
func Supports(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case "", ".svg", ".svgz", ".ai", ".eps", ".pdf":
		return false
	}
	return true
}

// Decode returns the full-size original upright and converted to sRGB when it
// carries a non-sRGB embedded profile. Animated files contribute their first
// frame; animated playback remains the viewer's responsibility.
func Decode(data []byte, name string) (*image.RGBA, error) {
	return decodeScaled(data, name, 0)
}

// DecodePreview decodes directly at a display size where the platform codec
// supports scaling. It applies EXIF orientation and color management but never
// retains a full-size copy when the codec can avoid one.
func DecodePreview(data []byte, name string, maxSide int) (*image.RGBA, error) {
	return decodeScaled(data, name, maxSide)
}

func decodeScaled(data []byte, name string, maxSide int) (*image.RGBA, error) {
	p, err := picture.Prepare(data, name)
	if err != nil {
		return nil, err
	}
	if p.Format == "" || p.Format == "svg" || p.Preview || p.Scene3D != nil {
		return nil, ErrUnsupported
	}
	rot, mirror := picture.OrientationTransform(p.Orientation)
	scale := 1.0
	if longest := max(p.Width, p.Height); maxSide > 0 && longest > maxSide {
		scale = float64(maxSide) / float64(longest)
	}
	targetW := max(1, int(math.Round(float64(p.Width)*scale)))
	targetH := max(1, int(math.Round(float64(p.Height)*scale)))
	var pixels *image.RGBA
	if profile := colorprofile.Embedded(p.Data); profile != nil && !colorprofile.IsSRGB(profile) &&
		(p.Format == "jpeg" || p.Format == "png" || p.Format == "webp" || p.Format == "tiff") {
		pixels, err = colorprofile.ConvertScaled(p.Data, nil, targetW, targetH)
	}
	if pixels == nil || err != nil {
		pixels, err = picture.DecodeDisplay(p, targetW, targetH)
	}
	if err != nil {
		return nil, err
	}
	if !mirror && rot == 0 {
		return pixels, nil
	}
	return transform(pixels, mirror, false, rot), nil
}

// Preview scales an already upright image without retaining another full-size
// copy. The returned image shares no pixels with src.
func Preview(src *image.RGBA, maxSide int) *image.RGBA {
	if src == nil || maxSide <= 0 {
		return nil
	}
	longest := max(src.Rect.Dx(), src.Rect.Dy())
	if longest <= maxSide {
		out := image.NewRGBA(image.Rect(0, 0, src.Rect.Dx(), src.Rect.Dy()))
		copy(out.Pix, src.Pix)
		return out
	}
	scale := float64(maxSide) / float64(longest)
	w := max(1, int(math.Round(float64(src.Rect.Dx())*scale)))
	h := max(1, int(math.Round(float64(src.Rect.Dy())*scale)))
	return picture.Scale(src, w, h)
}

// FitMax scales the longest side to maxSide when it is larger, preserving
// aspect ratio. A zero maxSide keeps the source size.
func FitMax(src *image.RGBA, maxSide int) *image.RGBA {
	if src == nil {
		return nil
	}
	if maxSide <= 0 || max(src.Rect.Dx(), src.Rect.Dy()) <= maxSide {
		return src
	}
	return Preview(src, maxSide)
}

// Render applies rotation and flips, then the crop from Options, then colour
// adjustments. The source buffer is never modified.
func Render(src *image.RGBA, options Options) *image.RGBA {
	if src == nil {
		return nil
	}
	o := NormalizeOptions(options)
	var cropped *image.RGBA
	if o.Rotate == 0 && !o.FlipH && !o.FlipV {
		cropped = crop(src, o.Crop)
	} else {
		cropped = transform(src, o.FlipH, o.FlipV, o.Rotate)
		if o.Crop != FullCrop() {
			cropped = crop(cropped, o.Crop)
		}
	}
	if o.Brightness == 0 && o.Contrast == 0 && o.Saturation == 0 && !o.Grayscale && !o.Invert {
		return cropped
	}
	adjust(cropped, o)
	return cropped
}

func transform(src *image.RGBA, flipH, flipV bool, rotate int) *image.RGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dw, dh := w, h
	if rotate == 90 || rotate == 270 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for sy := 0; sy < h; sy++ {
		for sx := 0; sx < w; sx++ {
			x, y := sx, sy
			if flipH {
				x = w - 1 - x
			}
			if flipV {
				y = h - 1 - y
			}
			var dx, dy int
			switch rotate {
			case 90:
				dx, dy = h-1-y, x
			case 180:
				dx, dy = w-1-x, h-1-y
			case 270:
				dx, dy = y, w-1-x
			default:
				dx, dy = x, y
			}
			si := src.PixOffset(src.Rect.Min.X+sx, src.Rect.Min.Y+sy)
			di := dst.PixOffset(dx, dy)
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}

func crop(src *image.RGBA, c Crop) *image.RGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	x0 := min(w-1, max(0, int(math.Floor(c.Left*float64(w)))))
	x1 := min(w, max(x0+1, int(math.Ceil(c.Right*float64(w)))))
	y0 := min(h-1, max(0, int(math.Floor(c.Top*float64(h)))))
	y1 := min(h, max(y0+1, int(math.Ceil(c.Bottom*float64(h)))))
	dst := image.NewRGBA(image.Rect(0, 0, x1-x0, y1-y0))
	for y := y0; y < y1; y++ {
		si := src.PixOffset(src.Rect.Min.X+x0, src.Rect.Min.Y+y)
		di := dst.PixOffset(0, y-y0)
		copy(dst.Pix[di:di+(x1-x0)*4], src.Pix[si:si+(x1-x0)*4])
	}
	return dst
}

func adjust(img *image.RGBA, o Options) {
	contrast := o.Contrast * 255 / 100
	contrastFactor := (259 * (contrast + 255)) / (255 * (259 - contrast))
	saturation := 1 + o.Saturation/100
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
			i := img.PixOffset(x, y)
			a := img.Pix[i+3]
			if a == 0 {
				continue
			}
			r := float64(img.Pix[i]) * 255 / float64(a)
			g := float64(img.Pix[i+1]) * 255 / float64(a)
			b := float64(img.Pix[i+2]) * 255 / float64(a)
			r = adjustChannel(r, o.Brightness, contrastFactor)
			g = adjustChannel(g, o.Brightness, contrastFactor)
			b = adjustChannel(b, o.Brightness, contrastFactor)
			lum := 0.2126*r + 0.7152*g + 0.0722*b
			r, g, b = lum+(r-lum)*saturation, lum+(g-lum)*saturation, lum+(b-lum)*saturation
			if o.Grayscale {
				r, g, b = lum, lum, lum
			}
			if o.Invert {
				r, g, b = 255-r, 255-g, 255-b
			}
			img.Pix[i] = uint8(math.Round(clampByte(r) * float64(a) / 255))
			img.Pix[i+1] = uint8(math.Round(clampByte(g) * float64(a) / 255))
			img.Pix[i+2] = uint8(math.Round(clampByte(b) * float64(a) / 255))
		}
	}
}

func adjustChannel(v, brightness, contrastFactor float64) float64 {
	return (v+brightness*255/100-128)*contrastFactor + 128
}

func clampByte(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}

// Encode writes PNG or JPEG. JPEG composites transparency over white because
// JPEG has no alpha channel. format is "png" or "jpeg".
func Encode(src *image.RGBA, format string, quality int) ([]byte, error) {
	if src == nil {
		return nil, errors.New("imageedit: no image")
	}
	var out bytes.Buffer
	switch strings.ToLower(format) {
	case "png":
		if err := (&png.Encoder{CompressionLevel: png.DefaultCompression}).Encode(&out, src); err != nil {
			return nil, err
		}
	case "jpeg", "jpg":
		if quality <= 0 {
			quality = 90
		}
		var pixels image.Image = src
		if !src.Opaque() {
			pixels = flattenWhite(src)
		}
		if err := jpeg.Encode(&out, pixels, &jpeg.Options{Quality: min(100, max(1, quality))}); err != nil {
			return nil, err
		}
	default:
		return nil, ErrUnsupported
	}
	return out.Bytes(), nil
}

func flattenWhite(src *image.RGBA) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, src.Rect.Dx(), src.Rect.Dy()))
	for y := 0; y < src.Rect.Dy(); y++ {
		for x := 0; x < src.Rect.Dx(); x++ {
			si := src.PixOffset(src.Rect.Min.X+x, src.Rect.Min.Y+y)
			di := dst.PixOffset(x, y)
			a := src.Pix[si+3]
			inv := 255 - int(a)
			dst.Pix[di] = uint8(min(255, int(src.Pix[si])+inv))
			dst.Pix[di+1] = uint8(min(255, int(src.Pix[si+1])+inv))
			dst.Pix[di+2] = uint8(min(255, int(src.Pix[si+2])+inv))
			dst.Pix[di+3] = 255
		}
	}
	return dst
}
