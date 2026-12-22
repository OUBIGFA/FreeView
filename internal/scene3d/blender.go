package scene3d

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/klauspost/compress/zstd"
)

// Blender .blend/.blend1 parser following Blender's open specification
// (blender/blender BLO_core_blend_header.hh, BLO_core_bhead.hh, blendthumb_extract.cc,
// and SDNA reflection). Supports uncompressed, gzip, and zstd streams, legacy 12-byte
// headers (BHead4 / SmallBHead8) and Blender 5.0 17-byte headers (LargeBHead8).

const maxBlendDecompressedBytes = 2 << 30 // 2 GiB safety cap for large studio .blend scenes
const maxBlendGalleryItems = 48

type blendHeader struct {
	ptrSize     int
	endian      binary.ByteOrder
	version     int // e.g. 306, 405, 500
	largeBHead  bool
	headerBytes int
}

type blendBlock struct {
	code   string
	sdnaNr int32
	oldPtr uint64
	length int64
	count  int64
	data   []byte
}

type dnaField struct {
	typeName string
	name     string
	baseName string
	isPtr    bool
	elemCnt  int
	offset   int
	size     int
}

type dnaStruct struct {
	name   string
	size   int
	fields map[string]dnaField
}

type sdnaCatalog struct {
	types   []string
	typeLen []int
	structs []*dnaStruct
	byName  map[string]*dnaStruct
}

