package scene3d

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/pierrec/lz4/v4"
	"github.com/scigolib/hdf5"
)

// Substance 3D Painter parser covering all 6 formats:
//   - .spp  : Substance Painter Project (HDF5 container: paint/scene.assbin,
//             paint/document.bin HBO v0/v1, texture-cache LZ4 GL readbacks,
//             resources/*.image, embedded thumbnail, multi-UDIM PBR + channel solo + Texture Sets)
//   - .spt  : Substance Painter Template (HDF5 container with document/settings/thumbnail)
//   - .spsm : Smart Material preset (HDF5/binary with thumbnail + channel swatches -> 3D preview sphere)
//   - .spmsk: Smart Mask preset (HDF5/binary with thumbnail + mask preview)
//   - .sppr : Brush / Tool / Material Preset
//   - .spexp: Export Preset (JSON / HDF5 preset configuration)
//
// Format layout references (MIT licensed open-source projects):
//   - github.com/Aalzard/subcraft (MIT): paint/scene.assbin & HBO v1 class table layout
//   - github.com/zayphir/spp-to-pawpaint (MIT): QVariantMap texture-cache & channel bit/index normalization
//   - github.com/LucyWolf/spp-zu-tcraft (MIT): Murmur/boost::hash_combine UDIM tile key formula
//   - github.com/scigolib/hdf5 (MIT): pure Go HDF5 container reader

const (
	sppChBaseColor    uint64 = 1 << 0
	sppChHeight       uint64 = 1 << 1
	sppChSpecular     uint64 = 1 << 2
	sppChOpacity      uint64 = 1 << 3
	sppChEmissive     uint64 = 1 << 4
	sppChDisplacement uint64 = 1 << 5
	sppChGlossiness   uint64 = 1 << 6
	sppChRoughness    uint64 = 1 << 7
	sppChMetallic     uint64 = 1 << 13
	sppChNormal       uint64 = 1 << 22
	sppChAO           uint64 = 1 << 10
)

var sppHDF5Magic = []byte{0x89, 'H', 'D', 'F', '\r', '\n', 0x1a, '\n'}

