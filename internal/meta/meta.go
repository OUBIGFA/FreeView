// Package meta reads the details the information panel shows beyond the
// size: the camera settings in a photo's EXIF, and the prompt an AI image
// generator wrote into its PNG text chunks or EXIF user comment. It only
// reads headers and text, never pixels, so the viewer runs it when the
// panel opens rather than for every image shown.
package meta

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/rwcarlsen/goexif/exif"
)

// Field is one line of details: a stable key the UI names in its own
// language, and the value as the file has it.
type Field struct {
	Key, Value string
}

// The keys of Fields.
const (
	Camera   = "camera"
	Lens     = "lens"
	Exposure = "exposure" // aperture, shutter, ISO and focal length on one line
	Taken    = "taken"
	GPS      = "gps"
	Software = "software"
	Comment  = "comment" // an EXIF user comment that is not a generator's
)

// Info is what Read found.
type Info struct {
	Fields []Field
	// Prompt is a generator's text: Stable Diffusion WebUI's
	// "parameters", ComfyUI's "prompt" JSON, NovelAI's "Description" and
	// "Comment", InvokeAI's metadata, SwarmUI's generation parameters,
	// XMP's dc:description, or WebUI's parameters in an EXIF user comment.
	// "" when none.
	Prompt string
}

// maxText caps one decompressed text chunk, so a hostile zTXt cannot
// exhaust memory; real prompts and workflows are well under it.
const maxText = 4 << 20

// Read collects the details of an image file's bytes.
func Read(data []byte) Info {
	var info Info
	info.Prompt = promptFromTexts(textMetadata(data))
	x, err := exif.Decode(bytes.NewReader(exifData(data)))
	if err != nil {
		return info
	}
	str := func(name exif.FieldName) string {
		t, err := x.Get(name)
		if err != nil {
			return ""
		}
		s, err := t.StringVal()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(strings.TrimRight(s, "\x00"))
	}
	add := func(key, value string) {
		if value != "" {
			info.Fields = append(info.Fields, Field{key, value})
		}
	}
	// The model often repeats the make ("Canon" / "Canon EOS R5").
	camera := str(exif.Model)
	if mk := str(exif.Make); mk != "" && !strings.HasPrefix(strings.ToLower(camera), strings.ToLower(strings.Fields(mk)[0])) {
		camera = strings.TrimSpace(mk + " " + camera)
	}
	add(Camera, camera)
	add(Lens, str(exif.LensModel))
	add(Exposure, exposure(x))
	if t, err := x.DateTime(); err == nil {
		add(Taken, t.Format("2006-01-02 15:04:05"))
	}
	if lat, long, err := x.LatLong(); err == nil && !math.IsNaN(lat) && (lat != 0 || long != 0) {
		add(GPS, strconv.FormatFloat(lat, 'f', 6, 64)+", "+strconv.FormatFloat(long, 'f', 6, 64))
	}
	add(Software, str(exif.Software))
	// WebUI writes its parameters, which always list the sampling steps,
	// into the user comment of a JPEG or WebP. JSON metadata from SwarmUI,
	// InvokeAI and TensorArt can share the same field.
	if t, err := x.Get(exif.UserComment); err == nil {
		comment := userComment(t.Val)
		if prompt := generatorPrompt(comment); info.Prompt == "" && prompt != "" {
			info.Prompt = prompt
		} else {
			add(Comment, comment)
		}
	}
	if info.Prompt == "" {
		info.Prompt = generatorPrompt(str(exif.ImageDescription))
	}
	return info
}

func generatorPrompt(text string) string {
	if strings.Contains(text, "Steps: ") {
		return text
	}
	return promptFromJSON(text)
}