// ParseBlender parses a Blender .blend or .blend1 file into a Scene with:
// - real-time 3D scene meshes (Blender 2.7x–5.x legacy & CustomData layouts),
// - basic PBR materials & packed/external texture decoding,
// - embedded TEST preview thumbnail,
// - embedded asset/material/image preview gallery,
// - camera presets and external file reference audit.
func ParseBlender(data []byte, filePath string) (*Scene, error) {
	raw, err := decompressBlend(data)
	if err != nil {
		return nil, err
	}
	hdr, err := parseBlendHeader(raw)
	if err != nil {
		return nil, err
	}
	blocks, err := scanBlendBlocks(raw[hdr.headerBytes:], hdr)
	if err != nil {
		return nil, err
	}

	scene := &Scene{
		Kind:           KindBlender,
		Format:         strings.ToUpper(strings.TrimPrefix(filepath.Ext(filePath), ".")),
		Version:        formatBlendVersion(hdr.version),
		Title:          filepath.Base(filePath),
		DefaultShading: ShadingPBR,
	}
	if scene.Format == "" {
		scene.Format = "BLEND"
	}

	var dna *sdnaCatalog
	byPtr := make(map[uint64]*blendBlock, len(blocks))
	for i := range blocks {
		b := &blocks[i]
		if b.oldPtr != 0 {
			byPtr[b.oldPtr] = b
		}
		if b.code == "TEST" && scene.Thumbnail == nil {
			if thumb := decodeBlendTESTThumb(b.data, hdr.endian); thumb != nil {
				scene.Thumbnail = thumb
			}
		}
		if b.code == "DNA1" {
			dna, _ = parseSDNA(b.data, hdr.endian, hdr.ptrSize)
		}
	}

	if dna == nil {
		if scene.Thumbnail != nil {
			scene.Notes = append(scene.Notes, "DNA1 schema missing; showing embedded preview")
			return scene.finishNative()
		}
		return nil, errors.New("blend file missing DNA1 structure table")
	}

	baseDir := ""
	if filepath.IsAbs(filePath) {
		baseDir = filepath.Dir(filePath)
	}

	// 1. Decode packed images and audit external image/library references.
	imageByPtr := map[uint64]*image.RGBA{}
	for i := range blocks {
		b := &blocks[i]
		if b.code != "IM" {
			continue
		}
		st := dna.structAt(b.sdnaNr)
		if st == nil {
			continue
		}
		imgName := dna.idName(st, b.data)
		fileName := readCStringField(st, b.data, "filepath")
		if fileName == "" {
			fileName = readCStringField(st, b.data, "name")
		}
		packedPtr := readPtrField(st, b.data, "packedfile", hdr.endian, hdr.ptrSize)
		var decoded *image.RGBA
		packed := false
		if packedPtr != 0 {
			if pfBlock := byPtr[packedPtr]; pfBlock != nil {
				if pfSt := dna.structAt(pfBlock.sdnaNr); pfSt != nil {
					dataPtr := readPtrField(pfSt, pfBlock.data, "data", hdr.endian, hdr.ptrSize)
					if dataBlock := byPtr[dataPtr]; dataBlock != nil && len(dataBlock.data) > 0 {
						packed = true
						if im, _, err := image.Decode(bytes.NewReader(dataBlock.data)); err == nil {
							decoded = toRGBA(im)
						}
					}
				}
			}
		}
		if decoded == nil && fileName != "" {
			resolved := resolveBlenderPath(fileName, baseDir)
			exists := false
			if resolved != "" {
				if fi, err := os.Stat(resolved); err == nil && fi.Mode().IsRegular() {
					exists = true
					if fdata, err := os.ReadFile(resolved); err == nil {
						if im, _, err := image.Decode(bytes.NewReader(fdata)); err == nil {
							decoded = toRGBA(im)
						}
					}
				}
			}
			scene.ExternalRefs = append(scene.ExternalRefs, ExternalRef{
				Path:     fileName,
				Resolved: resolved,
				Exists:   exists,
				Packed:   packed,
				Kind:     "texture",
			})
		}
		if decoded != nil {
			imageByPtr[b.oldPtr] = decoded
			scene.Gallery = append(scene.Gallery, GalleryItem{
				Title:    nonEmpty(imgName, filepath.Base(fileName)),
				Subtitle: fmt.Sprintf("%d × %d", decoded.Bounds().Dx(), decoded.Bounds().Dy()),
				Category: "texture",
				Image:    downscalePreview(decoded, 256),
			})
		}
	}

	// Audit linked .blend libraries (LI blocks).
	for i := range blocks {
		b := &blocks[i]
		if b.code != "LI" {
			continue
		}
		st := dna.structAt(b.sdnaNr)
		if st == nil {
			continue
		}
		libPath := readCStringField(st, b.data, "filepath")
		if libPath == "" {
			libPath = readCStringField(st, b.data, "name")
		}
		if libPath == "" {
			continue
		}
		resolved := resolveBlenderPath(libPath, baseDir)
		exists := false
		if resolved != "" {
			if fi, err := os.Stat(resolved); err == nil && fi.Mode().IsRegular() {
				exists = true
			}
		}
		scene.ExternalRefs = append(scene.ExternalRefs, ExternalRef{
			Path:     libPath,
			Resolved: resolved,
			Exists:   exists,
			Kind:     "library",
		})
	}

	// 2. Parse materials (MA blocks) and embedded PreviewImage thumbnails for gallery.
	matIndexByPtr := map[uint64]int{}
	for i := range blocks {
		b := &blocks[i]
		if b.code != "MA" {
			continue
		}
		st := dna.structAt(b.sdnaNr)
		if st == nil {
			continue
		}
		name := nonEmpty(dna.idName(st, b.data), fmt.Sprintf("Material %d", len(scene.Materials)+1))
		r, g, bl := readFloatField(st, b.data, "r", hdr.endian, 0.78), readFloatField(st, b.data, "g", hdr.endian, 0.78), readFloatField(st, b.data, "b", hdr.endian, 0.78)
		a := readFloatField(st, b.data, "a", hdr.endian, 1.0)
		if a <= 0 {
			a = 1.0
		}
		metallic := readFloatField(st, b.data, "metallic", hdr.endian, 0.0)
		roughness := readFloatField(st, b.data, "roughness", hdr.endian, 0.45)
		if roughness <= 0 {
			roughness = 0.45
		}
		mat := Material{
			Name:      name,
			BaseColor: [4]float32{clamp01(r), clamp01(g), clamp01(bl), clamp01(a)},
			Metallic:  clamp01(metallic),
			Roughness: clamp01(roughness),
		}
		// Inspect Material.nodetree for Principled BSDF inputs or Image Texture nodes.
		if ntPtr := readPtrField(st, b.data, "nodetree", hdr.endian, hdr.ptrSize); ntPtr != 0 {
			inspectBlendNodeTree(ntPtr, byPtr, dna, hdr, imageByPtr, &mat)
		}
		matIdx := len(scene.Materials)
		scene.Materials = append(scene.Materials, mat)
		matIndexByPtr[b.oldPtr] = matIdx

		// Embedded PreviewImage on Material (for Asset Gallery).
		if len(scene.Gallery) < maxBlendGalleryItems {
			var previewImg *image.RGBA
			if pvPtr := readPtrField(st, b.data, "preview", hdr.endian, hdr.ptrSize); pvPtr != 0 {
				previewImg = decodeBlendPreviewImage(pvPtr, byPtr, dna, hdr)
			}
			if previewImg == nil {
				previewImg = renderMaterialSwatch(mat, 160)
			}
			matCopy := mat
			scene.Gallery = append(scene.Gallery, GalleryItem{
				Title:    name,
				Subtitle: fmt.Sprintf("M %.2f · R %.2f", mat.Metallic, mat.Roughness),
				Category: "material",
				Image:    previewImg,
				Material: &matCopy,
			})
		}
	}

	// Also collect embedded PreviewImage thumbnails on Objects/Collections/Meshes for Asset Gallery.
	for i := range blocks {
		if len(scene.Gallery) >= maxBlendGalleryItems {
			break
		}
		b := &blocks[i]
		if b.code != "OB" && b.code != "ME" && b.code != "GR" {
			continue
		}
		st := dna.structAt(b.sdnaNr)
		if st == nil {
			continue
		}
		pvPtr := readPtrField(st, b.data, "preview", hdr.endian, hdr.ptrSize)
		if pvPtr == 0 {
			continue
		}
		if img := decodeBlendPreviewImage(pvPtr, byPtr, dna, hdr); img != nil {
			cat := map[string]string{"OB": "object", "ME": "mesh", "GR": "collection"}[b.code]
			scene.Gallery = append(scene.Gallery, GalleryItem{
				Title:    nonEmpty(dna.idName(st, b.data), cat),
				Subtitle: cat,
				Category: cat,
				Image:    img,
			})
		}
	}

	// 3. Parse Mesh data-blocks (ME) indexed by oldPtr so multiple Objects can instance them.
	type meJob struct {
		blockIdx int
		meshData map[uint64]*blendBlock
		parsed   *parsedBlendMesh
	}
	var meJobs []meJob
	meshCache := map[uint64]*parsedBlendMesh{}
	for i := range blocks {
		b := &blocks[i]
		if b.code != "ME" {
			continue
		}
		meshData := make(map[uint64]*blendBlock)
		for next := i + 1; next < len(blocks) && blocks[next].code == "DATA"; next++ {
			if ptr := blocks[next].oldPtr; ptr != 0 {
				meshData[ptr] = &blocks[next]
			}
		}
		if len(meshData) == 0 {
			meshData = byPtr
		}
		meJobs = append(meJobs, meJob{blockIdx: i, meshData: meshData})
	}
	workers := runtime.GOMAXPROCS(0)
	if len(meJobs) >= 8 && workers > 1 {
		if workers > len(meJobs) {
			workers = len(meJobs)
		}
		var next atomic.Int64
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for {
					idx := int(next.Add(1) - 1)
					if idx >= len(meJobs) {
						return
					}
					job := &meJobs[idx]
					job.parsed = parseBlendMeshBlock(&blocks[job.blockIdx], job.meshData, dna, hdr, matIndexByPtr)
				}
			}()
		}
		wg.Wait()
	} else {
		for idx := range meJobs {
			job := &meJobs[idx]
			job.parsed = parseBlendMeshBlock(&blocks[job.blockIdx], job.meshData, dna, hdr, matIndexByPtr)
		}
	}
	for idx := range meJobs {
		pm := meJobs[idx].parsed
		if pm != nil && len(pm.verts) > 0 && len(pm.indices) >= 3 {
			meshCache[blocks[meJobs[idx].blockIdx].oldPtr] = pm
		}
	}

	// 4. Parse Objects (OB) — apply 4x4 obmat world transforms (Z-up -> Y-up) and extract cameras.
	usedMeshes := map[uint64]bool{}
	for i := range blocks {
		b := &blocks[i]
		if b.code != "OB" {
			continue
		}
		st := dna.structAt(b.sdnaNr)
		if st == nil {
			continue
		}
		objType := readIntField(st, b.data, "type", hdr.endian, 0)
		objName := nonEmpty(dna.idName(st, b.data), "Object")
		mat4 := readBlendObMat(st, b.data, hdr.endian)

		// Camera object (OB_CAMERA == 11)
		if objType == 11 {
			eye := transformBlenderToYUp(mat4, [3]float32{0, 0, 0})
			// Blender camera looks along local -Z
			fwdPoint := transformBlenderToYUp(mat4, [3]float32{0, 0, -5})
			scene.Cameras = append(scene.Cameras, CameraPreset{
				Name:   objName,
				Eye:    eye,
				Target: fwdPoint,
				FOVDeg: 40,
			})
			continue
		}

		// Mesh object (OB_MESH == 1)
		dataPtr := readPtrField(st, b.data, "data", hdr.endian, hdr.ptrSize)
		pm := meshCache[dataPtr]
		if pm == nil {
			continue
		}
		usedMeshes[dataPtr] = true
		verts := make([]Vertex, len(pm.verts))
		for vi, v := range pm.verts {
			v.Pos = transformBlenderToYUp(mat4, v.Pos)
			v.Normal = [3]float32{0, 0, 0} // recomputed smoothly in world space
			verts[vi] = v
		}
		matIdx := pm.matIndex
		// Object-level material override if present
		if obMatPtr := readPtrField(st, b.data, "mat", hdr.endian, hdr.ptrSize); obMatPtr != 0 {
			if arrBlock := byPtr[obMatPtr]; arrBlock != nil && len(arrBlock.data) >= hdr.ptrSize {
				firstMat := readUintPtr(arrBlock.data, 0, hdr.endian, hdr.ptrSize)
				if idx, ok := matIndexByPtr[firstMat]; ok {
					matIdx = idx
				}
			}
		}
		scene.Meshes = append(scene.Meshes, Mesh{
			Name:          objName,
			Group:         objName,
			Visible:       true,
			MaterialIndex: matIdx,
			Vertices:      verts,
			Indices:       pm.indices,
			HasPolypaint:  pm.hasColor,
		})
	}

	// Fallback: if the .blend file had standalone ME blocks without OB instances, add them directly.
	if len(scene.Meshes) == 0 {
		for ptr, pm := range meshCache {
			if usedMeshes[ptr] {
				continue
			}
			verts := make([]Vertex, len(pm.verts))
			for vi, v := range pm.verts {
				v.Pos = [3]float32{v.Pos[0], v.Pos[2], -v.Pos[1]}
				v.Normal = [3]float32{0, 0, 0}
				verts[vi] = v
			}
			scene.Meshes = append(scene.Meshes, Mesh{
				Name:          pm.name,
				Group:         pm.name,
				Visible:       true,
				MaterialIndex: pm.matIndex,
				Vertices:      verts,
				Indices:       pm.indices,
				HasPolypaint:  pm.hasColor,
			})
		}
	}

	if scene.Thumbnail != nil {
		// Prepend the scene's embedded preview into the gallery as well.
		scene.Gallery = append([]GalleryItem{{
			Title:    "Scene Preview",
			Subtitle: fmt.Sprintf("%d × %d", scene.Thumbnail.Bounds().Dx(), scene.Thumbnail.Bounds().Dy()),
			Category: "thumbnail",
			Image:    scene.Thumbnail,
		}}, scene.Gallery...)
	}

	return scene.finishNative()
}

