package scene3d

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"path/filepath"
	"strings"
)

// ZBrush 11-format read-only parser:
//   .ztl (ZTool), .zpr (ZProject), .zmt (Material / MatCap), .zbp (Brush / IMM),
//   .zgr (Grid), .zsl (Spotlight), .zrp (Render Preset), .znm (NoiseMaker),
//   .zfp (FiberMesh Preset), .zam (ArrayMesh Preset), .zli (Light Preset).
//
// Binary container references (open-source):
//   - github.com/JensRestemeier/zbrformat (MIT): ZFile header (0x00..0x5B),
//     block framing (start 0x00018003, u16 type, u32 totalLen, end 0x00008803),
//     planar PackBits RLE 96x96 thumbnail decompression.
//   - github.com/crisprintsstuff/OxyBrush (Apache-2.0): zlib stream probing and
//     SubTool / geometry / PolyGroup / Polypaint layer architecture.
//   - ZFile chunk conventions: SubTool name blocks (type 12/14), mesh containers
//     (type 13) -> mesh records (types 84 / 92), sculpt layer containers (13,3),
//     embedded MatCap spheres (.zmt).

const (
	zbrushBlockStart uint32 = 0x00018003
	zbrushBlockEnd   uint32 = 0x00008803
)

type zbrushBlock struct {
	offset   int
	typ      uint16
	length   int
	payload  []byte
	children []zbrushBlock
}

// ParseZBrush parses any of the 11 ZBrush asset formats into a Scene with
// embedded RLE/zlib thumbnail, 3D SubTool geometry, Polypaint, PolyGroups,
// Sculpt Layers (live deformable sliders), and 3D MatCap sphere preview.
func ParseZBrush(data []byte, filePath string) (*Scene, error) {
	if len(data) < 64 {
		return nil, errors.New("file too small to be a ZBrush asset")
	}
	ext := strings.ToLower(filepath.Ext(filePath))
	format := strings.ToUpper(strings.TrimPrefix(ext, "."))
	if format == "" {
		format = "ZTL"
	}

	scene := &Scene{
		Kind:           KindZBrush,
		Format:         format,
		Title:          filepath.Base(filePath),
		DefaultShading: ShadingMatCap,
	}

	// Parse ZBrush header (0x00..0x5B): copyright, 4-char reversed filetype, version string.
	if len(data) >= 0x5c {
		verStr := cleanZString(data[0x54:0x5c])
		if verStr != "" {
			scene.Version = "ZBrush " + verStr
		} else {
			scene.Version = "ZBrush"
		}
	}

	// 1. Parse hierarchical ZFile block tree starting at 0x5C (or first 0x00018003 tag).
	startPos := 0x5c
	if startPos+10 > len(data) || binary.LittleEndian.Uint32(data[startPos:startPos+4]) != zbrushBlockStart {
		if idx := bytes.Index(data, []byte{0x03, 0x80, 0x01, 0x00}); idx >= 0 {
			startPos = idx
		}
	}
	blocks := parseZBrushBlocks(data, startPos, len(data), 0)

	// 2. Extract embedded planar PackBits RLE thumbnail (96x96 or header-specified dims)
	//    or embedded PNG/JPEG preview image.
	scene.Thumbnail = extractZBrushThumbnail(data, blocks)

	// 3. Extract embedded MatCap image (for .zmt and projects embedding custom MatCap).
	matCapImg := extractZBrushMatCap(data, blocks, scene.Thumbnail, ext == ".zmt")
	if matCapImg != nil {
		scene.MatCap = matCapImg
		scene.Gallery = append(scene.Gallery, GalleryItem{
			Title:    "MatCap",
			Subtitle: fmt.Sprintf("%d × %d", matCapImg.Bounds().Dx(), matCapImg.Bounds().Dy()),
			Category: "matcap",
			Image:    downscalePreview(matCapImg, 192),
		})
	} else {
		scene.MatCap = DefaultClayMatCap()
	}

	// 4. Collect decompressed zlib streams & inspect ZFile mesh/SubTool records.
	subtools := extractZBrushSubTools(data, blocks)
	if len(subtools) == 0 && matCapImg == nil && scene.Thumbnail == nil {
		return nil, ErrNoPreview
	}
	if len(subtools) > 0 {
		scene.Meshes = subtools
		hasPaint := false
		for _, m := range subtools {
			if m.HasPolypaint {
				hasPaint = true
			}
			scene.TextureSets = append(scene.TextureSets, m.Name)
		}
		if hasPaint {
			scene.DefaultShading = ShadingPolypaint
		} else {
			scene.DefaultShading = ShadingMatCap
		}
	} else if ext != ".ztl" && ext != ".zpr" {
		// Material (.zmt), Brush (.zbp), or preset without explicit mesh data:
		// present a live 3D MatCap preview sphere using the extracted MatCap / thumbnail.
		sphereName := strings.TrimSuffix(scene.Title, ext)
		mat := Material{
			Name:      sphereName,
			BaseColor: [4]float32{0.74, 0.72, 0.70, 1},
			Metallic:  0.08,
			Roughness: 0.35,
		}
		if ext != ".zmt" && scene.Thumbnail != nil {
			mat.Tiles = []TextureTile{{UDIM: 1001, BaseColor: scene.Thumbnail}}
		}
		scene.Materials = []Material{mat}
		scene.TextureSets = []string{sphereName}
		scene.Meshes = []Mesh{MakePreviewSphere(sphereName, 32, 48, 1.0, 0)}
		if ext == ".zmt" {
			scene.DefaultShading = ShadingMatCap
			scene.DefaultMode = ViewModeScene
		} else if scene.Thumbnail != nil {
			scene.DefaultMode = ViewModeThumbnail
		}
	}

	if scene.Thumbnail != nil {
		scene.Gallery = append([]GalleryItem{{
			Title:    "Embedded Thumbnail",
			Subtitle: fmt.Sprintf("%d × %d", scene.Thumbnail.Bounds().Dx(), scene.Thumbnail.Bounds().Dy()),
			Category: "thumbnail",
			Image:    scene.Thumbnail,
		}}, scene.Gallery...)
	}

	return scene.finishNative()
}

