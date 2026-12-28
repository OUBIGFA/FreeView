package picture

// A prepared picture holds file bytes and metadata. DecodeDisplay is the single
// display boundary for every raster format; format-specific codecs stay here.
import (
	"bytes"
	"errors"
	"image"
	"path/filepath"
	"slices"
	"strings"

	"github.com/OUBIGFA/FreeView/internal/livephoto"
	"github.com/OUBIGFA/FreeView/internal/resample"
	"github.com/gen2brain/heic"
	"github.com/gen2brain/jpegxl"
	"github.com/mrjoshuak/go-openexr/exr"
	"github.com/oov/psd"
)

// Prepare reads dimensions and source identity without allocating raster pixels.
// Load remains available for consumers that explicitly need a complete original.
func Prepare(data []byte, name string) (Picture, error) {
	return safeDecode(func() (Picture, error) { return prepare(data, name) })
}

func prepare(data []byte, name string) (Picture, error) {
	ext := strings.ToLower(filepath.Ext(name))
	if livephoto.IsLIVP(name) {
		still, stillName, err := livephoto.OpenStill(data)
		if err != nil {
			return Picture{}, err
		}
		return Prepare(still, stillName)
	}
	p := Picture{Data: data, Orientation: 1, name: name}
	var cfg image.Config
	var err error
	switch {
	case slices.Contains(RawExtensions, ext):
		p, err = prepareWIC(data, name, CodecRaw, ext[1:])
		return p, err
	case wicExtension(ext):
		return prepareWIC(data, name, wicExtensions[ext], ext[1:])
	case slices.Contains(tgaExtensions, ext):
		cfg, err = tgaConfig(data)
		p.Format = "tga"
	case ext == ".exr" || bytes.HasPrefix(data, exrMagic):
		cfg, err = safeDecode(func() (image.Config, error) {
			f, e := exr.OpenReader(bytes.NewReader(data), int64(len(data)))
			if e != nil {
				return image.Config{}, e
			}
			defer f.Close()
			in, e := exr.NewRGBAInputFile(f)
			if e != nil {
				return image.Config{}, e
			}
			return image.Config{Width: in.Width(), Height: in.Height()}, nil
		})
		p.Format = "exr"
	default:
		cfg, err = safeDecode(func() (image.Config, error) {
			c, format, e := image.DecodeConfig(bytes.NewReader(data))
			p.Format = format
			return c, e
		})
		if err != nil {
			if svg, e := loadSVG(data); e == nil {
				return svg, nil
			}
			if wic, e := prepareWIC(data, name, "", "wic"); e == nil {
				return wic, nil
			}
			return Picture{}, err
		}
		if p.Format == "heic" || p.Format == "jxl" {
			return prepareWIC(data, name, map[string]Codec{"heic": CodecHEIF, "jxl": CodecJXL}[p.Format], p.Format)
		}
		if p.Format == "psd" || p.Format == "psb" {
			c, _, e := psd.DecodeConfig(bytes.NewReader(data))
			if e != nil {
				return Picture{}, e
			}
			if r, ok := c.Res[psdVersionInfo]; ok && len(r.Data) >= 5 && r.Data[4] == 0 {
				return Picture{}, errors.New("the PSD file has no merged image: save it with Maximize Compatibility")
			}
		}
		if p.Format == "qoi" && !bytes.HasSuffix(data, qoiEnd) {
			return Picture{}, errors.New("qoi: the file is cut off")
		}
	}
	if err != nil {
		return Picture{}, err
	}
	if err = checkSize(cfg.Width, cfg.Height); err != nil {
		return Picture{}, err
	}
	p.Width, p.Height, p.Orientation = cfg.Width, cfg.Height, orientation(data)
	return p, nil
}

func wicExtension(ext string) bool { _, ok := wicExtensions[ext]; return ok }

func prepareWIC(data []byte, name string, codec Codec, format string) (Picture, error) {
	p, err := readWIC(data, codec, 0, 0, true)
	if err != nil {
		var cfg image.Config
		switch codec {
		case CodecHEIF:
			cfg, err = heic.DecodeConfig(bytes.NewReader(data))
		case CodecJXL:
			cfg, err = jpegxl.DecodeConfig(bytes.NewReader(data))
		default:
			if missingCodec(err) && codec != "" {
				err = MissingCodecError{codec}
			}
		}
		if err != nil {
			return Picture{}, err
		}
		if err = checkSize(cfg.Width, cfg.Height); err != nil {
			return Picture{}, err
		}
		p = Picture{Width: cfg.Width, Height: cfg.Height, Orientation: 1}
	}
	p.Data, p.Format, p.name, p.codec = data, format, name, codec
	return p, nil
}

// DecodeDisplay uses Windows' scaled decoder where available, otherwise the
// existing format library and resampler. Full originals are temporary unless
// explicitly requested at 100%; the cache retains only the returned result.
func DecodeDisplay(p Picture, w, h int) (*image.RGBA, error) {
	return DecodeDisplayProgress(p, w, h, nil)
}

// DecodeDisplayProgress can expose an already decoded original before the
// final resize when the codec cannot scale during decoding. A foreground viewer
// can show that real image immediately, then retain the smaller prepared result.
func DecodeDisplayProgress(p Picture, w, h int, decoded func(*image.RGBA)) (*image.RGBA, error) {
	if err := checkSize(w, h); err != nil {
		return nil, err
	}
	if p.Pixels != nil {
		if decoded != nil && (p.Pixels.Rect.Dx() != w || p.Pixels.Rect.Dy() != h) {
			decoded(p.Pixels)
		}
		return Scale(p.Pixels, w, h), nil
	}
	if p.Format == "webp" && w <= p.Width && h <= p.Height {
		if pixels := decodeWebP(p.Data, w, h); pixels != nil {
			return pixels, nil
		}
	}
	// These formats require the established composite/tone-map decoders.
	custom := p.Format == "psd" || p.Format == "psb" || p.Format == "qoi" || p.Format == "tga" || p.Format == "hdr" || p.Format == "exr"
	var nativeErr error
	if !custom {
		got, err := readWIC(p.Data, p.codec, w, h, false)
		if err == nil {
			return got.Pixels, nil
		}
		nativeErr = err
	}
	name := p.name
	if name == "" {
		name = "image." + p.Format
	}
	var full Picture
	var err error
	if decoder := contentDecoders[p.Format]; decoder != nil {
		full, err = decoder(p.Data)
	} else if p.Format == "tga" {
		full, err = loadTGA(p.Data)
	} else if p.Format == "exr" {
		full, err = loadEXR(p.Data)
	} else {
		full, err = Load(p.Data, name)
	}
	if err == nil && full.Pixels == nil {
		full, err = decodeGeneric(p.Data, p.Format)
	}
	if err != nil {
		return nil, errors.Join(nativeErr, err)
	}
	if decoded != nil && (full.Pixels.Rect.Dx() != w || full.Pixels.Rect.Dy() != h) {
		decoded(full.Pixels)
	}
	return Scale(full.Pixels, w, h), nil
}

// Scale preserves premultiplied alpha, and avoids copying full-size originals.
func Scale(p *image.RGBA, w, h int) *image.RGBA {
	if p == nil {
		return nil
	}
	if p.Rect.Dx() == w && p.Rect.Dy() == h {
		return p
	}
	// Prefer the installed native scaler; the existing resampler keeps pixel
	// formats unsupported by WIC (and non-Windows test hosts) usable.
	if out, err := scalePixels(p, w, h); err == nil {
		return out
	}
	return resample.Region(p, p.Rect, w, h)
}