// ParseSubstance parses any of the 6 Substance 3D Painter formats (.spp, .spt,
// .spsm, .spmsk, .sppr, .spexp).
func ParseSubstance(data []byte, filePath string) (*Scene, error) {
	ext := strings.ToLower(filepath.Ext(filePath))
	format := strings.ToUpper(strings.TrimPrefix(ext, "."))
	if format == "" {
		format = "SPP"
	}

	scene := &Scene{
		Kind:           KindSubstance,
		Format:         format,
		Title:          filepath.Base(filePath),
		DefaultShading: ShadingPBR,
	}

	datasets := map[string]*hdf5.Dataset{}
	if bytes.HasPrefix(data, sppHDF5Magic) {
		if file, err := hdf5.OpenReader(bytes.NewReader(data), int64(len(data))); err == nil {
			defer file.Close()
			file.SetReadLimit(128 << 20)
			file.Walk(func(path string, obj hdf5.Object) {
				if dataset, ok := obj.(*hdf5.Dataset); ok {
					datasets[strings.TrimPrefix(path, "/")] = dataset
				}
			})
		}
	}
	if len(datasets) == 0 && ext != ".spp" {
		return parseSubstancePresetFallback(data, scene, ext)
	}

	// 1. Read projectsettings.ini for Painter version metadata if present.
	if ds := datasets["projectsettings.ini"]; ds != nil {
		if raw, err := readHDF5Bytes(ds); err == nil {
			if ver := parseSPPVersion(raw); ver != "" {
				scene.Version = "Substance 3D Painter " + ver
			}
		}
	}

	// 2. Read embedded thumbnail / preview image datasets.
	for _, key := range []string{"thumbnail", "thumbnail.png", "preview", "preview.png", "icon", "icon.png"} {
		if ds := datasets[key]; ds != nil {
			if raw, err := readHDF5Bytes(ds); err == nil {
				if img := decodeSPPImageBlob(raw); img != nil {
					scene.Thumbnail = img
					break
				}
			}
		}
	}
	if scene.Thumbnail == nil {
		// Check any dataset whose name mentions thumbnail/preview
		for name, ds := range datasets {
			low := strings.ToLower(name)
			if strings.Contains(low, "thumb") || strings.Contains(low, "preview") {
				if raw, err := readHDF5Bytes(ds); err == nil {
					if img := decodeSPPImageBlob(raw); img != nil {
						scene.Thumbnail = img
						break
					}
				}
			}
		}
	}

	// 3. Parse paint/document.bin (HBO v0 / v1) for TextureSet names, UIDs, and UDIM tile layout.
	var docSets []sppTextureSetMeta
	var docVersion uint32
	if ds := datasets["paint/document.bin"]; ds != nil {
		if raw, err := readHDF5Bytes(ds); err == nil {
			if len(raw) >= 12 {
				docVersion = binary.LittleEndian.Uint32(raw[8:12])
			}
			if doc, err := parseHBODocument(raw); err == nil {
				docSets = extractSPPTextureSets(doc)
			}
		}
	}

	// 4. Parse paint/scene.assbin (Substance's Assimp binary dump) for 3D geometry & material assignments.
	assScene := readSPPScene(datasets["paint/scene.assbin"], data)
	if (assScene == nil || len(assScene.parts) == 0) && ext == ".spp" && scene.Thumbnail == nil {
		scene.Thumbnail = extractEmbeddedImage(data)
	}

	// 5. Decode texture-cache/<materialUID>/<stackUID>/<channel> (and UDIM tile subkeys)
	//    on demand, grouping by TextureSet UID and UDIM tile.
	cacheByMatUID := parseSPPTextureCache(datasets, docSets, docVersion)

	// 6. Decode embedded resources/*.image for the Gallery and baked-map fallback.
	for name, ds := range datasets {
		if !strings.HasPrefix(name, "resources/") || !strings.HasSuffix(name, ".image") {
			continue
		}
		if len(scene.Gallery) >= 24 {
			break
		}
		if raw, err := readHDF5Bytes(ds); err == nil {
			if img := decodeSPPResourceImage(raw); img != nil {
				scene.Gallery = append(scene.Gallery, GalleryItem{
					Title:    strings.TrimSuffix(filepath.Base(name), ".image"),
					Subtitle: fmt.Sprintf("%d × %d", img.Bounds().Dx(), img.Bounds().Dy()),
					Category: "texture",
					Image:    downscalePreview(img, 256),
				})
			}
		}
	}

	// 7. Assemble Materials + multi-UDIM Meshes when scene.assbin is present.
	if assScene != nil && len(assScene.parts) > 0 {
		// Map material index -> TextureSet name & UID
		matCount := max(len(assScene.materialNames), len(docSets))
		if matCount == 0 {
			matCount = 1
		}
		uidByDocName := map[string]uint64{}
		nameByDocUID := map[uint64]string{}
		for _, ts := range docSets {
			if ts.uid != 0 && ts.name != "" {
				nameByDocUID[ts.uid] = ts.name
				uidByDocName[ts.name] = ts.uid
			}
		}
		scene.Materials = make([]Material, matCount)
		for i := range matCount {
			name := fmt.Sprintf("TextureSet_%d", i+1)
			var uid uint64
			if i < len(assScene.materialNames) && assScene.materialNames[i] != "" {
				name = assScene.materialNames[i]
			}
			if i < len(assScene.materialUIDs) && assScene.materialUIDs[i] != 0 {
				uid = assScene.materialUIDs[i]
				if renamed, ok := nameByDocUID[uid]; ok {
					name = renamed
				}
			} else if u, ok := uidByDocName[name]; ok {
				uid = u
			} else if i < len(docSets) {
				if docSets[i].name != "" {
					name = docSets[i].name
				}
				uid = docSets[i].uid
			}
			mat := Material{
				Name:       name,
				TextureSet: name,
				BaseColor:  [4]float32{0.76, 0.76, 0.76, 1},
				Metallic:   0.0,
				Roughness:  0.45,
			}
			if tiles := cacheByMatUID[uid]; len(tiles) > 0 {
				mat.Tiles = tiles
			} else if len(cacheByMatUID) > 0 && i == 0 {
				// Single-set fallback if UID matching wasn't stored in $mat.uid
				for _, tiles := range cacheByMatUID {
					mat.Tiles = tiles
					break
				}
			}
			scene.Materials[i] = mat
			if !slices.Contains(scene.TextureSets, name) {
				scene.TextureSets = append(scene.TextureSets, name)
			}
		}

		// Split each mesh part by UDIM tile when multi-UDIM tiles exist so each
		// UDIM tile binds its exact BaseColor/Normal/Roughness/Metallic/Height maps.
		for _, part := range assScene.parts {
			matIdx := part.material
			if matIdx < 0 || matIdx >= len(scene.Materials) {
				matIdx = 0
			}
			tsName := scene.Materials[matIdx].Name
			hasMultiUDIM := len(scene.Materials[matIdx].Tiles) > 1
			if hasMultiUDIM && len(part.uvs) > 0 {
				split := splitPartByUDIM(part, matIdx, tsName)
				scene.Meshes = append(scene.Meshes, split...)
			} else {
				udim := 1001
				if len(scene.Materials[matIdx].Tiles) == 1 && scene.Materials[matIdx].Tiles[0].UDIM >= 1001 {
					udim = scene.Materials[matIdx].Tiles[0].UDIM
				}
				scene.Meshes = append(scene.Meshes, buildSPPMesh(part, matIdx, tsName, udim))
			}
		}
	} else if ext == ".spp" {
		for _, tiles := range cacheByMatUID {
			for _, tile := range tiles {
				if tile.BaseColor != nil {
					scene.Gallery = append(scene.Gallery, GalleryItem{
						Title:    fmt.Sprintf("UDIM %d", tile.UDIM),
						Category: "texture",
						Image:    downscalePreview(tile.BaseColor, 256),
					})
				}
			}
		}
	} else {
		// Template / Smart Material / Smart Mask / Preset (.spt, .spsm, .spmsk, .sppr):
		// Render a 3D PBR preview sphere using extracted texture/channel maps or thumbnail.
		matName := strings.TrimSuffix(scene.Title, ext)
		mat := Material{
			Name:       matName,
			TextureSet: matName,
			BaseColor:  [4]float32{0.72, 0.72, 0.74, 1},
			Metallic:   0.1,
			Roughness:  0.42,
		}
		for _, tiles := range cacheByMatUID {
			if len(tiles) > 0 {
				mat.Tiles = tiles
				break
			}
		}
		if len(mat.Tiles) == 0 && len(scene.Gallery) > 0 {
			mat.Tiles = []TextureTile{{UDIM: 1001, BaseColor: scene.Gallery[0].Image}}
		}
		if len(mat.Tiles) == 0 {
			if scene.Thumbnail == nil {
				return nil, ErrNoPreview
			}
			scene.DefaultMode = ViewModeThumbnail
			mat.Tiles = []TextureTile{{UDIM: 1001, BaseColor: scene.Thumbnail}}
		}
		scene.Materials = []Material{mat}
		scene.TextureSets = []string{matName}
		scene.Meshes = []Mesh{MakePreviewSphere(matName, 28, 40, 1.0, 0)}
		if scene.Thumbnail != nil && (ext == ".spmsk" || ext == ".sppr") {
			scene.DefaultMode = ViewModeThumbnail
		}
	}

	// Add per-TextureSet swatches to the gallery.
	for i := range scene.Materials {
		if len(scene.Gallery) >= 48 {
			break
		}
		mat := scene.Materials[i]
		var swatch *image.RGBA
		if len(mat.Tiles) > 0 && mat.Tiles[0].BaseColor != nil {
			swatch = downscalePreview(mat.Tiles[0].BaseColor, 160)
		} else {
			swatch = renderMaterialSwatch(mat, 160)
		}
		matCopy := mat
		scene.Gallery = append(scene.Gallery, GalleryItem{
			Title:    mat.Name,
			Subtitle: fmt.Sprintf("%d UDIM", max(len(mat.Tiles), 1)),
			Category: "textureset",
			Image:    swatch,
			Material: &matCopy,
		})
	}

	return scene.finishNative()
}