type parsedBlendMesh struct {
	name     string
	verts    []Vertex
	indices  []uint32
	matIndex int
	hasColor bool
}

func decompressBlend(data []byte) ([]byte, error) {
	if len(data) < 12 {
		return nil, errors.New("file too small to be a .blend file")
	}
	// Plain uncompressed BLENDER
	if bytes.HasPrefix(data, []byte("BLENDER")) {
		return data, nil
	}
	// Gzip compressed (0x1f 0x8b)
	if data[0] == 0x1f && data[1] == 0x8b {
		gr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("blend gzip: %w", err)
		}
		defer gr.Close()
		out, err := io.ReadAll(io.LimitReader(gr, maxBlendDecompressedBytes))
		if err != nil {
			return nil, fmt.Errorf("blend gzip read: %w", err)
		}
		return out, nil
	}
	// Zstandard compressed (Blender 3.0+, magic 0x28 0xB5 0x2F 0xFD, including seekable skippable frames 0x50..0x5F 0x2A 0x4D 0x18)
	if (data[0] == 0x28 && data[1] == 0xb5 && data[2] == 0x2f && data[3] == 0xfd) ||
		(data[0] >= 0x50 && data[0] <= 0x5f && data[1] == 0x2a && data[2] == 0x4d && data[3] == 0x18) {
		dec, err := zstd.NewReader(bytes.NewReader(data), zstd.WithDecoderMaxMemory(maxBlendDecompressedBytes))
		if err != nil {
			return nil, fmt.Errorf("blend zstd: %w", err)
		}
		defer dec.Close()
		out, err := io.ReadAll(io.LimitReader(dec, maxBlendDecompressedBytes))
		if err != nil {
			return nil, fmt.Errorf("blend zstd read: %w", err)
		}
		return out, nil
	}
	return nil, errors.New("not a valid Blender .blend file")
}

func parseBlendHeader(raw []byte) (blendHeader, error) {
	if len(raw) < 12 || !bytes.HasPrefix(raw, []byte("BLENDER")) {
		return blendHeader{}, errors.New("invalid BLENDER header")
	}
	// Blender 5.0 / 4.5+ LargeBHead8 17-byte header: "BLENDER17-01v0500"
	if len(raw) >= 17 && raw[7] >= '0' && raw[7] <= '9' && raw[8] >= '0' && raw[8] <= '9' {
		hdrLen := int(raw[7]-'0')*10 + int(raw[8]-'0')
		if hdrLen >= 17 && len(raw) >= hdrLen && raw[9] == '-' {
			endian := binary.ByteOrder(binary.LittleEndian)
			if raw[12] == 'V' {
				endian = binary.BigEndian
			}
			ver := parseASCIIInt(raw[13:17])
			return blendHeader{
				ptrSize:     8,
				endian:      endian,
				version:     ver,
				largeBHead:  true,
				headerBytes: hdrLen,
			}, nil
		}
	}
	// Classic 12-byte header: "BLENDER" + ('_'|'-') + ('v'|'V') + 3 ASCII digits
	ptrSize := 8
	if raw[7] == '_' {
		ptrSize = 4
	} else if raw[7] != '-' {
		return blendHeader{}, fmt.Errorf("unexpected blend pointer size marker %q", raw[7])
	}
	endian := binary.ByteOrder(binary.LittleEndian)
	if raw[8] == 'V' {
		endian = binary.BigEndian
	} else if raw[8] != 'v' {
		return blendHeader{}, fmt.Errorf("unexpected blend endian marker %q", raw[8])
	}
	ver := parseASCIIInt(raw[9:12])
	return blendHeader{
		ptrSize:     ptrSize,
		endian:      endian,
		version:     ver,
		largeBHead:  false,
		headerBytes: 12,
	}, nil
}

func parseASCIIInt(b []byte) int {
	n := 0
	for _, c := range b {
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
		}
	}
	return n
}

func formatBlendVersion(v int) string {
	if v <= 0 {
		return "Blender"
	}
	return fmt.Sprintf("Blender %d.%d", v/100, v%100)
}