// GPSMapURL builds the map link for the decimal coordinate shown in the
// information panel. Coordinates are parsed again at this boundary so a
// malformed metadata value can never become a browser URL.
func GPSMapURL(value string) (string, error) {
	parts := strings.Split(value, ",")
	if len(parts) != 2 {
		return "", fmt.Errorf("invalid GPS coordinate")
	}
	lat, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	if err != nil || math.IsNaN(lat) || math.IsInf(lat, 0) || lat < -90 || lat > 90 {
		return "", fmt.Errorf("invalid GPS latitude")
	}
	lon, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err != nil || math.IsNaN(lon) || math.IsInf(lon, 0) || lon < -180 || lon > 180 {
		return "", fmt.Errorf("invalid GPS longitude")
	}
	latText := strconv.FormatFloat(lat, 'f', 6, 64)
	lonText := strconv.FormatFloat(lon, 'f', 6, 64)
	return (&url.URL{Scheme: "https", Host: "www.openstreetmap.org", Path: "/", RawQuery: "mlat=" + url.QueryEscape(latText) + "&mlon=" + url.QueryEscape(lonText), Fragment: "map=16/" + latText + "/" + lonText}).String(), nil
}

// exifData unwraps the standard PNG eXIf and WebP EXIF chunks. The EXIF
// parser handles JPEG and TIFF itself, but cannot recognize these containers.
// WebP writers use both bare TIFF and the JPEG-style Exif prefix.
func exifData(data []byte) []byte {
	if bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		for p := 8; p+12 <= len(data); {
			n := int(binary.BigEndian.Uint32(data[p:]))
			if n < 0 || n > len(data)-p-12 {
				break
			}
			if string(data[p+4:p+8]) == "eXIf" {
				return data[p+8 : p+8+n]
			}
			if string(data[p+4:p+8]) == "IEND" {
				break
			}
			p += n + 12
		}
	} else if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		for p := 12; p+8 <= len(data); {
			n := int(binary.LittleEndian.Uint32(data[p+4:]))
			if n < 0 || n > len(data)-p-8 {
				break
			}
			if string(data[p:p+4]) == "EXIF" {
				return data[p+8 : p+8+n]
			}
			p += 8 + n + n%2
		}
	}
	return data
}

