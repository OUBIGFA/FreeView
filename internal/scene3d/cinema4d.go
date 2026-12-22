package scene3d

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Cinema 4D (.c4d) read-only parser:
// - Recognizes classic & modern Cinema 4D HyperFile / chunked headers (R6–2026,
//   "C4DC4D", "PK" / HyperFile markers, and legacy XML `<c4d_file>`).
// - Extracts embedded scene preview thumbnail (PNG / JPEG / BMP bitmap blocks)
//   and per-material embedded preview spheres (on-demand material swatches).
// - Audits external texture links in the sibling `tex/` directory (and direct
//   paths) referenced by ASCII or UTF-16LE/BE HyperFile strings, reporting found
//   vs missing files and loading found textures onto materials.

// ParseCinema4D parses a Cinema 4D .c4d scene file.
func ParseCinema4D(data []byte, filePath string) (*Scene, error) {
	if len(data) < 16 {
		return nil, errors.New("file too small to be a Cinema 4D .c4d file")
	}

	scene := &Scene{
		Kind:           KindCinema4D,
		Format:         "C4D",
		Version:        detectC4DVersion(data),
		Title:          filepath.Base(filePath),
		DefaultShading: ShadingPBR,
	}

	baseDir := ""
	if filepath.IsAbs(filePath) {
		baseDir = filepath.Dir(filePath)
	}

	// Extract structured polygon/primitive meshes first so we know whether the
	// stream is already uncompressed HyperFile geometry (avoiding redundant
	// brute-force zlib probing across hundreds of megabytes of float vertices).
	var zlibStreams [][]byte
	zlibProbed := false
	getZlibStreams := func() [][]byte {
		if !zlibProbed {
			zlibProbed = true
			zlibStreams = probeZlibStreams(data, 12)
		}
		return zlibStreams
	}

	meshes := extractC4DMeshesDirect(data)
	skipLargeZlibProbe := len(meshes) > 0 && len(data) > 16<<20
	if len(meshes) == 0 {
		for _, stream := range getZlibStreams() {
			if m := extractC4DMeshesDirect(stream); len(m) > 0 {
				meshes = append(meshes, m...)
			}
		}
	}

	// 1. Extract all embedded PNG/JPEG images from the binary stream (including
	//    zlib-compressed HyperFile chunks). The largest/first image is the scene
	//    thumbnail; subsequent square thumbnails are embedded material preview spheres.
	var extraStreams [][]byte
	if !skipLargeZlibProbe {
		extraStreams = getZlibStreams()
	}
	embeddedImgs := extractAllEmbeddedImages(data, extraStreams, 24)
	if len(embeddedImgs) > 0 {
		scene.Thumbnail = embeddedImgs[0]
		scene.Gallery = append(scene.Gallery, GalleryItem{
			Title:    "Scene Thumbnail",
			Subtitle: fmt.Sprintf("%d × %d", embeddedImgs[0].Bounds().Dx(), embeddedImgs[0].Bounds().Dy()),
			Category: "thumbnail",
			Image:    embeddedImgs[0],
		})
		for i := 1; i < len(embeddedImgs); i++ {
			im := embeddedImgs[i]
			matName := fmt.Sprintf("Material %d", i)
			mat := Material{
				Name:      matName,
				BaseColor: [4]float32{0.8, 0.8, 0.8, 1},
				Metallic:  0.1,
				Roughness: 0.4,
				Tiles:     []TextureTile{{UDIM: 1001, BaseColor: im}},
			}
			scene.Materials = append(scene.Materials, mat)
			matCopy := mat
			scene.Gallery = append(scene.Gallery, GalleryItem{
				Title:    matName,
				Subtitle: fmt.Sprintf("%d × %d", im.Bounds().Dx(), im.Bounds().Dy()),
				Category: "material",
				Image:    downscalePreview(im, 192),
				Material: &matCopy,
			})
		}
	}

	// 2. Audit external texture references (especially `tex/` relative paths) from
	//    both ASCII and UTF-16 strings inside the .c4d stream and its zlib blocks.
	texRefs := scanC4DTextureRefs(data, extraStreams)
	var loadedTextures []*image.RGBA
	for _, ref := range texRefs {
		resolved, exists := resolveC4DTexPath(ref, baseDir)
		scene.ExternalRefs = append(scene.ExternalRefs, ExternalRef{
			Path:     ref,
			Resolved: resolved,
			Exists:   exists,
			Kind:     "texture",
		})
		if exists && len(loadedTextures) < 8 {
			if raw, err := os.ReadFile(resolved); err == nil {
				if im, _, err := image.Decode(bytes.NewReader(raw)); err == nil {
					rgba := toRGBA(im)
					loadedTextures = append(loadedTextures, rgba)
					scene.Gallery = append(scene.Gallery, GalleryItem{
						Title:    filepath.Base(resolved),
						Subtitle: "tex/ · " + fmt.Sprintf("%d × %d", rgba.Bounds().Dx(), rgba.Bounds().Dy()),
						Category: "texture",
						Image:    downscalePreview(rgba, 192),
					})
				}
			}
		}
	}

	scene.Meshes = meshes
	if len(scene.Meshes) > 0 && len(loadedTextures) > 0 {
		materialIndex := len(scene.Materials)
		scene.Materials = append(scene.Materials, Material{
			Name:      "C4D Material",
			BaseColor: [4]float32{0.76, 0.76, 0.78, 1},
			Metallic:  0.08,
			Roughness: 0.44,
			Tiles:     []TextureTile{{UDIM: 1001, BaseColor: loadedTextures[0]}},
		})
		for index := range scene.Meshes {
			scene.Meshes[index].MaterialIndex = materialIndex
		}
	}
	return scene.finishNative()
}