func scanBlendBlocks(body []byte, hdr blendHeader) ([]blendBlock, error) {
	var blocks []blendBlock
	off := 0
	for off < len(body) {
		var code string
		var sdnaNr int32
		var oldPtr uint64
		var length, count int64

		if hdr.largeBHead {
			if off+32 > len(body) {
				break
			}
			code = trimBlendCode(body[off : off+4])
			sdnaNr = int32(hdr.endian.Uint32(body[off+4 : off+8]))
			oldPtr = hdr.endian.Uint64(body[off+8 : off+16])
			length = int64(hdr.endian.Uint64(body[off+16 : off+24]))
			count = int64(hdr.endian.Uint64(body[off+24 : off+32]))
			off += 32
		} else if hdr.ptrSize == 8 {
			if off+24 > len(body) {
				break
			}
			code = trimBlendCode(body[off : off+4])
			length = int64(int32(hdr.endian.Uint32(body[off+4 : off+8])))
			oldPtr = hdr.endian.Uint64(body[off+8 : off+16])
			sdnaNr = int32(hdr.endian.Uint32(body[off+16 : off+20]))
			count = int64(int32(hdr.endian.Uint32(body[off+20 : off+24])))
			off += 24
		} else {
			if off+20 > len(body) {
				break
			}
			code = trimBlendCode(body[off : off+4])
			length = int64(int32(hdr.endian.Uint32(body[off+4 : off+8])))
			oldPtr = uint64(hdr.endian.Uint32(body[off+8 : off+12]))
			sdnaNr = int32(hdr.endian.Uint32(body[off+12 : off+16]))
			count = int64(int32(hdr.endian.Uint32(body[off+16 : off+20])))
			off += 20
		}
		if code == "ENDB" {
			break
		}
		if length < 0 || length > int64(len(body)-off) {
			break
		}
		blocks = append(blocks, blendBlock{
			code:   code,
			sdnaNr: sdnaNr,
			oldPtr: oldPtr,
			length: length,
			count:  count,
			data:   body[off : off+int(length)],
		})
		off += int(length)
	}
	return blocks, nil
}

func trimBlendCode(b []byte) string {
	end := len(b)
	for end > 0 && b[end-1] == 0 {
		end--
	}
	return string(b[:end])
}

func decodeBlendTESTThumb(data []byte, endian binary.ByteOrder) *image.RGBA {
	if len(data) < 8 {
		return nil
	}
	w := int(int32(endian.Uint32(data[0:4])))
	h := int(int32(endian.Uint32(data[4:8])))
	if w <= 0 || h <= 0 || w > 4096 || h > 4096 || len(data)-8 != w*h*4 {
		return nil
	}
	// Blender stores TEST thumbnails bottom-up RGBA (matching blendthumb_extract.cc).
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	src := data[8:]
	rowBytes := w * 4
	for y := range h {
		dstRow := img.Pix[y*img.Stride : y*img.Stride+rowBytes]
		srcRow := src[(h-1-y)*rowBytes : (h-y)*rowBytes]
		copy(dstRow, srcRow)
	}
	return img
}

func parseSDNA(data []byte, endian binary.ByteOrder, ptrSize int) (*sdnaCatalog, error) {
	if len(data) < 12 || string(data[0:4]) != "SDNA" {
		return nil, errors.New("invalid SDNA block")
	}
	off := 4
	align4 := func() {
		if rem := off % 4; rem != 0 {
			off += 4 - rem
		}
	}
	if off+8 > len(data) || string(data[off:off+4]) != "NAME" {
		return nil, errors.New("SDNA missing NAME")
	}
	nameCount := int(endian.Uint32(data[off+4 : off+8]))
	off += 8
	if nameCount > len(data)-off {
		return nil, errors.New("SDNA truncated NAME")
	}
	names := make([]string, nameCount)
	for i := range nameCount {
		nul := bytes.IndexByte(data[off:], 0)
		if nul < 0 {
			return nil, errors.New("SDNA truncated NAME")
		}
		names[i] = string(data[off : off+nul])
		off += nul + 1
	}
	align4()

	if off+8 > len(data) || string(data[off:off+4]) != "TYPE" {
		return nil, errors.New("SDNA missing TYPE")
	}
	typeCount := int(endian.Uint32(data[off+4 : off+8]))
	off += 8
	if typeCount > len(data)-off {
		return nil, errors.New("SDNA truncated TYPE")
	}
	types := make([]string, typeCount)
	for i := range typeCount {
		nul := bytes.IndexByte(data[off:], 0)
		if nul < 0 {
			return nil, errors.New("SDNA truncated TYPE")
		}
		types[i] = string(data[off : off+nul])
		off += nul + 1
	}
	align4()

	if off+4 > len(data) || string(data[off:off+4]) != "TLEN" {
		return nil, errors.New("SDNA missing TLEN")
	}
	off += 4
	if off+typeCount*2 > len(data) {
		return nil, errors.New("SDNA truncated TLEN")
	}
	typeLen := make([]int, typeCount)
	for i := range typeCount {
		typeLen[i] = int(endian.Uint16(data[off : off+2]))
		off += 2
	}
	align4()

	if off+8 > len(data) || string(data[off:off+4]) != "STRC" {
		return nil, errors.New("SDNA missing STRC")
	}
	structCount := int(endian.Uint32(data[off+4 : off+8]))
	off += 8
	if structCount > (len(data)-off)/4 {
		return nil, errors.New("SDNA truncated STRC")
	}
	cat := &sdnaCatalog{
		types:   types,
		typeLen: typeLen,
		structs: make([]*dnaStruct, structCount),
		byName:  make(map[string]*dnaStruct, structCount),
	}
	for i := range structCount {
		if off+4 > len(data) {
			break
		}
		typeIdx := int(endian.Uint16(data[off : off+2]))
		fieldCount := int(endian.Uint16(data[off+2 : off+4]))
		off += 4
		if fieldCount > (len(data)-off)/4 {
			return nil, errors.New("SDNA truncated fields")
		}
		if typeIdx < 0 || typeIdx >= typeCount {
			return nil, errors.New("SDNA invalid struct type index")
		}
		st := &dnaStruct{
			name:   types[typeIdx],
			size:   typeLen[typeIdx],
			fields: make(map[string]dnaField, fieldCount),
		}
		fieldOff := 0
		for range fieldCount {
			if off+4 > len(data) {
				break
			}
			ftIdx := int(endian.Uint16(data[off : off+2]))
			fnIdx := int(endian.Uint16(data[off+2 : off+4]))
			off += 4
			if ftIdx >= typeCount || fnIdx >= nameCount {
				continue
			}
			rawName := names[fnIdx]
			baseName, isPtr, elemCnt := parseDNAFieldName(rawName)
			fSize := typeLen[ftIdx] * elemCnt
			if isPtr {
				fSize = ptrSize * elemCnt
			}
			st.fields[baseName] = dnaField{
				typeName: types[ftIdx],
				name:     rawName,
				baseName: baseName,
				isPtr:    isPtr,
				elemCnt:  elemCnt,
				offset:   fieldOff,
				size:     fSize,
			}
			fieldOff += fSize
		}
		cat.structs[i] = st
		cat.byName[st.name] = st
	}
	return cat, nil
}

func parseDNAFieldName(raw string) (base string, isPtr bool, count int) {
	count = 1
	s := raw
	if strings.Contains(s, "(") {
		// function pointer like (*func)()
		isPtr = true
		s = strings.TrimLeft(s, "*(")
		if idx := strings.IndexAny(s, ")["); idx >= 0 {
			s = s[:idx]
		}
		return s, true, 1
	}
	for strings.HasPrefix(s, "*") {
		isPtr = true
		s = s[1:]
	}
	for {
		l := strings.IndexByte(s, '[')
		if l < 0 {
			break
		}
		r := strings.IndexByte(s[l:], ']')
		if r < 0 {
			break
		}
		dim := parseASCIIInt([]byte(s[l+1 : l+r]))
		if dim > 0 {
			count *= dim
		}
		s = s[:l] + s[l+r+1:]
	}
	return s, isPtr, count
}

