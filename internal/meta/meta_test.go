package meta

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"testing"
)

func pngWith(t *testing.T, chunks ...[]byte) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	// The text goes before IEND, the last 12 bytes.
	return append(append(append([]byte(nil), data[:len(data)-12]...), bytes.Join(chunks, nil)...), data[len(data)-12:]...)
}

func chunk(typ string, body []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	out = append(append(out, typ...), body...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(append([]byte(typ), body...)))
}

func deflate(s string) []byte {
	var b bytes.Buffer
	z := zlib.NewWriter(&b)
	z.Write([]byte(s))
	z.Close()
	return b.Bytes()
}

func TestPNGPrompts(t *testing.T) {
	for name, c := range map[string]struct {
		chunks [][]byte
		want   string
	}{
		"webui tEXt":            {[][]byte{chunk("tEXt", []byte("parameters\x00a cat, caf\xe9\nSteps: 20"))}, "a cat, café\nSteps: 20"},
		"comfy zTXt":            {[][]byte{chunk("zTXt", append([]byte("prompt\x00\x00"), deflate(`{"3":{}}`)...))}, `{"3":{}}`},
		"iTXt compressed":       {[][]byte{chunk("iTXt", append([]byte("Description\x00\x01\x00zh\x00\x00"), deflate("一只猫")...))}, "一只猫"},
		"iTXt plain wins order": {[][]byte{chunk("tEXt", []byte("Comment\x00second")), chunk("iTXt", []byte("parameters\x00\x00\x00\x00\x00first"))}, "first"},
		"no prompt":             {[][]byte{chunk("tEXt", []byte("Author\x00someone"))}, ""},
	} {
		if got := Read(pngWith(t, c.chunks...)).Prompt; got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	// Damaged chunks are skipped without a panic.
	data := pngWith(t, chunk("zTXt", []byte("prompt\x00\x00notzlib")))
	if got := Read(data).Prompt; got != "" {
		t.Errorf("damaged zTXt read as %q", got)
	}
	for n := range len(data) {
		Read(data[:n])
	}
}

func TestUserComment(t *testing.T) {
	be := []byte("UNICODE\x00")
	for _, r := range "hi" {
		be = append(be, 0, byte(r))
	}
	le := []byte("UNICODE\x00h\x00i\x00")
	for name, c := range map[string]struct {
		v    []byte
		want string
	}{"ascii": {[]byte("ASCII\x00\x00\x00steps 20\x00"), "steps 20"}, "utf16 be": {be, "hi"}, "utf16 le": {le, "hi"},
		"jis": {[]byte("JIS\x00\x00\x00\x00\x00xx"), ""}, "short": {[]byte("AS"), ""}} {
		if got := userComment(c.v); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A JPEG without EXIF has no fields and no prompt.
func TestNoEXIF(t *testing.T) {
	if info := Read([]byte{0xff, 0xd8, 0xff, 0xd9}); len(info.Fields) != 0 || info.Prompt != "" {
		t.Errorf("%+v", info)
	}
}

// The same camera EXIF can live in PNG or WebP, with no JPEG wrapper.
func TestPhotoDetailsInPNGAndWebP(t *testing.T) {
	// TIFF IFD: Model ASCII at offset 26, followed by its terminating NUL.
	model := []byte("Audit Camera\x00")
	ex := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x10, 1, 2, 0}
	ex = binary.LittleEndian.AppendUint32(ex, uint32(len(model)))
	ex = binary.LittleEndian.AppendUint32(ex, 26)
	ex = binary.LittleEndian.AppendUint32(ex, 0)
	ex = append(ex, model...)
	webp := func(payload []byte) []byte {
		body := binary.LittleEndian.AppendUint32([]byte("WEBPEXIF"), uint32(len(payload)))
		body = append(body, payload...)
		if len(payload)%2 != 0 {
			body = append(body, 0)
		}
		return append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body))), body...)
	}
	for name, data := range map[string][]byte{
		"tiff":          ex,
		"png":           pngWith(t, chunk("eXIf", ex)),
		"webp":          webp(ex),
		"webp-prefixed": webp(append([]byte("Exif\x00\x00"), ex...)),
	} {
		t.Run(name, func(t *testing.T) {
			got := Read(data)
			if len(got.Fields) != 1 || got.Fields[0] != (Field{Camera, "Audit Camera"}) {
				t.Fatalf("camera lost in %s: %+v", name, got)
			}
			for n := range len(data) {
				Read(data[:n])
			}
		})
	}
}