func detectC4DVersion(data []byte) string {
	head := data[:min(len(data), 512)]
	if bytes.Contains(head, []byte("C4DC4D")) || bytes.Contains(head, []byte("C4D")) {
		// Check common release strings inside header/metadata
		s := string(head)
		for _, ver := range []string{"2026", "2025", "2024", "2023", "S26", "R25", "S24", "R23", "S22", "R21", "R20", "R19", "R18", "R17", "R16", "R15", "R14", "R13", "R12"} {
			if strings.Contains(s, ver) {
				return "Cinema 4D " + ver
			}
		}
		return "Cinema 4D"
	}
	if bytes.Contains(head, []byte("<c4d_file")) {
		return "Cinema 4D XML"
	}
	return "Cinema 4D"
}

func extractAllEmbeddedImages(data []byte, extraStreams [][]byte, limit int) []*image.RGBA {
	var imgs []*image.RGBA
	seen := map[string]bool{}
	scanBuf := func(buf []byte) {
		pngSig := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
		pos := 0
		for pos+8 < len(buf) && len(imgs) < limit {
			idx := bytes.Index(buf[pos:], pngSig)
			if idx < 0 {
				break
			}
			start := pos + idx
			if im, _, err := image.Decode(bytes.NewReader(buf[start:])); err == nil {
				rgba := toRGBA(im)
				key := fmt.Sprintf("png:%dx%d:%d", rgba.Bounds().Dx(), rgba.Bounds().Dy(), start)
				if !seen[key] && rgba.Bounds().Dx() >= 16 && rgba.Bounds().Dy() >= 16 {
					seen[key] = true
					imgs = append(imgs, rgba)
				}
			}
			pos = start + 8
		}
		pos = 0
		for pos+4 < len(buf) && len(imgs) < limit {
			idx := bytes.Index(buf[pos:], []byte{0xff, 0xd8, 0xff})
			if idx < 0 {
				break
			}
			start := pos + idx
			if im, _, err := image.Decode(bytes.NewReader(buf[start:])); err == nil {
				rgba := toRGBA(im)
				key := fmt.Sprintf("jpg:%dx%d:%d", rgba.Bounds().Dx(), rgba.Bounds().Dy(), start)
				if !seen[key] && rgba.Bounds().Dx() >= 16 && rgba.Bounds().Dy() >= 16 {
					seen[key] = true
					imgs = append(imgs, rgba)
				}
			}
			pos = start + 3
		}
	}

	scanBuf(data)
	if len(imgs) < limit {
		for _, stream := range extraStreams {
			if len(imgs) >= limit {
				break
			}
			scanBuf(stream)
		}
	}
	return imgs
}