func parseSubstancePresetFallback(data []byte, scene *Scene, ext string) (*Scene, error) {
	scene.Thumbnail = extractEmbeddedImage(data)
	if scene.Thumbnail == nil {
		return nil, ErrNoPreview
	}
	matName := strings.TrimSuffix(scene.Title, ext)
	mat := Material{
		Name:       matName,
		TextureSet: matName,
		BaseColor:  [4]float32{0.72, 0.72, 0.74, 1},
		Metallic:   0.1,
		Roughness:  0.42,
	}
	mat.Tiles = []TextureTile{{UDIM: 1001, BaseColor: scene.Thumbnail}}
	scene.Materials = []Material{mat}
	scene.TextureSets = []string{matName}
	scene.Meshes = []Mesh{MakePreviewSphere(matName, 24, 36, 1.0, 0)}
	scene.DefaultMode = ViewModeThumbnail
	return scene.finishNative()
}

func readSPPScene(dataset *hdf5.Dataset, data []byte) *assbinScene {
	if dataset != nil {
		if raw, err := readHDF5Bytes(dataset); err == nil {
			scene, _ := parseAssbin(raw)
			return scene
		}
	}
	signature := []byte("ASSIMP.binary-dump")
	start := bytes.Index(data, signature)
	if start < 0 || bytes.Contains(data[start+len(signature):], signature) {
		return nil
	}
	scene, _ := parseAssbin(data[start:])
	return scene
}

func readHDF5Bytes(ds *hdf5.Dataset) ([]byte, error) {
	const batch = 4 << 20
	shape, err := ds.Shape()
	if err != nil {
		return nil, err
	}
	if len(shape) == 1 && shape[0] > batch {
		if shape[0] > 2<<30 {
			return nil, errors.New("Painter dataset exceeds 2 GiB")
		}
		var result []byte
		for offset := uint64(0); offset < shape[0]; offset += batch {
			count := min(batch, shape[0]-offset)
			part, err := ds.ReadSlice([]uint64{offset}, []uint64{count})
			if err != nil {
				return nil, err
			}
			values, ok := part.([]float64)
			if !ok || uint64(len(values)) != count {
				return nil, errors.New("invalid Painter byte dataset")
			}
			if result == nil {
				result = make([]byte, shape[0])
			}
			for index, value := range values {
				result[int(offset)+index] = byte(int(value))
			}
		}
		return result, nil
	}
	vals, err := ds.Read()
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(vals))
	for index, value := range vals {
		out[index] = byte(int(value))
	}
	return out, nil
}

func parseSPPVersion(raw []byte) string {
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		low := strings.ToLower(line)
		if strings.HasPrefix(low, "version=") || strings.HasPrefix(low, "painter_version=") {
			if _, val, ok := strings.Cut(line, "="); ok {
				return strings.Trim(strings.TrimSpace(val), `"'`)
			}
		}
	}
	return ""
}

// --- Substance Painter Assbin parser (based on MIT subcraft / spp-to-pawpaint notes) ---

type assbinPart struct {
	name      string
	material  int
	positions [][3]float32
	normals   [][3]float32
	uvs       [][2]float32
	indices   []uint32
}

type assbinScene struct {
	parts         []assbinPart
	materialNames []string
	materialUIDs  []uint64
}

func parseAssbin(b []byte) (*assbinScene, error) {
	if len(b) < 528 || !bytes.HasPrefix(b, []byte("ASSIMP.binary-dump")) {
		return nil, errors.New("not a Substance assbin scene")
	}
	le := binary.LittleEndian
	sc := &assbinScene{}
	o := 512
	sceneSize := le.Uint64(b[o : o+8])
	if sceneSize > uint64(len(b)-o) {
		return nil, errors.New("truncated assbin scene")
	}
	sceneEnd := o + int(sceneSize)
	o += 8
	o += 4 // scene flags
	if o+8 > sceneEnd {
		return nil, errors.New("truncated assbin root node")
	}
	nodeSize := int(le.Uint64(b[o : o+8]))
	if nodeSize < 8 || nodeSize > sceneEnd-o {
		return nil, errors.New("invalid assbin node size")
	}
	o += nodeSize
	if o+4 > sceneEnd {
		return nil, errors.New("truncated assbin mesh count")
	}
	nMeshes := int(le.Uint32(b[o : o+4]))
	o += 4
	for range nMeshes {
		if o+8 > sceneEnd {
			break
		}
		size := int(le.Uint64(b[o : o+8]))
		if size < 24 || size > sceneEnd-o {
			break
		}
		end := o + size
		o += 8
		if o+4 > end {
			break
		}
		nameLen := int(le.Uint32(b[o : o+4]))
		o += 4
		if nameLen < 0 || o+nameLen+12 > end {
			o = end
			continue
		}
		name := string(b[o : o+nameLen])
		o += nameLen
		_ = le.Uint32(b[o : o+4]) // primitive types
		matIdx := int(le.Uint32(b[o+4 : o+8]))
		flags := le.Uint32(b[o+8 : o+12])
		o += 12

		readVec3 := func() [][3]float32 {
			if o+4 > end {
				return nil
			}
			n := int(le.Uint32(b[o : o+4]))
			o += 4
			if n < 0 || o+n*12 > end {
				o = end
				return nil
			}
			arr := make([][3]float32, n)
			for i := range n {
				arr[i] = [3]float32{
					math.Float32frombits(le.Uint32(b[o : o+4])),
					math.Float32frombits(le.Uint32(b[o+4 : o+8])),
					math.Float32frombits(le.Uint32(b[o+8 : o+12])),
				}
				o += 12
			}
			return arr
		}
		skipArr := func(elemBytes int) {
			if o+4 > end {
				o = end
				return
			}
			n := int(le.Uint32(b[o : o+4]))
			o += 4
			if n < 0 || o+n*elemBytes > end {
				o = end
				return
			}
			o += n * elemBytes
		}

		pos := readVec3()
		var nrm [][3]float32
		if flags&0x2 != 0 {
			nrm = readVec3()
		}
		if flags&0x4 != 0 {
			skipArr(12) // tangents
			skipArr(12) // bitangents
		}
		for k := range 8 {
			if flags&(0x10000<<k) != 0 {
				skipArr(16)
			}
		}
		var uvs [][2]float32
		for k := range 8 {
			if flags&(0x100<<k) != 0 {
				if o+4 > end {
					break
				}
				o += 4 // uv component count
				uv3 := readVec3()
				if k == 0 && len(uv3) > 0 {
					uvs = make([][2]float32, len(uv3))
					for i, u := range uv3 {
						uvs[i] = [2]float32{u[0], 1 - u[1]}
					}
				}
			}
		}
		var indices []uint32
		if o+4 <= end {
			nf := int(le.Uint32(b[o : o+4]))
			o += 4
			if nf > (end-o)/20 {
				return nil, errors.New("invalid assbin face count")
			}
			indices = make([]uint32, 0, nf*3)
			for range nf {
				if o+8 > end {
					break
				}
				_ = le.Uint32(b[o : o+4]) // polygon-start flag
				ni := int(le.Uint32(b[o+4 : o+8]))
				o += 8
				if ni < 3 || o+ni*4 > end {
					return nil, errors.New("invalid assbin polygon size")
				}
				v0 := le.Uint32(b[o : o+4])
				for k := 1; k+1 < ni; k++ {
					v1 := le.Uint32(b[o+k*4 : o+k*4+4])
					v2 := le.Uint32(b[o+(k+1)*4 : o+(k+1)*4+4])
					indices = append(indices, v0, v1, v2)
				}
				o += ni * 4
			}
		}
		if len(pos) > 0 && len(indices) >= 3 {
			if int(slices.Max(indices)) >= len(pos) {
				return nil, errors.New("assbin index outside vertex array")
			}
			sc.parts = append(sc.parts, assbinPart{
				name:      name,
				material:  matIdx,
				positions: pos,
				normals:   nrm,
				uvs:       uvs,
				indices:   indices,
			})
		}
		o = end
	}
	sc.materialNames, sc.materialUIDs = readAssbinMaterials(b, o, sceneEnd)
	return sc, nil
}