func (c *sdnaCatalog) structAt(nr int32) *dnaStruct {
	if c == nil || nr < 0 || int(nr) >= len(c.structs) {
		return nil
	}
	return c.structs[nr]
}

func (dna *sdnaCatalog) idName(st *dnaStruct, data []byte) string {
	if field, ok := st.fields["id"]; ok && field.offset+field.size <= len(data) {
		if id := dna.byName[field.typeName]; id != nil {
			name := readCStringField(id, data[field.offset:field.offset+field.size], "name")
			if len(name) > 2 {
				return name[2:]
			}
		}
	}
	// Look for standard ID name in first 128 bytes: 2-letter uppercase prefix followed by printable ASCII.
	if f, ok := st.fields["name"]; ok && f.offset < len(data) {
		s := cString(data[f.offset:min(f.offset+f.size, len(data))])
		if len(s) > 2 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z' {
			return s[2:]
		}
		return s
	}
	// For ID blocks, ID.name is typically at offset 24 (64-bit) or 32 (Blender 3.x+ with asset_data/session_uuid)
	// Walk through DNA ID struct if needed via helper; here try scanning common ID.name prefixes.
	for _, off := range []int{32, 24, 40, 48, 16} {
		if off+4 <= len(data) && data[off] >= 'A' && data[off] <= 'Z' && data[off+1] >= 'A' && data[off+1] <= 'Z' {
			s := cString(data[off:min(off+66, len(data))])
			if len(s) > 2 && isPrintableASCII(s[2:]) {
				return s[2:]
			}
		}
	}
	return ""
}

func isPrintableASCII(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func cString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return string(b[:i])
	}
	return string(b)
}

func readCStringField(st *dnaStruct, data []byte, field string) string {
	f, ok := st.fields[field]
	if !ok || f.offset+1 > len(data) {
		return ""
	}
	end := min(f.offset+f.size, len(data))
	return cString(data[f.offset:end])
}

func readPtrField(st *dnaStruct, data []byte, field string, endian binary.ByteOrder, ptrSize int) uint64 {
	f, ok := st.fields[field]
	if !ok || f.offset+ptrSize > len(data) {
		return 0
	}
	return readUintPtr(data, f.offset, endian, ptrSize)
}

func readUintPtr(data []byte, off int, endian binary.ByteOrder, ptrSize int) uint64 {
	if off+ptrSize > len(data) {
		return 0
	}
	if ptrSize == 8 {
		return endian.Uint64(data[off : off+8])
	}
	return uint64(endian.Uint32(data[off : off+4]))
}

func readIntField(st *dnaStruct, data []byte, field string, endian binary.ByteOrder, def int) int {
	f, ok := st.fields[field]
	if !ok || f.offset+f.size > len(data) {
		return def
	}
	switch f.size {
	case 1:
		return int(int8(data[f.offset]))
	case 2:
		return int(int16(endian.Uint16(data[f.offset : f.offset+2])))
	case 4:
		return int(int32(endian.Uint32(data[f.offset : f.offset+4])))
	case 8:
		return int(int64(endian.Uint64(data[f.offset : f.offset+8])))
	default:
		return def
	}
}

func readFloatField(st *dnaStruct, data []byte, field string, endian binary.ByteOrder, def float32) float32 {
	f, ok := st.fields[field]
	if !ok || f.offset+4 > len(data) {
		return def
	}
	return math.Float32frombits(endian.Uint32(data[f.offset : f.offset+4]))
}

func readBlendObMat(st *dnaStruct, data []byte, endian binary.ByteOrder) [16]float32 {
	// Identity default
	mat := [16]float32{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, 0,
		0, 0, 0, 1,
	}
	// Try obmat (legacy through Blender 4.x) or object_to_world
	for _, fieldName := range []string{"obmat", "object_to_world"} {
		if f, ok := st.fields[fieldName]; ok && f.offset+64 <= len(data) {
			for i := range 16 {
				mat[i] = math.Float32frombits(endian.Uint32(data[f.offset+i*4 : f.offset+i*4+4]))
			}
			// Check non-zero diagonal/row so uninitialized zero obmat falls back to loc/rot/size
			if mat[0] != 0 || mat[5] != 0 || mat[10] != 0 || mat[15] != 0 {
				return mat
			}
		}
	}
	// Fallback: build translation from loc[3] and scale[3]
	if f, ok := st.fields["loc"]; ok && f.offset+12 <= len(data) {
		mat[12] = math.Float32frombits(endian.Uint32(data[f.offset : f.offset+4]))
		mat[13] = math.Float32frombits(endian.Uint32(data[f.offset+4 : f.offset+8]))
		mat[14] = math.Float32frombits(endian.Uint32(data[f.offset+8 : f.offset+12]))
	}
	if f, ok := st.fields["scale"]; ok && f.offset+12 <= len(data) {
		sx := math.Float32frombits(endian.Uint32(data[f.offset : f.offset+4]))
		sy := math.Float32frombits(endian.Uint32(data[f.offset+4 : f.offset+8]))
		sz := math.Float32frombits(endian.Uint32(data[f.offset+8 : f.offset+12]))
		if sx != 0 || sy != 0 || sz != 0 {
			mat[0], mat[5], mat[10] = sx, sy, sz
		}
	}
	return mat
}

func transformBlenderToYUp(obmat [16]float32, p [3]float32) [3]float32 {
	// Blender stores obmat column-major: col 0..2 basis, col 3 translation.
	wx := obmat[0]*p[0] + obmat[4]*p[1] + obmat[8]*p[2] + obmat[12]
	wy := obmat[1]*p[0] + obmat[5]*p[1] + obmat[9]*p[2] + obmat[13]
	wz := obmat[2]*p[0] + obmat[6]*p[1] + obmat[10]*p[2] + obmat[14]
	// Convert Blender Z-up to standard Y-up: (x, z, -y)
	return [3]float32{wx, wz, -wy}
}