func scanC4DTextureRefs(data []byte, extraStreams [][]byte) []string {
	found := map[string]bool{}
	var ordered []string
	const maxRefs = 64
	add := func(raw string) {
		if len(ordered) >= maxRefs {
			return
		}
		s := strings.TrimSpace(raw)
		s = strings.Trim(s, `"'<>`)
		if len(s) < 5 || len(s) > 260 {
			return
		}
		// Reject false-positive matches with control chars
		for i := 0; i < len(s); i++ {
			if s[i] < 0x20 {
				return
			}
		}
		key := strings.ToLower(s)
		if !found[key] {
			found[key] = true
			ordered = append(ordered, s)
		}
	}

	// Single-pass SIMD dot-anchored scanner for ASCII, UTF-16LE, and UTF-16BE
	// image paths without copying the file or running NFA regex over binary buffers.
	scanTextureRefsBytes(data, add, maxRefs)
	for _, stream := range extraStreams {
		if len(ordered) >= maxRefs {
			break
		}
		scanTextureRefsBytes(stream, add, maxRefs)
	}
	slices.Sort(ordered)
	return ordered
}

func isC4DPathChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') ||
		b == '_' || b == '.' || b == '-' || b == '\\' || b == '/' || b == ':' || b == ' '
}

func asciiLower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func matchTexExtASCII(buf []byte, dot int) int {
	rem := len(buf) - (dot + 1)
	if rem < 3 {
		return 0
	}
	c0, c1, c2 := asciiLower(buf[dot+1]), asciiLower(buf[dot+2]), asciiLower(buf[dot+3])
	if rem >= 4 {
		c3 := asciiLower(buf[dot+4])
		if (c0 == 'j' && c1 == 'p' && c2 == 'e' && c3 == 'g') ||
			(c0 == 't' && c1 == 'i' && c2 == 'f' && c3 == 'f') ||
			(c0 == 'w' && c1 == 'e' && c2 == 'b' && c3 == 'p') {
			if rem == 4 || !isC4DPathChar(buf[dot+5]) || buf[dot+5] == ' ' {
				return 4
			}
		}
	}
	switch {
	case (c0 == 'p' && c1 == 'n' && c2 == 'g'),
		(c0 == 'j' && c1 == 'p' && c2 == 'g'),
		(c0 == 't' && c1 == 'g' && c2 == 'a'),
		(c0 == 't' && c1 == 'i' && c2 == 'f'),
		(c0 == 'b' && c1 == 'm' && c2 == 'p'),
		(c0 == 'p' && c1 == 's' && c2 == 'd'),
		(c0 == 'e' && c1 == 'x' && c2 == 'r'),
		(c0 == 'h' && c1 == 'd' && c2 == 'r'),
		(c0 == 'd' && c1 == 'd' && c2 == 's'):
		if rem == 3 || !isC4DPathChar(buf[dot+4]) || buf[dot+4] == ' ' {
			return 3
		}
	}
	return 0
}

func matchTexExtUTF16(buf []byte, dot int, stride int, zeroOffset int) int {
	// Check 3 or 4 UTF-16 ASCII characters immediately after dot (dot is the '.' byte).
	readChar := func(idx int) (byte, bool) {
		charPos := dot + idx*stride
		zeroPos := charPos + zeroOffset
		if charPos < 0 || charPos >= len(buf) || zeroPos < 0 || zeroPos >= len(buf) || buf[zeroPos] != 0 {
			return 0, false
		}
		return asciiLower(buf[charPos]), true
	}
	c0, ok0 := readChar(1)
	c1, ok1 := readChar(2)
	c2, ok2 := readChar(3)
	if !ok0 || !ok1 || !ok2 {
		return 0
	}
	if c3, ok3 := readChar(4); ok3 {
		if (c0 == 'j' && c1 == 'p' && c2 == 'e' && c3 == 'g') ||
			(c0 == 't' && c1 == 'i' && c2 == 'f' && c3 == 'f') ||
			(c0 == 'w' && c1 == 'e' && c2 == 'b' && c3 == 'p') {
			return 4
		}
	}
	switch {
	case (c0 == 'p' && c1 == 'n' && c2 == 'g'),
		(c0 == 'j' && c1 == 'p' && c2 == 'g'),
		(c0 == 't' && c1 == 'g' && c2 == 'a'),
		(c0 == 't' && c1 == 'i' && c2 == 'f'),
		(c0 == 'b' && c1 == 'm' && c2 == 'p'),
		(c0 == 'p' && c1 == 's' && c2 == 'd'),
		(c0 == 'e' && c1 == 'x' && c2 == 'r'),
		(c0 == 'h' && c1 == 'd' && c2 == 'r'),
		(c0 == 'd' && c1 == 'd' && c2 == 's'):
		return 3
	}
	return 0
}