func readAssbinMaterials(b []byte, start, end int) ([]string, []uint64) {
	le := binary.LittleEndian
	key := []byte("?mat.name")
	ukey := []byte("$mat.uid")
	type hit struct {
		pos  int
		name string
	}
	var hits []hit
	pos := start
	for pos < end {
		idx := bytes.Index(b[pos:end], key)
		if idx < 0 {
			break
		}
		k := pos + idx
		p := k + len(key)
		name := ""
		if p+20 <= end {
			dlen := int(le.Uint32(b[p+12 : p+16]))
			if dlen >= 4 && p+16+dlen <= end {
				slen := int(le.Uint32(b[p+16 : p+20]))
				if slen >= 0 && 4+slen <= dlen {
					name = string(b[p+20 : p+20+slen])
				}
			}
		}
		hits = append(hits, hit{pos: k, name: name})
		pos = p
	}
	names := make([]string, len(hits))
	uids := make([]uint64, len(hits))
	for i, h := range hits {
		names[i] = h.name
		stop := end
		if i+1 < len(hits) {
			stop = hits[i+1].pos
		}
		if ui := bytes.Index(b[h.pos:stop], ukey); ui >= 0 {
			p := h.pos + ui + len(ukey)
			if p+24 <= stop {
				dlen := int(le.Uint32(b[p+12 : p+16]))
				if dlen == 8 {
					uids[i] = le.Uint64(b[p+16 : p+24])
				}
			}
		}
	}
	return names, uids
}

func buildSPPMesh(part assbinPart, matIdx int, group string, udim int) Mesh {
	verts := make([]Vertex, len(part.positions))
	for i, p := range part.positions {
		var n [3]float32
		if i < len(part.normals) {
			n = part.normals[i]
		}
		var uv [2]float32
		if i < len(part.uvs) {
			uv = part.uvs[i]
		}
		verts[i] = Vertex{
			Pos:        p,
			Normal:     n,
			UV:         uv,
			Color:      [4]float32{1, 1, 1, 1},
			GroupColor: PolyGroupColor(uint32(matIdx + 1)),
		}
	}
	return Mesh{
		Name:          nonEmpty(part.name, group),
		Group:         group,
		Visible:       true,
		MaterialIndex: matIdx,
		UDIM:          udim,
		Vertices:      verts,
		Indices:       part.indices,
	}
}

func splitPartByUDIM(part assbinPart, matIdx int, group string) []Mesh {
	byUDIM := map[int][]uint32{}
	for i := 0; i+2 < len(part.indices); i += 3 {
		i0, i1, i2 := part.indices[i], part.indices[i+1], part.indices[i+2]
		udim := 1001
		if int(i0) < len(part.uvs) && int(i1) < len(part.uvs) && int(i2) < len(part.uvs) {
			uAvg := (part.uvs[i0][0] + part.uvs[i1][0] + part.uvs[i2][0]) / 3.0
			vAvg := ((1 - part.uvs[i0][1]) + (1 - part.uvs[i1][1]) + (1 - part.uvs[i2][1])) / 3.0
			uTile := max(int(math.Floor(float64(uAvg))), 0)
			vTile := max(int(math.Floor(float64(vAvg))), 0)
			if uTile < 10 && vTile < 100 {
				udim = 1001 + uTile + vTile*10
			}
		}
		byUDIM[udim] = append(byUDIM[udim], i0, i1, i2)
	}
	keys := make([]int, 0, len(byUDIM))
	for k := range byUDIM {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]Mesh, 0, len(keys))
	for _, udim := range keys {
		m := buildSPPMesh(part, matIdx, group, udim)
		m.Name = fmt.Sprintf("%s [%d]", nonEmpty(part.name, group), udim)
		m.Indices = byUDIM[udim]
		out = append(out, m)
	}
	return out
}

// --- HBO binary document parser (v0 tagged & v1 class-table, MIT subcraft / spp-to-pawpaint spec) ---

type hboClass struct {
	name   string
	fields []hboField
}
type hboField struct {
	name string
	typ  uint32
}

type hboReader struct {
	b       []byte
	classes []hboClass
}