func parseBlendMeshBlock(b *blendBlock, byPtr map[uint64]*blendBlock, dna *sdnaCatalog, hdr blendHeader, matIndexByPtr map[uint64]int) *parsedBlendMesh {
	st := dna.structAt(b.sdnaNr)
	if st == nil {
		return nil
	}
	name := nonEmpty(dna.idName(st, b.data), "Mesh")
	totVert := readIntField(st, b.data, "totvert", hdr.endian, readIntField(st, b.data, "verts_num", hdr.endian, 0))
	totPoly := readIntField(st, b.data, "totpoly", hdr.endian, 0)
	if totPoly == 0 {
		totPoly = readIntField(st, b.data, "faces_num", hdr.endian, 0)
	}
	totLoop := readIntField(st, b.data, "totloop", hdr.endian, 0)
	if totLoop == 0 {
		totLoop = readIntField(st, b.data, "corners_num", hdr.endian, 0)
	}

	attributes := blendMeshAttributes(st, b.data, byPtr, dna, hdr)
	var positions [][3]float32
	if mvPtr := readPtrField(st, b.data, "mvert", hdr.endian, hdr.ptrSize); mvPtr != 0 {
		if mvBlock := byPtr[mvPtr]; mvBlock != nil {
			positions = readMVertPositions(mvBlock, dna, hdr, totVert)
		}
	}
	if len(positions) == 0 {
		positions = readFloat3Array(attributes.positions, hdr.endian, totVert)
	}
	if len(positions) == 0 {
		if layerData := findCustomDataLayer(st, b.data, "vdata", "position", 48, byPtr, dna, hdr); layerData != nil {
			positions = readFloat3Array(layerData, hdr.endian, totVert)
		}
	}
	if len(positions) == 0 {
		return nil
	}

	// Optional vertex color attribute ("Col" / byte color / float color)
	var vColors [][4]float32
	if colData := findCustomDataLayer(st, b.data, "vdata", "", 17, byPtr, dna, hdr); colData != nil {
		vColors = readByteColorArray(colData, len(positions))
	}

	// 2. Corner vertex indices (mloop or Blender 3.6+/4.x/5.x CustomData ".corner_vert" int32 layer)
	var loopVerts []uint32
	if mlPtr := readPtrField(st, b.data, "mloop", hdr.endian, hdr.ptrSize); mlPtr != 0 {
		if mlBlock := byPtr[mlPtr]; mlBlock != nil {
			loopVerts = readMLoopVerts(mlBlock, dna, hdr, totLoop)
		}
	}
	if len(loopVerts) == 0 {
		loopVerts = readInt32AsUint32Array(attributes.corners, hdr.endian, totLoop)
	}
	if len(loopVerts) == 0 {
		if layerData := findCustomDataLayer(st, b.data, "ldata", ".corner_vert", 11, byPtr, dna, hdr); layerData != nil {
			loopVerts = readInt32AsUint32Array(layerData, hdr.endian, totLoop)
		}
	}

	// Optional UV layer (MLoopUV / CD_PROP_FLOAT2)
	var loopUVs [][2]float32
	if attributes.uvs != nil {
		loopUVs = readFloat2Array(attributes.uvs, hdr.endian, len(loopVerts))
	} else if uvData := findCustomDataLayer(st, b.data, "ldata", "", 49, byPtr, dna, hdr); uvData != nil {
		loopUVs = readFloat2Array(uvData, hdr.endian, len(loopVerts))
	} else if uvData := findCustomDataLayer(st, b.data, "ldata", "", 16, byPtr, dna, hdr); uvData != nil {
		// Legacy MLoopUV (uv[2] float + flag int32 = 12 bytes)
		n := min(len(uvData)/12, len(loopVerts))
		loopUVs = make([][2]float32, n)
		for i := range n {
			u := math.Float32frombits(hdr.endian.Uint32(uvData[i*12 : i*12+4]))
			v := math.Float32frombits(hdr.endian.Uint32(uvData[i*12+4 : i*12+8]))
			loopUVs[i] = [2]float32{u, 1 - v}
		}
	}

	// 3. Polygons: Blender 3.6+/4.x/5.x face_offset_indices OR legacy mpoly OR legacy mface
	var indices []uint32
	foPtr := readPtrField(st, b.data, "face_offset_indices", hdr.endian, hdr.ptrSize)
	if foPtr == 0 {
		foPtr = readPtrField(st, b.data, "poly_offset_indices", hdr.endian, hdr.ptrSize)
	}
	if foPtr != 0 && len(loopVerts) > 0 {
		if foBlock := byPtr[foPtr]; foBlock != nil {
			offsets := readInt32AsUint32Array(foBlock.data, hdr.endian, totPoly+1)
			indices = make([]uint32, 0, max(len(loopVerts), totPoly*3))
			for p := 0; p+1 < len(offsets); p++ {
				start, end := int(offsets[p]), int(offsets[p+1])
				if end > len(loopVerts) || end-start < 3 {
					return nil
				}
				v0 := loopVerts[start]
				for k := start + 1; k+1 < end; k++ {
					indices = append(indices, v0, loopVerts[k], loopVerts[k+1])
				}
			}
		}
	}
	if len(indices) == 0 && len(loopVerts) > 0 {
		if mpPtr := readPtrField(st, b.data, "mpoly", hdr.endian, hdr.ptrSize); mpPtr != 0 {
			if mpBlock := byPtr[mpPtr]; mpBlock != nil {
				indices = triangulateMPoly(mpBlock, dna, hdr, totPoly, loopVerts)
			}
		}
	}
	// Very old Blender 2.5/2.6 MFace fallback
	if len(indices) == 0 {
		if mfPtr := readPtrField(st, b.data, "mface", hdr.endian, hdr.ptrSize); mfPtr != 0 {
			if mfBlock := byPtr[mfPtr]; mfBlock != nil {
				totFace := readIntField(st, b.data, "totface", hdr.endian, 0)
				indices = triangulateMFace(mfBlock, dna, hdr, totFace)
			}
		}
	}
	if len(indices) < 3 {
		return nil
	}
	for _, index := range indices {
		if int(index) >= len(positions) {
			return nil
		}
	}

	// Assemble Vertex slice (average UVs per vertex when present).
	verts := make([]Vertex, len(positions))
	for i, p := range positions {
		col := [4]float32{1, 1, 1, 1}
		if i < len(vColors) {
			col = vColors[i]
		}
		verts[i] = Vertex{
			Pos:        p,
			Color:      col,
			GroupColor: [4]float32{0.78, 0.78, 0.78, 1},
		}
	}
	if len(loopUVs) == len(loopVerts) {
		for li, vi := range loopVerts {
			if int(vi) < len(verts) {
				verts[vi].UV = loopUVs[li]
			}
		}
	}

	matIdx := -1
	if matPtr := readPtrField(st, b.data, "mat", hdr.endian, hdr.ptrSize); matPtr != 0 {
		if arrBlock := byPtr[matPtr]; arrBlock != nil && len(arrBlock.data) >= hdr.ptrSize {
			firstMat := readUintPtr(arrBlock.data, 0, hdr.endian, hdr.ptrSize)
			if idx, ok := matIndexByPtr[firstMat]; ok {
				matIdx = idx
			}
		}
	}

	return &parsedBlendMesh{
		name:     name,
		verts:    verts,
		indices:  indices,
		matIndex: matIdx,
		hasColor: len(vColors) > 0,
	}
}