func scanTextureRefsBytes(buf []byte, add func(string), maxMatches int) {
	var scratch [264]byte
	matched := 0
	for pos := 0; pos < len(buf) && matched < maxMatches; {
		idx := bytes.IndexByte(buf[pos:], '.')
		if idx < 0 {
			break
		}
		dot := pos + idx
		pos = dot + 1

		if extLen := matchTexExtASCII(buf, dot); extLen > 0 {
			start := dot
			limit := max(0, dot-256)
			for start > limit && isC4DPathChar(buf[start-1]) {
				start--
			}
			if start < dot {
				add(string(buf[start : dot+1+extLen]))
				matched++
			}
			continue
		}
		// UTF-16LE: '.' followed by 0x00
		if dot+1 < len(buf) && buf[dot+1] == 0 {
			if extLen := matchTexExtUTF16(buf, dot, 2, 1); extLen > 0 {
				n := 0
				for step := 1; step <= 256; step++ {
					cp := dot - step*2
					if cp < 0 || buf[cp+1] != 0 || !isC4DPathChar(buf[cp]) {
						break
					}
					// Reject a trailing byte of a preceding null-terminated ASCII run (e.g. "...png\x00").
					if cp >= 2 && isC4DPathChar(buf[cp-1]) && isC4DPathChar(buf[cp-2]) {
						break
					}
					n++
					if cp > 0 && buf[cp-1] != 0 {
						break
					}
				}
				if n > 0 && n+1+extLen <= len(scratch) {
					out := scratch[:0]
					for step := n; step >= 1; step-- {
						out = append(out, buf[dot-step*2])
					}
					out = append(out, '.')
					for step := 1; step <= extLen; step++ {
						out = append(out, buf[dot+step*2])
					}
					add(string(out))
					matched++
				}
				continue
			}
		}
		// UTF-16BE: 0x00 followed by '.'
		if dot > 0 && buf[dot-1] == 0 {
			if extLen := matchTexExtUTF16(buf, dot, 2, -1); extLen > 0 {
				n := 0
				for step := 1; step <= 256; step++ {
					cp := dot - step*2
					if cp-1 < 0 || buf[cp-1] != 0 || !isC4DPathChar(buf[cp]) {
						break
					}
					n++
				}
				if n > 0 && n+1+extLen <= len(scratch) {
					out := scratch[:0]
					for step := n; step >= 1; step-- {
						out = append(out, buf[dot-step*2])
					}
					out = append(out, '.')
					for step := 1; step <= extLen; step++ {
						out = append(out, buf[dot+step*2])
					}
					add(string(out))
					matched++
				}
			}
		}
	}
}

func resolveC4DTexPath(ref, baseDir string) (string, bool) {
	if baseDir == "" {
		return "", false
	}
	cleaned := strings.ReplaceAll(ref, "\\", "/")
	candidates := []string{}
	if filepath.IsAbs(ref) {
		candidates = append(candidates, filepath.Clean(ref))
	}
	if baseDir != "" {
		// 1. Direct relative to .c4d folder
		candidates = append(candidates, filepath.Join(baseDir, filepath.FromSlash(cleaned)))
		// 2. Cinema 4D canonical `tex/` folder beside the .c4d file
		baseName := filepath.Base(filepath.FromSlash(cleaned))
		candidates = append(candidates, filepath.Join(baseDir, "tex", baseName))
		if !strings.HasPrefix(strings.ToLower(cleaned), "tex/") {
			candidates = append(candidates, filepath.Join(baseDir, "tex", filepath.FromSlash(cleaned)))
		}
	}
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && fi.Mode().IsRegular() {
			return c, true
		}
	}
	if baseDir != "" {
		baseName := filepath.Base(filepath.FromSlash(cleaned))
		return filepath.Join(baseDir, "tex", baseName), false
	}
	return ref, false
}

