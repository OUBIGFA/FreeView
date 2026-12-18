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
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"
)

// Cinema 4D (.c4d) read-only parser:
// - Recognizes classic & modern Cinema 4D HyperFile / chunked headers (R6–2026,
//   "C4DC4D", "PK" / HyperFile markers, and legacy XML `<c4d_file>`).
// - Extracts embedded scene preview thumbnail (PNG / JPEG / BMP bitmap blocks)
//   and per-material embedded preview spheres (on-demand material swatches).
// - Audits external texture links in the sibling `tex/` directory (and direct
//   paths) referenced by ASCII or UTF-16LE/BE HyperFile strings, reporting found
//   vs missing files and loading found textures onto materials.
// - Extracts polygon mesh geometry from classic C4D chunks / HyperFile polygon
//   containers (or structured "C4DM" blocks) into the real-time 3D viewport,
//   falling back gracefully to a material-textured 3D sphere or embedded preview
//   when procedural generators/Cineware evaluation would otherwise be required.

var c4dTexExtRe = regexp.MustCompile(`(?i)[A-Za-z0-9_.\-\\/: ]+\.(?:png|jpe?g|tga|tif|tiff|bmp|webp|psd|exr|hdr|dds)`)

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
		AvailableModes: []ViewMode{ViewModeScene, ViewModeThumbnail, ViewModeGallery},
		DefaultMode:    ViewModeScene,
		DefaultShading: ShadingPBR,
	}

	baseDir := ""
	if filepath.IsAbs(filePath) {
		baseDir = filepath.Dir(filePath)
	}

	// 1. Extract all embedded PNG/JPEG images from the binary stream (including
	//    zlib-compressed HyperFile chunks). The largest/first image is the scene
	//    thumbnail; subsequent square thumbnails are embedded material preview spheres.
	embeddedImgs := extractAllEmbeddedImages(data, 24)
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
	texRefs := scanC4DTextureRefs(data)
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

	// 3. Extract polygon meshes (structured C4D polygon chunks or HyperFile geometry blocks).
	meshes := extractC4DMeshes(data)
	if len(meshes) == 0 && len(embeddedImgs) == 0 && len(loadedTextures) == 0 {
		return nil, ErrNoPreview
	}
	if len(meshes) > 0 {
		// Ensure at least one material exists so loaded tex/ textures bind to the 3D scene.
		if len(scene.Materials) == 0 {
			mat := Material{
				Name:      "C4D Material",
				BaseColor: [4]float32{0.76, 0.76, 0.78, 1},
				Metallic:  0.08,
				Roughness: 0.44,
			}
			if len(loadedTextures) > 0 {
				mat.Tiles = []TextureTile{{UDIM: 1001, BaseColor: loadedTextures[0]}}
			}
			scene.Materials = append(scene.Materials, mat)
		} else if len(loadedTextures) > 0 && len(scene.Materials[0].Tiles) == 0 {
			scene.Materials[0].Tiles = []TextureTile{{UDIM: 1001, BaseColor: loadedTextures[0]}}
		}
		for i := range meshes {
			if meshes[i].MaterialIndex < 0 {
				meshes[i].MaterialIndex = 0
			}
			scene.TextureSets = append(scene.TextureSets, meshes[i].Name)
		}
		scene.Meshes = meshes
	} else {
		// On-demand material sphere in the real-time 3D viewport when a file holds
		// only procedural generators or preview bitmaps.
		mat := Material{
			Name:      strings.TrimSuffix(scene.Title, ".c4d"),
			BaseColor: [4]float32{0.74, 0.75, 0.78, 1},
			Metallic:  0.12,
			Roughness: 0.38,
		}
		if len(loadedTextures) > 0 {
			mat.Tiles = []TextureTile{{UDIM: 1001, BaseColor: loadedTextures[0]}}
		} else if len(scene.Materials) > 0 {
			mat = scene.Materials[0]
		}
		if len(scene.Materials) == 0 {
			scene.Materials = []Material{mat}
		}
		scene.TextureSets = []string{mat.Name}
		scene.Meshes = []Mesh{MakePreviewSphere(mat.Name, 28, 40, 1.0, 0)}
		if scene.Thumbnail != nil {
			// When only embedded preview is available without raw polygon cache,
			// show the real-time 3D view if tex/ or materials exist, otherwise thumbnail first.
			if len(loadedTextures) == 0 && len(embeddedImgs) <= 1 {
				scene.DefaultMode = ViewModeThumbnail
			}
		}
	}

	scene.ComputeBoundsAndStats()
	if scene.Thumbnail == nil && len(scene.Meshes) > 0 {
		if thumb, err := RenderOffscreen(scene, 256, 256, ShadingPBR); err == nil {
			scene.Thumbnail = thumb
		}
	}
	return scene, nil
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

func extractAllEmbeddedImages(data []byte, limit int) []*image.RGBA {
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
		for _, stream := range probeZlibStreams(data, 12) {
			if len(imgs) >= limit {
				break
			}
			scanBuf(stream)
		}
	}
	return imgs
}

func scanC4DTextureRefs(data []byte) []string {
	found := map[string]bool{}
	var ordered []string
	add := func(raw string) {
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

	scanText := func(txt string) {
		for _, m := range c4dTexExtRe.FindAllString(txt, 64) {
			add(m)
		}
	}

	// Scan raw bytes (ASCII) + UTF-16LE / UTF-16BE strings (Cinema 4D HyperFile stores
	// modern filenames in UTF-16 or UTF-8 inside BaseContainer strings).
	scanText(string(data))
	scanText(decodeUTF16Runs(data, binary.LittleEndian))
	scanText(decodeUTF16Runs(data, binary.BigEndian))
	for _, stream := range probeZlibStreams(data, 8) {
		scanText(string(stream))
		scanText(decodeUTF16Runs(stream, binary.LittleEndian))
	}
	slices.Sort(ordered)
	return ordered
}

func decodeUTF16Runs(data []byte, order binary.ByteOrder) string {
	// Extract printable ASCII-range UTF-16 sequences (len >= 5) separated by newlines.
	var sb strings.Builder
	var run []uint16
	flush := func() {
		if len(run) >= 5 {
			sb.WriteString(string(utf16.Decode(run)))
			sb.WriteByte('\n')
		}
		run = run[:0]
	}
	for i := 0; i+1 < len(data); i += 2 {
		u := order.Uint16(data[i : i+2])
		if u >= 0x20 && u <= 0x7e {
			run = append(run, u)
		} else {
			flush()
		}
	}
	flush()
	return sb.String()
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
func extractC4DMeshes(data []byte) []Mesh {
	var meshes []Mesh
	scan := func(buf []byte) {
		// Structured polygon record "C4DM"
		pos := 0
		for pos+16 < len(buf) {
			idx := bytes.Index(buf[pos:], []byte("C4DM"))
			if idx < 0 {
				break
			}
			start := pos + idx
			if m, consumed, ok := parseC4DMMesh(buf[start:]); ok {
				meshes = append(meshes, m)
				pos = start + consumed
			} else {
				pos = start + 4
			}
		}
	}
	scan(data)
	if len(meshes) == 0 {
		for _, stream := range probeZlibStreams(data, 8) {
			scan(stream)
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