func readMVertPositions(b *blendBlock, dna *sdnaCatalog, hdr blendHeader, count int) [][3]float32 {
	st := dna.structAt(b.sdnaNr)
	stride := 20
	coOff := 0
	if st != nil && st.size > 0 {
		stride = st.size
		if f, ok := st.fields["co"]; ok {
			coOff = f.offset
		}
	}
	n := len(b.data) / stride
	if count > 0 && count < n {
		n = count
	}
	out := make([][3]float32, n)
	for i := range n {
		base := i*stride + coOff
		if base+12 > len(b.data) {
			break
		}
		out[i] = [3]float32{
			math.Float32frombits(hdr.endian.Uint32(b.data[base : base+4])),
			math.Float32frombits(hdr.endian.Uint32(b.data[base+4 : base+8])),
			math.Float32frombits(hdr.endian.Uint32(b.data[base+8 : base+12])),
		}
	}
	return out
}

func readMLoopVerts(b *blendBlock, dna *sdnaCatalog, hdr blendHeader, count int) []uint32 {
	st := dna.structAt(b.sdnaNr)
	stride := 8
	vOff := 0
	if st != nil && st.size > 0 {
		stride = st.size
		if f, ok := st.fields["v"]; ok {
			vOff = f.offset
		}
	}
	n := len(b.data) / stride
	if count > 0 && count < n {
		n = count
	}
	out := make([]uint32, n)
	for i := range n {
		base := i*stride + vOff
		if base+4 > len(b.data) {
			break
		}
		out[i] = hdr.endian.Uint32(b.data[base : base+4])
	}
	return out
}

func triangulateMPoly(b *blendBlock, dna *sdnaCatalog, hdr blendHeader, count int, loopVerts []uint32) []uint32 {
	st := dna.structAt(b.sdnaNr)
	stride := 12
	lsOff, totOff := 0, 4
	if st != nil && st.size > 0 {
		stride = st.size
		if f, ok := st.fields["loopstart"]; ok {
			lsOff = f.offset
		}
		if f, ok := st.fields["totloop"]; ok {
			totOff = f.offset
		}
	}
	n := len(b.data) / stride
	if count > 0 && count < n {
		n = count
	}
	var out []uint32
	for i := range n {
		base := i * stride
		if base+max(lsOff, totOff)+4 > len(b.data) {
			break
		}
		start := int(int32(hdr.endian.Uint32(b.data[base+lsOff : base+lsOff+4])))
		cnt := int(int32(hdr.endian.Uint32(b.data[base+totOff : base+totOff+4])))
		if start < 0 || cnt < 3 || start+cnt > len(loopVerts) {
			continue
		}
		v0 := loopVerts[start]
		for k := 1; k+1 < cnt; k++ {
			out = append(out, v0, loopVerts[start+k], loopVerts[start+k+1])
		}
	}
	return out
}

func triangulateMFace(b *blendBlock, dna *sdnaCatalog, hdr blendHeader, count int) []uint32 {
	st := dna.structAt(b.sdnaNr)
	stride := 20
	if st != nil && st.size > 0 {
		stride = st.size
	}
	n := len(b.data) / stride
	if count > 0 && count < n {
		n = count
	}
	var out []uint32
	for i := range n {
		base := i * stride
		if base+16 > len(b.data) {
			break
		}
		v1 := hdr.endian.Uint32(b.data[base : base+4])
		v2 := hdr.endian.Uint32(b.data[base+4 : base+8])
		v3 := hdr.endian.Uint32(b.data[base+8 : base+12])
		v4 := hdr.endian.Uint32(b.data[base+12 : base+16])
		out = append(out, v1, v2, v3)
		if v4 != 0 {
			out = append(out, v1, v3, v4)
		}
	}
	return out
}

type blendAttributes struct {
	positions []byte
	corners   []byte
	uvs       []byte
}

func blendMeshAttributes(mesh *dnaStruct, data []byte, byPtr map[uint64]*blendBlock, dna *sdnaCatalog, hdr blendHeader) blendAttributes {
	var result blendAttributes
	field, ok := mesh.fields["attribute_storage"]
	storage := dna.byName["AttributeStorage"]
	attribute := dna.byName["Attribute"]
	array := dna.byName["AttributeArray"]
	if !ok || field.offset+field.size > len(data) || storage == nil || attribute == nil || attribute.size <= 0 || array == nil {
		return result
	}
	resolve := func(st *dnaStruct, record []byte, name string) *blendBlock {
		return byPtr[readPtrField(st, record, name, hdr.endian, hdr.ptrSize)]
	}
	metadata := data[field.offset : field.offset+field.size]
	list := resolve(storage, metadata, "dna_attributes")
	if list == nil {
		return result
	}
	count := readIntField(storage, metadata, "dna_attributes_num", hdr.endian, 0)
	for index := range min(count, len(list.data)/attribute.size) {
		record := list.data[index*attribute.size : (index+1)*attribute.size]
		name := resolve(attribute, record, "name")
		values := resolve(attribute, record, "data")
		if name == nil || values == nil || dna.structAt(values.sdnaNr) != array {
			continue
		}
		buffer := resolve(array, values.data, "data")
		if buffer == nil {
			continue
		}
		domain := readIntField(attribute, record, "domain", hdr.endian, -1)
		kind := readIntField(attribute, record, "data_type", hdr.endian, -1)
		switch cString(name.data) {
		case "position":
			result.positions = buffer.data
		case ".corner_vert":
			result.corners = buffer.data
		default:
			if domain == 3 && kind == 6 && result.uvs == nil {
				result.uvs = buffer.data
			}
		}
	}
	return result
}

func findCustomDataLayer(meshSt *dnaStruct, meshData []byte, cdField, wantName string, wantType int, byPtr map[uint64]*blendBlock, dna *sdnaCatalog, hdr blendHeader) []byte {
	f, ok := meshSt.fields[cdField]
	if !ok {
		switch cdField {
		case "vdata":
			f, ok = meshSt.fields["vert_data"]
		case "ldata":
			f, ok = meshSt.fields["corner_data"]
		}
	}
	if !ok || f.offset+f.size > len(meshData) {
		return nil
	}
	cdSt := dna.byName["CustomData"]
	if cdSt == nil {
		return nil
	}
	cdSlice := meshData[f.offset : f.offset+f.size]
	layersPtr := readPtrField(cdSt, cdSlice, "layers", hdr.endian, hdr.ptrSize)
	totLayer := readIntField(cdSt, cdSlice, "totlayer", hdr.endian, 0)
	if layersPtr == 0 || totLayer <= 0 {
		return nil
	}
	layersBlock := byPtr[layersPtr]
	if layersBlock == nil {
		return nil
	}
	layerSt := dna.byName["CustomDataLayer"]
	if layerSt == nil || layerSt.size <= 0 {
		return nil
	}
	n := min(totLayer, len(layersBlock.data)/layerSt.size)
	for i := range n {
		rec := layersBlock.data[i*layerSt.size : (i+1)*layerSt.size]
		ltype := readIntField(layerSt, rec, "type", hdr.endian, -1)
		lname := readCStringField(layerSt, rec, "name")
		if wantName != "" && lname != wantName {
			continue
		}
		if wantName == "" && wantType >= 0 && ltype != wantType {
			continue
		}
		dataPtr := readPtrField(layerSt, rec, "data", hdr.endian, hdr.ptrSize)
		if dataPtr != 0 {
			if db := byPtr[dataPtr]; db != nil && len(db.data) > 0 {
				return db.data
			}
		}
	}
	return nil
}