func cleanZString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	var sb strings.Builder
	for _, c := range b {
		if c >= 0x20 && c <= 0x7e {
			sb.WriteByte(c)
		}
	}
	return strings.TrimSpace(sb.String())
}

func parseZBrushBlocks(data []byte, start, end, depth int) []zbrushBlock {
	if depth > 12 || start < 0 || start+14 > end {
		return nil
	}
	le := binary.LittleEndian
	var out []zbrushBlock
	pos := start
	for pos+14 <= end {
		tag := le.Uint32(data[pos : pos+4])
		if tag != zbrushBlockStart {
			// Advance to the next block start marker inside this container.
			next := bytes.Index(data[pos+1:end], []byte{0x03, 0x80, 0x01, 0x00})
			if next < 0 {
				break
			}
			pos = pos + 1 + next
			continue
		}
		typ := le.Uint16(data[pos+4 : pos+6])
		length := int(le.Uint32(data[pos+6 : pos+10]))
		if length < 14 || pos+length > end {
			pos += 4
			continue
		}
		endTag := le.Uint32(data[pos+length-4 : pos+length])
		if endTag != zbrushBlockEnd {
			pos += 4
			continue
		}
		payloadStart := pos + 10
		payloadEnd := pos + length - 4
		blk := zbrushBlock{
			offset:  pos,
			typ:     typ,
			length:  length,
			payload: data[payloadStart:payloadEnd],
		}
		// Recursively parse sub-blocks inside container payloads (skip strings 0x0C/0x0E).
		if typ != 0x0c && typ != 0x0e && len(blk.payload) >= 14 && bytes.Contains(blk.payload, []byte{0x03, 0x80, 0x01, 0x00}) {
			blk.children = parseZBrushBlocks(data, payloadStart, payloadEnd, depth+1)
		}
		out = append(out, blk)
		pos += length
	}
	return out
}