// exposure writes aperture, shutter time, ISO and focal length as
// photographers read them: "f/2.8  1/250 s  ISO 400  50 mm".
func exposure(x *exif.Exif) string {
	rat := func(name exif.FieldName) (float64, bool) {
		t, err := x.Get(name)
		if err != nil {
			return 0, false
		}
		n, d, err := t.Rat2(0)
		if err != nil || d == 0 {
			return 0, false
		}
		return float64(n) / float64(d), true
	}
	num := func(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
	var parts []string
	if f, ok := rat(exif.FNumber); ok && f > 0 {
		parts = append(parts, "f/"+num(math.Round(f*10)/10))
	}
	if s, ok := rat(exif.ExposureTime); ok && s > 0 {
		if s < 1 {
			parts = append(parts, "1/"+num(math.Round(1/s))+" s")
		} else {
			parts = append(parts, num(math.Round(s*10)/10)+" s")
		}
	}
	if t, err := x.Get(exif.ISOSpeedRatings); err == nil {
		if iso, err := t.Int(0); err == nil && iso > 0 {
			parts = append(parts, "ISO "+strconv.Itoa(iso))
		}
	}
	if f, ok := rat(exif.FocalLength); ok && f > 0 {
		parts = append(parts, num(math.Round(f*10)/10)+" mm")
	}
	return strings.Join(parts, "  ")
}

// userComment decodes an EXIF UserComment: an 8-byte character code
// ("ASCII", "UNICODE" for UTF-16, which WebUI writes big-endian) then the
// text.
func userComment(v []byte) string {
	if len(v) < 8 {
		return ""
	}
	code, body := string(bytes.TrimRight(v[:8], "\x00 ")), v[8:]
	var s string
	switch code {
	case "UNICODE":
		order := binary.ByteOrder(binary.BigEndian)
		// A little-endian comment shows as ASCII letters at odd bytes.
		if len(body) >= 2 && body[0] != 0 && body[1] == 0 {
			order = binary.LittleEndian
		}
		u := make([]uint16, len(body)/2)
		for i := range u {
			u[i] = order.Uint16(body[i*2:])
		}
		s = string(utf16.Decode(u))
	case "ASCII", "":
		s = string(body)
	default:
		return ""
	}
	return strings.TrimSpace(strings.TrimRight(s, "\x00"))
}

// pngTexts reads a PNG's tEXt, zTXt and iTXt chunks into keyword → text.
// tEXt and zTXt are Latin-1 by specification; valid UTF-8 is accepted too
// because common generators write it there. iTXt is UTF-8 and compressed
// when its flag says.
func pngTexts(data []byte) map[string]string {
	texts := map[string]string{}
	for p := 8; p+12 <= len(data); {
		n := int(binary.BigEndian.Uint32(data[p:]))
		if n < 0 || n > len(data)-p-12 {
			break
		}
		typ, body := string(data[p+4:p+8]), data[p+8:p+8+n]
		p += 12 + n
		if typ == "IEND" {
			break
		}
		if typ != "tEXt" && typ != "zTXt" && typ != "iTXt" {
			continue
		}
		key, rest, ok := bytes.Cut(body, []byte{0})
		if !ok || len(key) == 0 || len(key) > 79 {
			continue
		}
		switch typ {
		case "tEXt":
			if len(rest) <= maxText {
				texts[string(key)] = latin1(rest)
			}
		case "zTXt":
			if len(rest) > 0 && rest[0] == 0 {
				if t, ok := inflate(rest[1:]); ok {
					texts[string(key)] = latin1(t)
				}
			}
		case "iTXt":
			if len(rest) < 2 || rest[0] > 1 || rest[1] != 0 {
				continue
			}
			compressed := rest[0] == 1
			// Language tag and translated keyword, each ended by a 0.
			_, rest, ok = bytes.Cut(rest[2:], []byte{0})
			if !ok {
				continue
			}
			_, text, ok := bytes.Cut(rest, []byte{0})
			if !ok {
				continue
			}
			if compressed {
				if text, ok = inflate(text); !ok {
					continue
				}
			}
			if len(text) <= maxText {
				texts[string(key)] = string(text)
			}
		}
	}
	return texts
}

func inflate(b []byte) ([]byte, bool) {
	z, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, false
	}
	defer z.Close()
	out, err := io.ReadAll(io.LimitReader(z, maxText+1))
	return out, err == nil && len(out) <= maxText
}

func latin1(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// textMetadata collects the text-bearing containers used by common image
// writers. It deliberately reads only metadata bytes and never decodes pixels.
func textMetadata(data []byte) map[string]string {
	var texts map[string]string
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		texts = pngTexts(data)
	case len(data) >= 2 && data[0] == 0xff && data[1] == 0xd8:
		texts = map[string]string{}
		if xmp := jpegXMP(data); xmp != "" {
			texts["xmp"] = xmp
		}
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		texts = map[string]string{}
		if xmp := webpXMP(data); xmp != "" {
			texts["xmp"] = xmp
		}
	default:
		texts = map[string]string{}
	}
	return texts
}

func jpegXMP(data []byte) string {
	for p := 2; p+4 <= len(data); {
		if data[p] != 0xff {
			break
		}
		for p < len(data) && data[p] == 0xff {
			p++
		}
		if p >= len(data) {
			break
		}
		marker := data[p]
		p++
		if marker == 0xd8 || marker == 0xd9 {
			continue
		}
		if marker >= 0xd0 && marker <= 0xd7 {
			continue
		}
		if p+2 > len(data) {
			break
		}
		n := int(binary.BigEndian.Uint16(data[p:]))
		if n < 2 || p+n > len(data) {
			break
		}
		payload := data[p+2 : p+n]
		const header = "http://ns.adobe.com/xap/1.0/\x00"
		if marker == 0xe1 && bytes.HasPrefix(payload, []byte(header)) {
			return string(payload[len(header):])
		}
		p += n
	}
	return ""
}