func readFloat3Array(data []byte, endian binary.ByteOrder, maxCount int) [][3]float32 {
	n := len(data) / 12
	if maxCount > 0 && maxCount < n {
		n = maxCount
	}
	out := make([][3]float32, n)
	for i := range n {
		out[i] = [3]float32{
			math.Float32frombits(endian.Uint32(data[i*12 : i*12+4])),
			math.Float32frombits(endian.Uint32(data[i*12+4 : i*12+8])),
			math.Float32frombits(endian.Uint32(data[i*12+8 : i*12+12])),
		}
	}
	return out
}

func readFloat2Array(data []byte, endian binary.ByteOrder, maxCount int) [][2]float32 {
	n := len(data) / 8
	if maxCount > 0 && maxCount < n {
		n = maxCount
	}
	out := make([][2]float32, n)
	for i := range n {
		out[i] = [2]float32{
			math.Float32frombits(endian.Uint32(data[i*8 : i*8+4])),
			1 - math.Float32frombits(endian.Uint32(data[i*8+4 : i*8+8])),
		}
	}
	return out
}

func readInt32AsUint32Array(data []byte, endian binary.ByteOrder, maxCount int) []uint32 {
	n := len(data) / 4
	if maxCount > 0 && maxCount < n {
		n = maxCount
	}
	out := make([]uint32, n)
	for i := range n {
		out[i] = endian.Uint32(data[i*4 : i*4+4])
	}
	return out
}

func readByteColorArray(data []byte, maxCount int) [][4]float32 {
	n := len(data) / 4
	if maxCount > 0 && maxCount < n {
		n = maxCount
	}
	out := make([][4]float32, n)
	for i := range n {
		out[i] = [4]float32{
			float32(data[i*4]) / 255.0,
			float32(data[i*4+1]) / 255.0,
			float32(data[i*4+2]) / 255.0,
			float32(data[i*4+3]) / 255.0,
		}
	}
	return out
}

func inspectBlendNodeTree(ntPtr uint64, byPtr map[uint64]*blendBlock, dna *sdnaCatalog, hdr blendHeader, images map[uint64]*image.RGBA, mat *Material) {
	ntBlock := byPtr[ntPtr]
	if ntBlock == nil {
		return
	}
	ntSt := dna.structAt(ntBlock.sdnaNr)
	if ntSt == nil {
		return
	}
	nodesField, ok := ntSt.fields["nodes"]
	if !ok || nodesField.offset+hdr.ptrSize > len(ntBlock.data) {
		return
	}
	// ListBase.first is the first pointer in bNodeTree.nodes
	curPtr := readUintPtr(ntBlock.data, nodesField.offset, hdr.endian, hdr.ptrSize)
	visited := map[uint64]bool{}
	for curPtr != 0 && !visited[curPtr] {
		visited[curPtr] = true
		nb := byPtr[curPtr]
		if nb == nil {
			break
		}
		nSt := dna.structAt(nb.sdnaNr)
		if nSt == nil {
			break
		}
		idname := readCStringField(nSt, nb.data, "idname")
		if idname == "ShaderNodeTexImage" {
			imgPtr := readPtrField(nSt, nb.data, "id", hdr.endian, hdr.ptrSize)
			if img, ok := images[imgPtr]; ok && len(mat.Tiles) == 0 {
				mat.Tiles = append(mat.Tiles, TextureTile{UDIM: 1001, BaseColor: img})
			}
		}
		curPtr = readPtrField(nSt, nb.data, "next", hdr.endian, hdr.ptrSize)
	}
}

func decodeBlendPreviewImage(pvPtr uint64, byPtr map[uint64]*blendBlock, dna *sdnaCatalog, hdr blendHeader) *image.RGBA {
	pvBlock := byPtr[pvPtr]
	if pvBlock == nil {
		return nil
	}
	st := dna.structAt(pvBlock.sdnaNr)
	if st == nil {
		return nil
	}
	wf, okW := st.fields["w"]
	hf, okH := st.fields["h"]
	rf, okR := st.fields["rect"]
	if !okW || !okH || !okR {
		return nil
	}
	// PreviewImage has 2 slots: icon [0] and large preview [1]. Prefer slot 1 (larger).
	for _, slot := range []int{1, 0} {
		if wf.offset+slot*4+4 > len(pvBlock.data) || hf.offset+slot*4+4 > len(pvBlock.data) || rf.offset+slot*hdr.ptrSize+hdr.ptrSize > len(pvBlock.data) {
			continue
		}
		w := int(hdr.endian.Uint32(pvBlock.data[wf.offset+slot*4 : wf.offset+slot*4+4]))
		h := int(hdr.endian.Uint32(pvBlock.data[hf.offset+slot*4 : hf.offset+slot*4+4]))
		rectPtr := readUintPtr(pvBlock.data, rf.offset+slot*hdr.ptrSize, hdr.endian, hdr.ptrSize)
		if w <= 0 || h <= 0 || w > 1024 || h > 1024 || rectPtr == 0 {
			continue
		}
		rb := byPtr[rectPtr]
		if rb == nil || len(rb.data) < w*h*4 {
			continue
		}
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		rowBytes := w * 4
		for y := range h {
			copy(img.Pix[y*img.Stride:y*img.Stride+rowBytes], rb.data[(h-1-y)*rowBytes:(h-y)*rowBytes])
		}
		return img
	}
	return nil
}

func resolveBlenderPath(raw, baseDir string) string {
	if raw == "" || baseDir == "" {
		return ""
	}
	raw = filepath.FromSlash(strings.TrimPrefix(raw, "//"))
	if !filepath.IsAbs(raw) {
		return filepath.Join(baseDir, raw)
	}
	return filepath.Clean(raw)
}

func renderMaterialSwatch(mat Material, size int) *image.RGBA {
	sp := MakePreviewSphere(mat.Name, 16, 24, 1.0, 0)
	sc := &Scene{
		Kind:      KindBlender,
		Meshes:    []Mesh{sp},
		Materials: []Material{mat},
	}
	sc.ComputeBoundsAndStats()
	img, err := RenderOffscreen(sc, size, size, ShadingPBR)
	if err != nil {
		return nil
	}
	return img
}

func toRGBA(src image.Image) *image.RGBA {
	if rgba, ok := src.(*image.RGBA); ok {
		return rgba
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func downscalePreview(src *image.RGBA, maxSide int) *image.RGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	if b.Dx() <= maxSide && b.Dy() <= maxSide {
		return src
	}
	return downscaleBox(src, maxSide)
}

func nonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return b
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