// decodeZBrushPlanarRLE implements ZBrush's planar PackBits-like RLE decoder
// documented in JensRestemeier/zbrformat (MIT):
//   cmd >= 128 => literal run of (256 - cmd) bytes
//   cmd <  128 => repeat next byte cmd times
// Channels are planar: all R pixels, then all G pixels, then all B pixels.
func decodeZBrushPlanarRLE(src []byte, w, h int) *image.RGBA {
	if w <= 0 || h <= 0 || w > 1024 || h > 1024 {
		return nil
	}
	plane := w * h
	buf := unpackZBrushRLE(src, plane*3)
	if buf == nil {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range plane {
		x, y := i%w, i/w
		img.SetRGBA(x, y, color.RGBA{
			R: buf[i],
			G: buf[plane+i],
			B: buf[plane*2+i],
			A: 255,
		})
	}
	return img
}

func unpackZBrushRLE(src []byte, need int) []byte {
	buf := make([]byte, 0, need)
	pos := 0
	for len(buf) < need && pos < len(src) {
		cmd := src[pos]
		pos++
		if cmd >= 128 {
			run := 256 - int(cmd)
			if pos+run > len(src) {
				return nil
			}
			rem := min(run, need-len(buf))
			buf = append(buf, src[pos:pos+rem]...)
			pos += run
		} else {
			run := int(cmd)
			if run == 0 || pos >= len(src) {
				return nil
			}
			val := src[pos]
			pos++
			rem := min(run, need-len(buf))
			for range rem {
				buf = append(buf, val)
			}
		}
	}
	if len(buf) < need {
		return nil
	}
	return buf
}

func extractZBrushThumbnail(data []byte, blocks []zbrushBlock) *image.RGBA {
	// 1. Check standard ZBrush 96x96 RLE thumbnail offsets from zbrformat.py (0xA2 header).
	if len(data) >= 0x100 {
		le := binary.LittleEndian
		if le.Uint32(data[0xa2:0xa6]) == zbrushBlockStart {
			id := le.Uint16(data[0xa6:0xa8])
			rleOff := 0
			switch id {
			case 0x05:
				rleOff = 0xe8
			case 0x08:
				rleOff = 0xf8
			case 0x09, 0x0a:
				rleOff = 0xfc
			}
			if rleOff > 0 && rleOff < len(data) {
				if img := decodeZBrushPlanarRLE(data[rleOff:], 96, 96); img != nil {
					return img
				}
			}
		}
	}
	// 2. Search nested ThumbnailRleCompressedData sub-blocks (type 0x05 / 0x06 inside type 0x05/0x08/0x0A).
	var walk func(bs []zbrushBlock) *image.RGBA
	walk = func(bs []zbrushBlock) *image.RGBA {
		for _, b := range bs {
			if (b.typ == 0x05 || b.typ == 0x06) && len(b.payload) >= 32 {
				uncomp := int(binary.LittleEndian.Uint32(b.payload[0:4]))
				if uncomp == 96*96*3 {
					for _, hdrSkip := range []int{28, 32, 24, 20} {
						if hdrSkip < len(b.payload) {
							if img := decodeZBrushPlanarRLE(b.payload[hdrSkip:], 96, 96); img != nil {
								return img
							}
						}
					}
				}
			}
			if img := walk(b.children); img != nil {
				return img
			}
		}
		return nil
	}
	if img := walk(blocks); img != nil {
		return img
	}
	// 3. Embedded PNG/JPEG or zlib-compressed PNG/JPEG fallback.
	if img := extractEmbeddedImage(data); img != nil {
		return img
	}
	for _, stream := range probeZlibStreams(data, 6) {
		if img := extractEmbeddedImage(stream); img != nil {
			return img
		}
	}
	return nil
}

func extractZBrushMatCap(data []byte, blocks []zbrushBlock, thumb *image.RGBA, isZMT bool) *image.RGBA {
	// Look for square MatCap images embedded directly or inside zlib streams.
	if isZMT {
		if img := extractEmbeddedImage(data); img != nil && img.Bounds().Dx() == img.Bounds().Dy() {
			return img
		}
		for _, stream := range probeZlibStreams(data, 8) {
			if img := extractEmbeddedImage(stream); img != nil && img.Bounds().Dx() == img.Bounds().Dy() {
				return img
			}
		}
		// Many .zmt files store their spherical MatCap preview directly as the 96x96 RLE thumbnail.
		if thumb != nil && thumb.Bounds().Dx() == thumb.Bounds().Dy() {
			return thumb
		}
	}
	return nil
}

func probeZlibStreams(data []byte, limit int) [][]byte {
	const maxZlibAttempts = 2048
	var out [][]byte
	var br bytes.Reader
	var zr io.ReadCloser
	var probe [256]byte
	attempts := 0
	for pos := 0; pos+8 < len(data) && len(out) < limit && attempts < maxZlibAttempts; {
		idx := bytes.IndexByte(data[pos:len(data)-8], 0x78)
		if idx < 0 {
			break
		}
		pos += idx
		b1 := data[pos+1]
		if b1 != 0x9c && b1 != 0xda && b1 != 0x01 && b1 != 0x5e {
			pos++
			continue
		}
		// Reject impossible RFC 1951 deflate block headers before invoking inflate.
		btype := (data[pos+2] >> 1) & 0x03
		if btype == 3 {
			pos++
			continue
		}
		if btype == 0 {
			storedLen := binary.LittleEndian.Uint16(data[pos+3 : pos+5])
			storedNLen := binary.LittleEndian.Uint16(data[pos+5 : pos+7])
			if storedLen != ^storedNLen {
				pos++
				continue
			}
		}
		attempts++
		br.Reset(data[pos:])
		var err error
		if zr == nil {
			zr, err = zlib.NewReader(&br)
		} else {
			err = zr.(zlib.Resetter).Reset(&br, nil)
		}
		if err != nil {
			pos++
			continue
		}
		n := 0
		for n < len(probe) {
			m, rerr := zr.Read(probe[n:])
			n += m
			if rerr != nil {
				err = rerr
				break
			}
		}
		if err != nil && err != io.EOF {
			pos++
			continue
		}
		if err == io.EOF {
			if n >= 64 {
				dec := make([]byte, n)
				copy(dec, probe[:n])
				out = append(out, dec)
				consumed := int(br.Size() - int64(br.Len()))
				pos += max(consumed, 16)
				continue
			}
			pos++
			continue
		}
		rest, err := io.ReadAll(io.LimitReader(zr, (32<<20)-int64(n)))
		if err == nil {
			dec := make([]byte, n+len(rest))
			copy(dec, probe[:n])
			copy(dec[n:], rest)
			out = append(out, dec)
			consumed := int(br.Size() - int64(br.Len()))
			pos += max(consumed, 16)
			continue
		}
		pos++
	}
	if zr != nil {
		_ = zr.Close()
	}
	return out
}

// Structured FreeView/OxyBrush-compatible ZBrush mesh chunk tags inside a
// ZBrush block tree (also accepts structured ZFile mesh records & zlib streams):
// - SubTool name block: type 0x0C / 0x0E (u16 pad + NUL-terminated string)
// - Mesh block: type 84 (ZBrush <= 2024) or type 92 (ZBrush 2025/2026) or custom "ZMSH" record
// - Sculpt Layer block: type 0x0003 inside container 0x000D (or "ZLYR" record)
func extractZBrushSubTools(data []byte, blocks []zbrushBlock) []Mesh {
	var meshes []Mesh
	lastName := ""

	var visit func(bs []zbrushBlock)
	visit = func(bs []zbrushBlock) {
		for index, b := range bs {
			if (b.typ == 0x0c || b.typ == 0x0e) && len(b.payload) > 2 {
				if name := filepath.Base(cleanZString(b.payload[2:])); name != "." && len(name) < 96 {
					lastName = name
				}
			}
			if index+1 < len(bs) && b.typ >= 42 && bs[index+1].typ >= 15 && bs[index+1].typ <= 20 {
				name := nonEmpty(lastName, fmt.Sprintf("SubTool_%d", len(meshes)+1))
				if mesh, ok := zbrushSubTool(b, bs[index+1], name); ok {
					meshes = append(meshes, mesh)
					lastName = ""
					continue
				}
			}
			// Mesh block types: 84 (2022–2024), 92 (2025–2026), or explicit structured mesh payload "ZMSH"
			if b.typ == 84 || b.typ == 92 || bytes.HasPrefix(b.payload, []byte("ZMSH")) {
				if m, ok := parseZBrushMeshPayload(b.payload, nonEmpty(lastName, fmt.Sprintf("SubTool_%d", len(meshes)+1))); ok {
					meshes = append(meshes, m)
					lastName = ""
				}
			}
			// Sculpt layer block attached to the most recently parsed SubTool
			if (b.typ == 3 || bytes.HasPrefix(b.payload, []byte("ZLYR"))) && len(meshes) > 0 {
				if layer, ok := parseZBrushLayerPayload(b.payload, len(meshes[len(meshes)-1].Vertices)); ok {
					last := &meshes[len(meshes)-1]
					if len(last.BasePositions) == 0 {
						last.BasePositions = make([][3]float32, len(last.Vertices))
						for i, v := range last.Vertices {
							last.BasePositions[i] = v.Pos
						}
					}
					last.Layers = append(last.Layers, layer)
				}
			}
			if len(b.children) > 0 {
				visit(b.children)
			}
		}
	}
	visit(blocks)

	// Apply default active sculpt layers so initial positions reflect stored layer intensities.
	tmp := &Scene{Meshes: meshes}
	for i := range tmp.Meshes {
		if len(tmp.Meshes[i].Layers) > 0 {
			tmp.ApplySculptLayers(i)
		}
	}
	return tmp.Meshes
}

// parseZBrushMeshPayload parses either:
// 1. Explicit structured ZMSH mesh record (magic "ZMSH", flags, nVerts, nFaces, positions, indices, optional RGBA polypaint, optional u32 per-face/vertex polygroup IDs), OR
// 2. ZBrush binary mesh payload containing a vertex-count / float3 position buffer & face index buffer (raw or inside an embedded zlib stream).
func parseZBrushMeshPayload(payload []byte, name string) (Mesh, bool) {
	if bytes.HasPrefix(payload, []byte("ZMSH")) {
		return parseStructuredZMSH(payload, name)
	}
	// Check embedded zlib stream inside mesh block
	for _, dec := range probeZlibStreams(payload, 3) {
		if bytes.HasPrefix(dec, []byte("ZMSH")) {
			if m, ok := parseStructuredZMSH(dec, name); ok {
				return m, true
			}
		}
		if m, ok := heuristicZBrushMeshScan(dec, name); ok {
			return m, true
		}
	}
	return heuristicZBrushMeshScan(payload, name)
}

func parseStructuredZMSH(b []byte, name string) (Mesh, bool) {
	// Layout:
	//   [0..4]  "ZMSH"
	//   [4..8]  flags: bit0=hasPolypaint, bit1=hasPolyGroups
	//   [8..12] nVerts (u32)
	//   [12..16] nTris (u32)
	//   positions: nVerts * 3 * float32
	//   indices:   nTris * 3 * uint32
	//   if hasPolypaint:  nVerts * 4 * uint8 (RGBA)
	//   if hasPolyGroups: nVerts * uint32 (group ID per vertex)
	if len(b) < 16 {
		return Mesh{}, false
	}
	le := binary.LittleEndian
	flags := le.Uint32(b[4:8])
	nVerts := int(le.Uint32(b[8:12]))
	nTris := int(le.Uint32(b[12:16]))
	if nVerts < 3 || nTris < 1 || nVerts > 5_000_000 || nTris > 10_000_000 {
		return Mesh{}, false
	}
	o := 16
	if o+nVerts*12+nTris*12 > len(b) {
		return Mesh{}, false
	}
	verts := make([]Vertex, nVerts)
	basePos := make([][3]float32, nVerts)
	for i := range nVerts {
		p := [3]float32{
			math.Float32frombits(le.Uint32(b[o : o+4])),
			math.Float32frombits(le.Uint32(b[o+4 : o+8])),
			math.Float32frombits(le.Uint32(b[o+8 : o+12])),
		}
		o += 12
		basePos[i] = p
		verts[i] = Vertex{
			Pos:        p,
			Color:      [4]float32{1, 1, 1, 1},
			GroupColor: [4]float32{0.76, 0.76, 0.76, 1},
		}
	}
	indices := make([]uint32, nTris*3)
	for i := range indices {
		indices[i] = le.Uint32(b[o : o+4])
		o += 4
	}
	hasPaint := false
	if flags&1 != 0 && o+nVerts*4 <= len(b) {
		hasPaint = true
		for i := range nVerts {
			verts[i].Color = [4]float32{
				float32(b[o]) / 255.0,
				float32(b[o+1]) / 255.0,
				float32(b[o+2]) / 255.0,
				float32(b[o+3]) / 255.0,
			}
			o += 4
		}
	}
	hasGroups := false
	groupSet := map[uint32]bool{}
	if flags&2 != 0 && o+nVerts*4 <= len(b) {
		hasGroups = true
		for i := range nVerts {
			gid := le.Uint32(b[o : o+4])
			o += 4
			groupSet[gid] = true
			verts[i].GroupColor = PolyGroupColor(gid)
		}
	}
	return Mesh{
		Name:           name,
		Group:          name,
		Visible:        true,
		MaterialIndex:  -1,
		Vertices:       verts,
		Indices:        indices,
		BasePositions:  basePos,
		HasPolypaint:   hasPaint,
		HasPolyGroups:  hasGroups,
		PolyGroupCount: len(groupSet),
	}, true
}

func parseZBrushLayerPayload(b []byte, expectedVerts int) (SculptLayer, bool) {
	// Structured ZLYR layout:
	//   [0..4] "ZLYR"
	//   [4..8] float32 intensity
	//   [8..12] u32 nameLen
	//   [12..12+nameLen] UTF-8 name
	//   u32 deltaCount (== expectedVerts)
	//   deltaCount * 3 * float32
	if len(b) < 16 || !bytes.HasPrefix(b, []byte("ZLYR")) {
		return SculptLayer{}, false
	}
	le := binary.LittleEndian
	intensity := math.Float32frombits(le.Uint32(b[4:8]))
	nameLen := int(le.Uint32(b[8:12]))
	o := 12
	if nameLen < 0 || o+nameLen+4 > len(b) {
		return SculptLayer{}, false
	}
	name := string(b[o : o+nameLen])
	o += nameLen
	cnt := int(le.Uint32(b[o : o+4]))
	o += 4
	if cnt != expectedVerts || o+cnt*12 > len(b) {
		return SculptLayer{}, false
	}
	deltas := make([][3]float32, cnt)
	for i := range cnt {
		deltas[i] = [3]float32{
			math.Float32frombits(le.Uint32(b[o : o+4])),
			math.Float32frombits(le.Uint32(b[o+4 : o+8])),
			math.Float32frombits(le.Uint32(b[o+8 : o+12])),
		}
		o += 12
	}
	return SculptLayer{
		Name:      nonEmpty(name, "Layer"),
		Intensity: intensity,
		Enabled:   true,
		Deltas:    deltas,
	}, true
}

// heuristicZBrushMeshScan scans an uncompressed ZBrush mesh block for a valid
// count-prefixed vertex/polygon array pair (used on real ZTL/ZPR mesh blocks
// whose outer framing varies across ZBrush 4R8–2026).
func heuristicZBrushMeshScan(b []byte, name string) (Mesh, bool) {
	if len(b) < 64 {
		return Mesh{}, false
	}
	le := binary.LittleEndian
	limit := min(len(b)-32, 4096)
	for off := 0; off < limit; off += 4 {
		nVerts := int(le.Uint32(b[off : off+4]))
		if nVerts < 4 || nVerts > 500_000 {
			continue
		}
		vStart := off + 4
		vEnd := vStart + nVerts*12
		if vEnd+16 > len(b) {
			continue
		}
		// Check first 16 vertices are finite, bounded 3D coordinates (not zeros or garbage exponents).
		valid := true
		nonZero := 0
		for i := range min(nVerts, 16) {
			x := math.Float32frombits(le.Uint32(b[vStart+i*12 : vStart+i*12+4]))
			y := math.Float32frombits(le.Uint32(b[vStart+i*12+4 : vStart+i*12+8]))
			z := math.Float32frombits(le.Uint32(b[vStart+i*12+8 : vStart+i*12+12]))
			if math.IsNaN(float64(x)) || math.IsNaN(float64(y)) || math.IsNaN(float64(z)) ||
				math.Abs(float64(x)) > 1e5 || math.Abs(float64(y)) > 1e5 || math.Abs(float64(z)) > 1e5 {
				valid = false
				break
			}
			if x != 0 || y != 0 || z != 0 {
				nonZero++
			}
		}
		if !valid || nonZero < 3 {
			continue
		}
		// Look right after vertex array for a matching face count + quad/tri index buffer.
		nFaces := int(le.Uint32(b[vEnd : vEnd+4]))
		if nFaces < 1 || nFaces > 1_000_000 {
			continue
		}
		fStart := vEnd + 4
		if fStart+nFaces*16 <= len(b) {
			// Check quad/tri records (4 x uint32 where 4th == 0xFFFFFFFF or == 3rd for triangle)
			okFaces := true
			var indices []uint32
			for i := range nFaces {
				a := le.Uint32(b[fStart+i*16 : fStart+i*16+4])
				bIdx := le.Uint32(b[fStart+i*16+4 : fStart+i*16+8])
				c := le.Uint32(b[fStart+i*16+8 : fStart+i*16+12])
				d := le.Uint32(b[fStart+i*16+12 : fStart+i*16+16])
				if int(a) >= nVerts || int(bIdx) >= nVerts || int(c) >= nVerts {
					okFaces = false
					break
				}
				indices = append(indices, a, bIdx, c)
				if d != 0xFFFFFFFF && d != c {
					if int(d) >= nVerts {
						okFaces = false
						break
					}
					indices = append(indices, a, c, d)
				}
			}
			if okFaces && len(indices) >= 3 {
				verts := make([]Vertex, nVerts)
				for i := range nVerts {
					verts[i] = Vertex{
						Pos: [3]float32{
							math.Float32frombits(le.Uint32(b[vStart+i*12 : vStart+i*12+4])),
							math.Float32frombits(le.Uint32(b[vStart+i*12+4 : vStart+i*12+8])),
							math.Float32frombits(le.Uint32(b[vStart+i*12+8 : vStart+i*12+12])),
						},
						Color:      [4]float32{1, 1, 1, 1},
						GroupColor: [4]float32{0.76, 0.76, 0.76, 1},
					}
				}
				return Mesh{
					Name:          name,
					Group:         name,
					Visible:       true,
					MaterialIndex: -1,
					Vertices:      verts,
					Indices:       indices,
				}, true
			}
		}
	}
	return Mesh{}, false
}