func parseHBODocument(data []byte) (map[string]any, error) {
	if len(data) < 16 || binary.LittleEndian.Uint32(data[0:4]) != 0x1B7C2FDD {
		return nil, errors.New("not an HBO document")
	}
	ver := binary.LittleEndian.Uint32(data[4:8])
	r := &hboReader{b: data}
	if ver == 0 {
		v, _, err := r.readV0Value(13, data[12])
		if err != nil {
			return nil, err
		}
		m, _ := v.(map[string]any)
		return m, nil
	}
	if ver == 1 {
		if len(data) < 20 {
			return nil, errors.New("truncated HBO v1 header")
		}
		m, _, err := r.readV1Object(20)
		return m, err
	}
	return nil, fmt.Errorf("unsupported HBO version %d", ver)
}

func (r *hboReader) u32(o int) (uint32, error) {
	if o+4 > len(r.b) {
		return 0, io.ErrUnexpectedEOF
	}
	return binary.LittleEndian.Uint32(r.b[o : o+4]), nil
}

func (r *hboReader) str(o int) (string, int, error) {
	n, err := r.u32(o)
	if err != nil || int(n) > len(r.b)-(o+4) {
		return "", o, io.ErrUnexpectedEOF
	}
	return string(r.b[o+4 : o+4+int(n)]), o + 4 + int(n), nil
}

func (r *hboReader) readV1Class(o int) (hboClass, int, error) {
	ci, err := r.u32(o)
	if err != nil {
		return hboClass{}, o, err
	}
	o += 4
	if ci != 0xFFFFFFFF {
		if int(ci) >= len(r.classes) {
			return hboClass{}, o, fmt.Errorf("invalid HBO class index %d", ci)
		}
		return r.classes[ci], o, nil
	}
	name, o, err := r.str(o)
	if err != nil {
		return hboClass{}, o, err
	}
	nf, err := r.u32(o)
	if err != nil || nf > 1024 {
		return hboClass{}, o, errors.New("invalid HBO class field count")
	}
	o += 4
	fields := make([]hboField, nf)
	for i := range nf {
		fn, no, err := r.str(o)
		if err != nil {
			return hboClass{}, o, err
		}
		ft, err := r.u32(no)
		if err != nil {
			return hboClass{}, no, err
		}
		fields[i] = hboField{name: fn, typ: ft}
		o = no + 4
	}
	cls := hboClass{name: name, fields: fields}
	r.classes = append(r.classes, cls)
	return cls, o, nil
}

func (r *hboReader) readV1Object(o int) (map[string]any, int, error) {
	end, err := r.u32(o)
	if err != nil {
		return nil, o, err
	}
	o += 4
	if end == 0 {
		return nil, o, nil
	}
	if int(end) <= o || int(end) > len(r.b) {
		return nil, o, errors.New("invalid HBO object end")
	}
	cls, o, err := r.readV1Class(o)
	if err != nil {
		return nil, int(end), nil
	}
	obj := map[string]any{"__class": cls.name}
	for _, f := range cls.fields {
		val, no, err := r.readV1Value(o, f.typ)
		if err != nil || no > int(end) {
			return obj, int(end), nil
		}
		obj[f.name] = val
		o = no
	}
	return obj, int(end), nil
}