func webpXMP(data []byte) string {
	for p := 12; p+8 <= len(data); {
		n := int(binary.LittleEndian.Uint32(data[p+4:]))
		if n < 0 || n > len(data)-p-8 {
			break
		}
		if string(data[p:p+4]) == "XMP " {
			if n > maxText {
				return ""
			}
			return string(data[p+8 : p+8+n])
		}
		p += 8 + n + n%2
	}
	return ""
}

// Read only the Dublin Core description. Unrelated RDF lists often hold
// creator names, keywords or copyright statements, not generation text.
func xmpDescription(raw string) string {
	dec := xml.NewDecoder(strings.NewReader(raw))
	isDescription := func(n xml.Name) bool {
		return n.Local == "description" && (n.Space == "dc" || n.Space == "http://purl.org/dc/elements/1.1/")
	}
	for {
		token, err := dec.Token()
		if err != nil {
			return ""
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		for _, a := range start.Attr {
			if isDescription(a.Name) {
				return strings.TrimSpace(a.Value)
			}
		}
		if !isDescription(start.Name) {
			continue
		}
		var desc struct {
			Text   string `xml:",chardata"`
			Values []struct {
				Lang string `xml:"lang,attr"`
				Text string `xml:",chardata"`
			} `xml:"Alt>li"`
		}
		if err := dec.DecodeElement(&desc, &start); err != nil {
			return ""
		}
		text := strings.TrimSpace(desc.Text)
		for _, item := range desc.Values {
			if v := strings.TrimSpace(item.Text); v != "" && (text == "" || item.Lang == "x-default") {
				text = v
			}
		}
		return text
	}
}

func promptFromTexts(texts map[string]string) string {
	names := make([]string, 0, len(texts))
	for name := range texts {
		names = append(names, name)
	}
	slices.Sort(names)
	// Keep the generator-specific order stable. Automatic1111/Forge use
	// parameters; ComfyUI uses prompt or workflow JSON; InvokeAI,
	// SwarmUI and TensorArt each use their own named JSON fields.
	for _, key := range []string{"parameters", "prompt", "sui_image_params", "generation_data", "invokeai_metadata", "sd-metadata", "invokeai", "Description", "Comment", "workflow"} {
		for _, candidate := range names {
			if !strings.EqualFold(candidate, key) {
				continue
			}
			value := strings.TrimSpace(texts[candidate])
			if value == "" {
				continue
			}
			if prompt := promptFromJSON(value); prompt != "" {
				return prompt
			}
			return value
		}
	}
	for _, key := range names {
		if strings.EqualFold(key, "xmp") || strings.EqualFold(key, "XML:com.adobe.xmp") {
			if value := xmpDescription(texts[key]); value != "" {
				if prompt := promptFromJSON(value); prompt != "" {
					return prompt
				}
				return value
			}
		}
	}
	return ""
}

func promptFromJSON(raw string) string {
	var value any
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &value) != nil {
		return ""
	}
	return promptFromJSONValue(value)
}

func promptFromJSONValue(value any) string {
	switch current := value.(type) {
	case string:
		return "" // A string wrapper is decoded by its named parent field.
	case []any:
		for _, item := range current {
			if prompt := promptFromJSONValue(item); prompt != "" {
				return prompt
			}
		}
	case map[string]any:
		for _, key := range []string{"positive_prompt", "positive_conditioning", "prompt"} {
			if prompt := jsonPromptValue(current[key]); prompt != "" {
				return prompt
			}
		}
		for _, key := range []string{"sui_image_params", "generation_data", "image"} {
			child := current[key]
			if text, ok := child.(string); ok {
				if prompt := promptFromJSON(text); prompt != "" {
					return prompt
				}
				continue
			}
			if prompt := promptFromJSONValue(child); prompt != "" {
				return prompt
			}
		}
	}
	return ""
}

func jsonPromptValue(value any) string {
	switch current := value.(type) {
	case string:
		return strings.TrimSpace(current)
	case []any:
		for _, item := range current {
			if prompt := jsonPromptValue(item); prompt != "" {
				return prompt
			}
		}
	case map[string]any:
		if prompt, ok := current["prompt"].(string); ok {
			return strings.TrimSpace(prompt)
		}
	}
	return ""
}