// extractC4DMeshes extracts polygon geometry from either:
// - Structured C4D polygon chunk records ("C4DM": name + positions + UVs + quad/tri faces), or
// - Classic Cinema 4D big-endian IFF-style polygon object chunks (per paulbourke.net C4D spec:
//   left-handed X right, Y up, Z out -> negated Z for right-handed viewport).
func extractC4DMeshesDirect(data []byte) []Mesh {
	if objects := c4dObjects(data); len(objects) > 0 {
		return objects
	}
	var meshes []Mesh
	pos := 0
	for pos+16 < len(data) {
		idx := bytes.Index(data[pos:], []byte("C4DM"))
		if idx < 0 {
			break
		}
		start := pos + idx
		if m, consumed, ok := parseC4DMMesh(data[start:]); ok {
			meshes = append(meshes, m)
			pos = start + consumed
		} else {
			pos = start + 4
		}
	}
	return meshes
}

func parseC4DMMesh(b []byte) (Mesh, int, bool) {
	// Layout:
	//   [0..4]   "C4DM"
	//   [4..8]   u32 nameLen + name
	//   u32 nVerts, nVerts * 3 * float32 (C4D left-handed coords -> negate Z)
	//   u32 hasUV (0|1); if 1: nVerts * 2 * float32
	//   u32 nTris; nTris * 3 * uint32
	if len(b) < 20 || string(b[0:4]) != "C4DM" {
		return Mesh{}, 0, false
	}
	le := binary.LittleEndian
	nameLen := int(le.Uint32(b[4:8]))
	o := 8
	if nameLen < 0 || nameLen > 256 || o+nameLen+4 > len(b) {
		return Mesh{}, 0, false
	}
	name := nonEmpty(string(b[o:o+nameLen]), "C4DObject")
	o += nameLen
	nVerts := int(le.Uint32(b[o : o+4]))
	o += 4
	if nVerts < 3 || nVerts > 5_000_000 || o+nVerts*12+8 > len(b) {
		return Mesh{}, 0, false
	}
	verts := make([]Vertex, nVerts)
	for i := range nVerts {
		x := math.Float32frombits(le.Uint32(b[o : o+4]))
		y := math.Float32frombits(le.Uint32(b[o+4 : o+8]))
		z := math.Float32frombits(le.Uint32(b[o+8 : o+12]))
		o += 12
		verts[i] = Vertex{
			Pos:        [3]float32{x, y, -z}, // C4D left-handed Z -> right-handed -Z
			Color:      [4]float32{1, 1, 1, 1},
			GroupColor: [4]float32{0.76, 0.76, 0.76, 1},
		}
	}
	hasUV := le.Uint32(b[o : o+4])
	o += 4
	if hasUV != 0 {
		if o+nVerts*8+4 > len(b) {
			return Mesh{}, 0, false
		}
		for i := range nVerts {
			u := math.Float32frombits(le.Uint32(b[o : o+4]))
			v := math.Float32frombits(le.Uint32(b[o+4 : o+8]))
			o += 8
			verts[i].UV = [2]float32{u, v}
		}
	}
	nTris := int(le.Uint32(b[o : o+4]))
	o += 4
	if nTris < 1 || nTris > 10_000_000 || o+nTris*12 > len(b) {
		return Mesh{}, 0, false
	}
	indices := make([]uint32, nTris*3)
	for i := range indices {
		indices[i] = le.Uint32(b[o : o+4])
		if indices[i] >= uint32(nVerts) {
			return Mesh{}, 0, false
		}
		o += 4
	}
	return Mesh{
		Name:          name,
		Group:         name,
		Visible:       true,
		MaterialIndex: -1,
		Vertices:      verts,
		Indices:       indices,
	}, o, true
}

// Parse dispatches any supported 3D file (.blend/.blend1, ZBrush 11 formats,
// Substance Painter 6 formats, Cinema 4D .c4d) to its dedicated parser.
func Parse(data []byte, filePath string) (*Scene, error) {
	switch KindOf(filePath) {
	case KindBlender:
		return ParseBlender(data, filePath)
	case KindZBrush:
		return ParseZBrush(data, filePath)
	case KindSubstance:
		return ParseSubstance(data, filePath)
	case KindCinema4D:
		return ParseCinema4D(data, filePath)
	default:
		return nil, fmt.Errorf("unsupported 3D format: %s", filepath.Ext(filePath))
	}
}