func (r *hboReader) readV1Value(o int, t uint32) (any, int, error) {
	le := binary.LittleEndian
	switch t {
	case 1:
		if o+4 > len(r.b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return math.Float32frombits(le.Uint32(r.b[o : o+4])), o + 4, nil
	case 2:
		if o+8 > len(r.b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return [2]float32{math.Float32frombits(le.Uint32(r.b[o:])), math.Float32frombits(le.Uint32(r.b[o+4:]))}, o + 8, nil
	case 3:
		if o+12 > len(r.b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return [3]float32{math.Float32frombits(le.Uint32(r.b[o:])), math.Float32frombits(le.Uint32(r.b[o+4:])), math.Float32frombits(le.Uint32(r.b[o+8:]))}, o + 12, nil
	case 4:
		if o+16 > len(r.b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return [4]float32{math.Float32frombits(le.Uint32(r.b[o:])), math.Float32frombits(le.Uint32(r.b[o+4:])), math.Float32frombits(le.Uint32(r.b[o+8:])), math.Float32frombits(le.Uint32(r.b[o+12:]))}, o + 16, nil
	case 5, 9:
		if o+4 > len(r.b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return int32(le.Uint32(r.b[o : o+4])), o + 4, nil
	case 6:
		if o+8 > len(r.b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return [2]int32{int32(le.Uint32(r.b[o:])), int32(le.Uint32(r.b[o+4:]))}, o + 8, nil
	case 10:
		if o+1 > len(r.b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return r.b[o] != 0, o + 1, nil
	case 11:
		if o+4 > len(r.b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return le.Uint32(r.b[o : o+4]), o + 4, nil
	case 12, 15, 21:
		if o+8 > len(r.b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return le.Uint64(r.b[o : o+8]), o + 8, nil
	case 13:
		if o+36 > len(r.b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return nil, o + 36, nil
	case 14:
		if o+64 > len(r.b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return nil, o + 64, nil
	case 16:
		return r.str(o)
	case 17:
		n, err := r.u32(o)
		if err != nil {
			return nil, o, err
		}
		o += 4
		if n == 0 {
			return []any{}, o, nil
		}
		cls, o, err := r.readV1Class(o)
		if err != nil {
			return nil, o, err
		}
		arr := make([]any, 0, min(int(n), 4096))
		for range n {
			obj := map[string]any{"__class": cls.name}
			for _, f := range cls.fields {
				v, no, err := r.readV1Value(o, f.typ)
				if err != nil {
					return arr, o, err
				}
				obj[f.name] = v
				o = no
			}
			arr = append(arr, obj)
		}
		return arr, o, nil
	case 18, 20:
		return r.readV1Object(o)
	case 19:
		n, err := r.u32(o)
		if err != nil || int(n) > len(r.b) {
			return nil, o, errors.New("bad HBO array length")
		}
		o += 4
		arr := make([]any, 0, min(int(n), 4096))
		for range n {
			obj, no, err := r.readV1Object(o)
			if err != nil {
				return arr, o, err
			}
			if obj != nil {
				arr = append(arr, obj)
			}
			o = no
		}
		return arr, o, nil
	case 22:
		if o+16 > len(r.b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return r.b[o : o+16], o + 16, nil
	default:
		return nil, o, fmt.Errorf("unknown HBO v1 type %d", t)
	}
}

func (r *hboReader) readV0Value(o int, t byte) (any, int, error) {
	le := binary.LittleEndian
	switch t {
	case 0x01:
		return math.Float32frombits(le.Uint32(r.b[o : o+4])), o + 4, nil
	case 0x02:
		return nil, o + 8, nil
	case 0x03:
		return nil, o + 12, nil
	case 0x04:
		return nil, o + 16, nil
	case 0x05, 0x0b:
		return le.Uint32(r.b[o : o+4]), o + 4, nil
	case 0x06:
		return nil, o + 8, nil
	case 0x09, 0x0c, 0x0f, 0x15:
		return le.Uint64(r.b[o : o+8]), o + 8, nil
	case 0x0a:
		return r.b[o] != 0, o + 1, nil
	case 0x0d:
		return nil, o + 36, nil
	case 0x0e:
		return nil, o + 64, nil
	case 0x10:
		return r.str(o)
	case 0x12, 0x14:
		if o >= len(r.b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		if r.b[o] == 0xFF {
			return nil, o + 1, nil
		}
		o++
		end, err := r.u32(o)
		if err != nil {
			return nil, o, err
		}
		o += 4
		cls, o, err := r.str(o)
		if err != nil {
			return nil, int(end), nil
		}
		if o+2 > len(r.b) {
			return nil, int(end), nil
		}
		nf := int(le.Uint16(r.b[o : o+2]))
		o += 2
		obj := map[string]any{"__class": cls}
		for range nf {
			fn, no, err := r.str(o)
			if err != nil || no >= len(r.b) {
				return obj, int(end), nil
			}
			val, no2, err := r.readV0Value(no+1, r.b[no])
			if err != nil {
				return obj, int(end), nil
			}
			obj[fn] = val
			o = no2
		}
		return obj, int(end), nil
	case 0x11, 0x13:
		if o+8 > len(r.b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		end := int(le.Uint32(r.b[o : o+4]))
		n := int(le.Uint32(r.b[o+4 : o+8]))
		o += 8
		arr := make([]any, 0, min(n, 4096))
		for range n {
			if o >= len(r.b) {
				break
			}
			val, no, err := r.readV0Value(o+1, r.b[o])
			if err != nil {
				return arr, end, nil
			}
			arr = append(arr, val)
			o = no
		}
		return arr, end, nil
	default:
		return nil, o, fmt.Errorf("unknown HBO v0 type 0x%x", t)
	}
}

type sppTextureSetMeta struct {
	uid   uint64
	name  string
	udims []int
}

func extractSPPTextureSets(doc map[string]any) []sppTextureSetMeta {
	if doc == nil {
		return nil
	}
	var out []sppTextureSetMeta
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if cls, _ := x["__class"].(string); cls == "DataMaterial" {
				var ts sppTextureSetMeta
				if n, ok := x["sceneMaterialName"].(string); ok {
					ts.name = n
				}
				if u, ok := x["sceneMaterialUID"].(uint64); ok {
					ts.uid = u
				}
				if ts.name != "" || ts.uid != 0 {
					out = append(out, ts)
				}
			}
			for _, child := range x {
				walk(child)
			}
		case []any:
			for _, elem := range x {
				walk(elem)
			}
		}
	}
	walk(doc)
	return out
}

// --- Substance QVariantMap + LZ4 texture-cache & resource decoder ---

func readQVariantMap(b []byte) (map[string]any, int, error) {
	if len(b) < 4 {
		return nil, 0, io.ErrUnexpectedEOF
	}
	be := binary.BigEndian
	n := int(be.Uint32(b[0:4]))
	o := 4
	out := make(map[string]any, min(n, 64))
	for range n {
		k, no, err := readQString(b, o)
		if err != nil {
			return nil, o, err
		}
		v, no2, err := readQVariant(b, no)
		if err != nil {
			return nil, no, err
		}
		out[k] = v
		o = no2
	}
	return out, o, nil
}

func readQString(b []byte, o int) (string, int, error) {
	if o+4 > len(b) {
		return "", o, io.ErrUnexpectedEOF
	}
	n := binary.BigEndian.Uint32(b[o : o+4])
	o += 4
	if n == 0xFFFFFFFF {
		return "", o, nil
	}
	if int(n) > len(b)-o || n%2 != 0 {
		return "", o, io.ErrUnexpectedEOF
	}
	u16 := make([]uint16, n/2)
	for i := range u16 {
		u16[i] = binary.BigEndian.Uint16(b[o+i*2 : o+i*2+2])
	}
	return string(utf16.Decode(u16)), o + int(n), nil
}

func readQVariant(b []byte, o int) (any, int, error) {
	if o+5 > len(b) {
		return nil, o, io.ErrUnexpectedEOF
	}
	be := binary.BigEndian
	t := be.Uint32(b[o : o+4])
	o += 5 // type + is-null byte
	switch t {
	case 1:
		if o+1 > len(b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return b[o] != 0, o + 1, nil
	case 2:
		if o+4 > len(b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return int64(int32(be.Uint32(b[o : o+4]))), o + 4, nil
	case 3:
		if o+4 > len(b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return int64(be.Uint32(b[o : o+4])), o + 4, nil
	case 4:
		if o+8 > len(b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return int64(be.Uint64(b[o : o+8])), o + 8, nil
	case 5:
		if o+8 > len(b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return int64(be.Uint64(b[o : o+8])), o + 8, nil
	case 6:
		if o+8 > len(b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		return math.Float64frombits(be.Uint64(b[o : o+8])), o + 8, nil
	case 8:
		return readQVariantMap(b[o:])
	case 10:
		return readQString(b, o)
	case 12:
		if o+4 > len(b) {
			return nil, o, io.ErrUnexpectedEOF
		}
		n := be.Uint32(b[o : o+4])
		o += 4
		if n == 0xFFFFFFFF {
			return []byte(nil), o, nil
		}
		if int(n) > len(b)-o {
			return nil, o, io.ErrUnexpectedEOF
		}
		return b[o : o+int(n)], o + int(n), nil
	default:
		return nil, o, fmt.Errorf("unsupported QVariant type %d", t)
	}
}

func qInt(m map[string]any, key string) int {
	if v, ok := m[key].(int64); ok {
		return int(v)
	}
	return 0
}

func decodeSPPTextureCacheBlob(blob []byte) (*image.RGBA, error) {
	hdr, off, err := readQVariantMap(blob)
	if err != nil {
		return nil, err
	}
	w, h := qInt(hdr, "width"), qInt(hdr, "height")
	bufSize := qInt(hdr, "bufferSize")
	if w <= 0 || h <= 0 || w > 8192 || h > 8192 || bufSize <= 0 || bufSize > 256<<20 {
		return nil, errors.New("invalid texture-cache dimensions")
	}
	comp, _ := hdr["compression"].(string)
	var raw []byte
	switch comp {
	case "lz4":
		dst := make([]byte, bufSize)
		// Painter stores either a single LZ4 block or length-prefixed (>u32) LZ4 chunks.
		if n, err := lz4.UncompressBlock(blob[off:], dst); err == nil && n == bufSize {
			raw = dst
		} else if off+4 < len(blob) {
			var out []byte
			p := off
			for len(out) < bufSize && p+4 <= len(blob) {
				chunkLen := int(binary.BigEndian.Uint32(blob[p : p+4]))
				p += 4
				if chunkLen <= 0 || p+chunkLen > len(blob) {
					break
				}
				part := make([]byte, bufSize-len(out))
				n, err := lz4.UncompressBlock(blob[p:p+chunkLen], part)
				if err != nil {
					break
				}
				out = append(out, part[:n]...)
				p += chunkLen
			}
			if len(out) == bufSize {
				raw = out
			}
		}
		if raw == nil {
			return nil, errors.New("lz4 texture-cache decompression failed")
		}
	case "":
		if off+bufSize > len(blob) {
			return nil, io.ErrUnexpectedEOF
		}
		raw = blob[off : off+bufSize]
	default:
		return nil, fmt.Errorf("unsupported texture-cache compression %q", comp)
	}

	glFmt := qInt(hdr, "internalFormat")
	return glReadbackToRGBA(raw, w, h, glFmt)
}

func glReadbackToRGBA(raw []byte, w, h, glFmt int) (*image.RGBA, error) {
	px := w * h
	if px == 0 || len(raw) < px {
		return nil, errors.New("truncated GL texture buffer")
	}
	bpp := len(raw) / px
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	le := binary.LittleEndian

	// Decode OpenGL bottom-up rows into top-down RGBA8.
	isFloat16 := glFmt == 0x822D || glFmt == 0x822F || glFmt == 0x881B || glFmt == 0x881A
	isFloat32 := glFmt == 0x822E || glFmt == 0x8230 || glFmt == 0x8815 || glFmt == 0x8814
	isU16 := glFmt == 0x822A || glFmt == 0x822C || glFmt == 0x8054 || glFmt == 0x805B

	for y := range h {
		srcY := h - 1 - y
		for x := range w {
			so := (srcY*w + x) * bpp
			var r, g, b, a float32 = 0, 0, 0, 1
			switch {
			case isFloat32:
				comps := bpp / 4
				if comps >= 1 {
					r = math.Float32frombits(le.Uint32(raw[so : so+4]))
					g, b = r, r
				}
				if comps >= 2 {
					g = math.Float32frombits(le.Uint32(raw[so+4 : so+8]))
				}
				if comps >= 3 {
					b = math.Float32frombits(le.Uint32(raw[so+8 : so+12]))
				}
				if comps >= 4 {
					a = math.Float32frombits(le.Uint32(raw[so+12 : so+16]))
				}
			case isFloat16:
				comps := bpp / 2
				if comps >= 1 {
					r = float16To32(le.Uint16(raw[so : so+2]))
					g, b = r, r
				}
				if comps >= 2 {
					g = float16To32(le.Uint16(raw[so+2 : so+4]))
				}
				if comps >= 3 {
					b = float16To32(le.Uint16(raw[so+4 : so+6]))
				}
				if comps >= 4 {
					a = float16To32(le.Uint16(raw[so+6 : so+8]))
				}
			case isU16:
				comps := bpp / 2
				if comps >= 1 {
					r = float32(le.Uint16(raw[so:so+2])) / 65535.0
					g, b = r, r
				}
				if comps >= 2 {
					g = float32(le.Uint16(raw[so+2:so+4])) / 65535.0
				}
				if comps >= 3 {
					b = float32(le.Uint16(raw[so+4:so+6])) / 65535.0
				}
				if comps >= 4 {
					a = float32(le.Uint16(raw[so+6:so+8])) / 65535.0
				}
			default:
				if bpp == 1 {
					r = float32(raw[so]) / 255.0
					g, b = r, r
				} else if bpp == 2 {
					r = float32(raw[so]) / 255.0
					g, b = r, r
					a = float32(raw[so+1]) / 255.0
				} else if bpp == 3 {
					r = float32(raw[so]) / 255.0
					g = float32(raw[so+1]) / 255.0
					b = float32(raw[so+2]) / 255.0
				} else if bpp >= 4 {
					r = float32(raw[so]) / 255.0
					g = float32(raw[so+1]) / 255.0
					b = float32(raw[so+2]) / 255.0
					a = float32(raw[so+3]) / 255.0
				}
			}
			img.SetRGBA(x, y, color.RGBA{
				R: clampByte(r),
				G: clampByte(g),
				B: clampByte(b),
				A: clampByte(a),
			})
		}
	}
	return img, nil
}

func float16To32(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := uint32((h >> 10) & 0x1F)
	frac := uint32(h & 0x3FF)
	switch exp {
	case 0:
		if frac == 0 {
			return math.Float32frombits(sign)
		}
		for frac&0x400 == 0 {
			frac <<= 1
			exp--
		}
		exp++
		frac &^= 0x400
		return math.Float32frombits(sign | ((exp + 112) << 23) | (frac << 13))
	case 31:
		return math.Float32frombits(sign | 0x7F800000 | (frac << 13))
	default:
		return math.Float32frombits(sign | ((exp + 112) << 23) | (frac << 13))
	}
}

func decodeSPPResourceImage(blob []byte) *image.RGBA {
	if img := decodeSPPImageBlob(blob); img != nil {
		return img
	}
	hdr, off, err := readQVariantMap(blob)
	if err != nil {
		return nil
	}
	if comp, _ := hdr["compression"].(string); comp == "lz4" {
		uncomp := qInt(hdr, "dataSize")
		compLen := qInt(hdr, "dataSizeLZ4")
		if uncomp > 0 && uncomp <= 64<<20 && compLen > 0 && off+compLen <= len(blob) {
			dst := make([]byte, uncomp)
			if n, err := lz4.UncompressBlock(blob[off:off+compLen], dst); err == nil {
				return decodeSPPImageBlob(dst[:n])
			}
		}
	}
	return decodeSPPImageBlob(blob[off:])
}

func decodeSPPImageBlob(raw []byte) *image.RGBA {
	if im, _, err := image.Decode(bytes.NewReader(raw)); err == nil {
		return toRGBA(im)
	}
	return extractEmbeddedImage(raw)
}

func sppHashCombine(u, v uint64) uint64 {
	const m uint64 = 0xc6a4a7935bd1e995
	k := v * m
	k ^= k >> 47
	k *= m
	h := u ^ k
	h *= m
	return h + 0xe6546b64
}

func buildUDIMHashLookup() map[uint64]int {
	lookup := make(map[uint64]int, 200)
	for v := uint64(0); v < 10; v++ {
		for u := uint64(0); u < 10; u++ {
			udim := 1001 + int(u) + int(v)*10
			lookup[sppHashCombine(u, v)] = udim
			lookup[sppHashCombine(u+10*v, 0)] = udim
		}
	}
	return lookup
}

func parseSPPTextureCache(datasets map[string]*hdf5.Dataset, _ []sppTextureSetMeta, docVersion uint32) map[uint64][]TextureTile {
	udimHashes := buildUDIMHashLookup()
	// materialUID -> udim -> *TextureTile
	byMat := map[uint64]map[int]*TextureTile{}
	// Collect channel IDs per group first to detect index-mode (Painter 12.2+, docVersion >= 0x5c) vs bitmask mode.
	type entry struct {
		matUID uint64
		udim   int
		chRaw  uint64
		ds     *hdf5.Dataset
	}
	var entries []entry
	for path, ds := range datasets {
		if !strings.HasPrefix(path, "texture-cache/") {
			continue
		}
		parts := strings.Split(strings.TrimPrefix(path, "texture-cache/"), "/")
		if len(parts) < 3 {
			continue
		}
		matUID, err := strconv.ParseUint(parts[0], 10, 64)
		if err != nil {
			continue
		}
		udim := 1001
		chPart := parts[len(parts)-1]
		if len(parts) >= 4 {
			if h, err := strconv.ParseUint(parts[2], 10, 64); err == nil {
				if u, ok := udimHashes[h]; ok {
					udim = u
				} else if h >= 1001 && h <= 1999 {
					udim = int(h)
				}
			}
		}
		chRaw, err := strconv.ParseUint(chPart, 10, 64)
		if err != nil {
			continue
		}
		entries = append(entries, entry{matUID: matUID, udim: udim, chRaw: chRaw, ds: ds})
	}
	// Detect bit-index vs bit-flag mode (Painter 12.2+ uses bit indices 0,1,7,13,22).
	indexMode := docVersion >= 0x5c
	for _, e := range entries {
		if e.chRaw == 0 || (e.chRaw&(e.chRaw-1)) != 0 {
			indexMode = true
			break
		}
	}
	// Limit total decoded texture-cache images to 32 per file so giant projects open quickly.
	decodedCount := 0
	for _, e := range entries {
		if decodedCount >= 32 {
			break
		}
		chFlag := e.chRaw
		if indexMode && e.chRaw < 64 {
			chFlag = 1 << e.chRaw
		}
		switch chFlag {
		case sppChBaseColor, sppChNormal, sppChRoughness, sppChMetallic, sppChHeight, sppChAO, sppChEmissive:
		default:
			continue
		}
		blob, err := readHDF5Bytes(e.ds)
		if err != nil {
			continue
		}
		img, err := decodeSPPTextureCacheBlob(blob)
		if err != nil {
			continue
		}
		decodedCount++
		if byMat[e.matUID] == nil {
			byMat[e.matUID] = map[int]*TextureTile{}
		}
		tile := byMat[e.matUID][e.udim]
		if tile == nil {
			tile = &TextureTile{UDIM: e.udim}
			byMat[e.matUID][e.udim] = tile
		}
		switch chFlag {
		case sppChBaseColor:
			tile.BaseColor = img
		case sppChNormal:
			tile.Normal = img
		case sppChRoughness:
			tile.Roughness = img
		case sppChMetallic:
			tile.Metallic = img
		case sppChHeight:
			tile.Height = img
		case sppChAO:
			tile.AO = img
		case sppChEmissive:
			tile.Emissive = img
		}
	}
	out := make(map[uint64][]TextureTile, len(byMat))
	for uid, tilesMap := range byMat {
		udims := make([]int, 0, len(tilesMap))
		for u := range tilesMap {
			udims = append(udims, u)
		}
		slices.Sort(udims)
		for _, u := range udims {
			out[uid] = append(out[uid], *tilesMap[u])
		}
	}
	return out
}

// extractEmbeddedImage carves an embedded PNG or JPEG stream from binary asset
// blobs (used by Substance presets, Cinema 4D, and ZBrush fallback thumbnails).
func extractEmbeddedImage(data []byte) *image.RGBA {
	pngSig := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	if idx := bytes.Index(data, pngSig); idx >= 0 {
		if im, _, err := image.Decode(bytes.NewReader(data[idx:])); err == nil {
			return toRGBA(im)
		}
	}
	// JPEG SOI (FF D8 FF)
	for pos := 0; pos+3 < len(data); {
		idx := bytes.Index(data[pos:], []byte{0xff, 0xd8, 0xff})
		if idx < 0 {
			break
		}
		start := pos + idx
		if im, _, err := image.Decode(bytes.NewReader(data[start:])); err == nil {
			return toRGBA(im)
		}
		pos = start + 3
	}
	return nil
}
