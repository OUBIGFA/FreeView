// Package scene3d provides FreeView's native 3D scene representation, orbit
// camera, PBR/MatCap/channel-solo GPU renderer (built on nsgo/gpu), and
// read-only format parsers for Blender, ZBrush, Substance 3D Painter, and
// Cinema 4D assets.
package scene3d

import (
	"errors"
	"image"
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

var ErrNoPreview = errors.New("no readable model, material or preview image")

// Kind classifies a supported 3D asset family.
type Kind string

const (
	KindUnknown   Kind = ""
	KindThree     Kind = "three"
	KindBlender   Kind = "blender"
	KindZBrush    Kind = "zbrush"
	KindSubstance Kind = "substance"
	KindCinema4D  Kind = "cinema4d"
)

// ViewMode selects how a 3D asset is presented in the FreeView viewport.
type ViewMode string

const (
	ViewModeScene     ViewMode = "scene"     // real-time interactive 3D viewport
	ViewModeThumbnail ViewMode = "thumbnail" // embedded preview bitmap
	ViewModeGallery   ViewMode = "gallery"   // asset / material sphere / texture-set gallery
)

// ShadingMode controls the fragment shader visualization of 3D meshes.
type ShadingMode int

const (
	ShadingPBR        ShadingMode = 0 // full PBR (or clay/polypaint when untextured)
	ShadingMatCap     ShadingMode = 1 // spherical MatCap lighting
	ShadingPolypaint  ShadingMode = 2 // vertex color / polypaint lit
	ShadingPolyGroups ShadingMode = 3 // deterministic per-group palette
	ShadingWireframe  ShadingMode = 4 // shaded + subtle edge highlight / wireframe
	ShadingAlbedo     ShadingMode = 5 // base color solo
	ShadingNormal     ShadingMode = 6 // normal channel solo
	ShadingRoughness  ShadingMode = 7 // roughness channel solo
	ShadingMetallic   ShadingMode = 8 // metallic channel solo
	ShadingHeight     ShadingMode = 9 // height / displacement channel solo
	ShadingAO         ShadingMode = 10 // ambient occlusion solo
	ShadingEmissive   ShadingMode = 11 // emissive channel solo
	ShadingClay       ShadingMode = 12 // neutral studio white-model clay
)

// Extensions lists every 3D asset extension FreeView recognizes by default.
var (
	BlenderExtensions   = []string{".blend", ".blend1"}
	ZBrushExtensions    = []string{".ztl", ".zpr", ".zmt", ".zbp", ".zgr", ".zsl", ".zrp", ".znm", ".zfp", ".zam", ".zli"}
	SubstanceExtensions = []string{".spp", ".spt", ".spsm", ".spmsk", ".sppr", ".spexp"}
	Cinema4DExtensions  = []string{".c4d"}
)

var allExtensions = func() []string {
	var out []string
	out = append(out, ThreeExtensions...)
	out = append(out, BlenderExtensions...)
	out = append(out, ZBrushExtensions...)
	out = append(out, SubstanceExtensions...)
	out = append(out, Cinema4DExtensions...)
	return out
}()

// Extensions returns all supported 3D asset extensions (lowercase with leading dot).
func Extensions() []string { return slices.Clone(allExtensions) }

// IsSupported reports whether name has a supported 3D asset extension.
func IsSupported(name string) bool {
	return KindOf(name) != KindUnknown
}

// KindOf identifies the 3D asset family from filename extension.
func KindOf(name string) Kind {
	ext := strings.ToLower(filepath.Ext(name))
	switch {
	case slices.Contains(ThreeExtensions, ext):
		return KindThree
	case slices.Contains(BlenderExtensions, ext):
		return KindBlender
	case slices.Contains(ZBrushExtensions, ext):
		return KindZBrush
	case slices.Contains(SubstanceExtensions, ext):
		return KindSubstance
	case slices.Contains(Cinema4DExtensions, ext):
		return KindCinema4D
	default:
		return KindUnknown
	}
}

// Vertex is the interleaved GPU vertex layout (64 bytes per vertex):
//   loc 0: Pos       [3]float32 (offset 0)
//   loc 1: Normal    [3]float32 (offset 12)
//   loc 2: UV        [2]float32 (offset 24)
//   loc 3: Color     [4]float32 (offset 32) — Polypaint / vertex color / default white
//   loc 4: GroupColor[4]float32 (offset 48) — PolyGroup palette color (RGB) + UV tile index / flags (A)
type Vertex struct {
	Pos        [3]float32
	Normal     [3]float32
	UV         [2]float32
	Color      [4]float32
	GroupColor [4]float32
}

// SculptLayer holds per-vertex delta displacements for a ZBrush Sculpt Layer.
type SculptLayer struct {
	Name      string
	Intensity float32 // default 1.0, user adjustable [-1, 1] or [0, 1]
	Enabled   bool
	// Deltas has length == len(Mesh.BasePositions) (or sparse index+delta).
	Deltas [][3]float32
}

// TextureTile represents one UDIM or standard 2D texture tile for PBR channels.
type TextureTile struct {
	UDIM       int // 1001, 1002, ... (0 or 1001 for single tile)
	BaseColor  *image.RGBA
	Normal     *image.RGBA
	Roughness  *image.RGBA
	Metallic   *image.RGBA
	Height     *image.RGBA
	AO         *image.RGBA
	Emissive   *image.RGBA
}

// Material holds PBR parameters and optional UDIM texture tiles for a mesh or texture set.
type Material struct {
	Name      string
	BaseColor [4]float32
	Metallic  float32
	Roughness float32
	Emissive  [3]float32
	TextureSet string // Substance Texture Set name, if applicable
	Tiles     []TextureTile
}

// Mesh is one renderable 3D surface (Blender object mesh, ZBrush SubTool,
// Substance TextureSet mesh part, or Cinema 4D polygon object).
type Mesh struct {
	Name          string
	Group         string // SubTool / TextureSet / Collection name
	Visible       bool
	MaterialIndex int
	UDIM          int // UDIM tile for split-by-UDIM Substance meshes (0 or 1001+)
	Vertices      []Vertex
	Indices       []uint32
	// BasePositions stores unmodified positions when SculptLayers are present
	// so moving layer sliders recomputes deformed vertex positions cleanly.
	BasePositions [][3]float32
	Layers        []SculptLayer
	HasPolypaint  bool
	HasPolyGroups bool
	PolyGroupCount int
}

// GalleryItem is an asset preview card shown in Gallery view (Blender embedded
// asset/material previews, Cinema 4D on-demand material spheres, ZBrush
// brush/material swatches, Substance smart material/baked map swatches).
type GalleryItem struct {
	Title    string
	Subtitle string
	Category string // "material", "object", "texture", "brush", "thumbnail", ...
	Image    *image.RGBA
	// Material optionally lets clicking a gallery item preview it on a 3D sphere.
	Material *Material
}

// ExternalRef records an external texture or library link audited during parsing
// (e.g. Cinema 4D tex/ links or Blender packed/external image/library references).
type ExternalRef struct {
	Path     string
	Resolved string
	Exists   bool
	Packed   bool
	Kind     string // "texture", "library", "hdri"
}

// CameraPreset describes a camera embedded inside a scene (e.g. Blender Scene camera).
type CameraPreset struct {
	Name   string
	Eye    [3]float32
	Target [3]float32
	FOVDeg float32
}

// Scene is the unified parsed representation of any supported 3D asset.
type Scene struct {
	Kind          Kind
	Format        string // uppercase extension without dot, e.g. "BLEND", "ZTL", "SPP", "C4D"
	Version       string // creator version string if detected, e.g. "Blender 5.0", "ZBrush 2025", "Painter 12.1"
	Title         string
	Summary       string
	Thumbnail     *image.RGBA
	MatCap        *image.RGBA // embedded or default MatCap sphere texture (for ZBrush / .zmt)
	Meshes        []Mesh
	Materials     []Material
	TextureSets   []string // ordered unique texture-set / subtool names for toggle UI
	AvailableModes []ViewMode
	DefaultMode   ViewMode
	DefaultShading ShadingMode
	Gallery       []GalleryItem
	ExternalRefs  []ExternalRef
	Cameras       []CameraPreset
	Stats         SceneStats
	Notes         []string // human-readable parser findings / graceful degradation notices
	BoundsMin     [3]float32
	BoundsMax     [3]float32

	// Three.js-backed scene metadata. When Kind == KindThree, rendering and
	// camera interaction run inside the embedded offline Three.js WebGL2 view.
	ThreePath       string
	ThreeData       []byte
	ThreeRenderer   string
	ThreeNodes      []ThreeNode
	ThreeAnimations []ThreeAnimation
}

// IsThree reports whether this scene is rendered by the bundled Three.js engine.
func (s *Scene) IsThree() bool { return s != nil && s.Kind == KindThree }

// NewThreeScene creates a lightweight descriptor for a file rendered by Three.js.
// On-disk files keep ThreeData nil so models stream directly over the local scheme.
func NewThreeScene(filePath string, data []byte) *Scene {
	ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(filePath), "."))
	if ext == "" {
		ext = "3D"
	}
	return &Scene{
		Kind:           KindThree,
		Format:         ext,
		Version:        ThreeFormatLabel(filePath) + " · Three.js " + ThreeComponents.Release,
		Title:          filepath.Base(filePath),
		AvailableModes: []ViewMode{ViewModeScene},
		DefaultMode:    ViewModeScene,
		DefaultShading: ShadingPBR,
		ThreePath:      filePath,
		ThreeData:      data,
	}
}

func (scene *Scene) finishNative() (*Scene, error) {
	scene.ComputeBoundsAndStats()
	if len(scene.Meshes) > 0 {
		scene.AvailableModes = append(scene.AvailableModes, ViewModeScene)
	}
	if scene.Thumbnail != nil {
		scene.AvailableModes = append(scene.AvailableModes, ViewModeThumbnail)
	} else if len(scene.Meshes) > 0 {
		thumbnail, err := RenderOffscreen(scene, 256, 256, scene.DefaultShading)
		if err != nil && len(scene.Gallery) == 0 {
			return nil, err
		}
		scene.Thumbnail = thumbnail
	}
	if len(scene.Gallery) > 0 {
		scene.AvailableModes = append(scene.AvailableModes, ViewModeGallery)
	}
	if len(scene.AvailableModes) == 0 {
		return nil, ErrNoPreview
	}
	if !slices.Contains(scene.AvailableModes, scene.DefaultMode) {
		scene.DefaultMode = scene.AvailableModes[0]
	}
	return scene, nil
}

// SceneStats summarizes geometry and asset counts for the info HUD.
type SceneStats struct {
	MeshCount       int
	VertexCount     int
	TriangleCount   int
	MaterialCount   int
	TextureSetCount int
	UDIMCount       int
	SubToolCount    int
	LayerCount      int
	CameraCount     int
	ExternalRefCount int
	MissingRefCount int
}

// RetainedBytes counts the large CPU buffers held by a cached scene. Gallery
// entries and material tiles can share the same decoded image.
func (s *Scene) RetainedBytes() int {
	total := cap(s.ThreeData)
	for _, mesh := range s.Meshes {
		// Vertex has sixteen float32 components, positions and deltas have three.
		total += cap(mesh.Vertices)*64 + cap(mesh.Indices)*4 + cap(mesh.BasePositions)*12
		for _, layer := range mesh.Layers {
			total += cap(layer.Deltas) * 12
		}
	}
	seen := make(map[*image.RGBA]bool)
	add := func(img *image.RGBA) {
		if img != nil && !seen[img] {
			seen[img] = true
			total += cap(img.Pix)
		}
	}
	add(s.Thumbnail)
	add(s.MatCap)
	for _, item := range s.Gallery {
		add(item.Image)
	}
	for _, mat := range s.Materials {
		for _, tile := range mat.Tiles {
			add(tile.BaseColor)
			add(tile.Normal)
			add(tile.Roughness)
			add(tile.Metallic)
			add(tile.Height)
			add(tile.AO)
			add(tile.Emissive)
		}
	}
	return total
}

// ComputeBoundsAndStats computes AABB bounds, vertex/triangle totals, and
// ensures every mesh has valid unit normals.
func (s *Scene) ComputeBoundsAndStats() {
	minV := [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}
	maxV := [3]float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
	anyVert := false

	s.Stats = SceneStats{
		MaterialCount:    len(s.Materials),
		CameraCount:      len(s.Cameras),
		ExternalRefCount: len(s.ExternalRefs),
	}
	for _, r := range s.ExternalRefs {
		if !r.Exists && !r.Packed {
			s.Stats.MissingRefCount++
		}
	}

	udims := map[int]bool{}
	texSets := map[string]bool{}
	for _, ts := range s.TextureSets {
		texSets[ts] = true
	}

	type meshBounds struct {
		minV [3]float32
		maxV [3]float32
		any  bool
	}
	bounds := make([]meshBounds, len(s.Meshes))
	processMesh := func(mi int) {
		m := &s.Meshes[mi]
		ensureNormals(m)
		b := meshBounds{
			minV: [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32},
			maxV: [3]float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32},
		}
		verts := m.Vertices
		if len(verts) > 0 {
			b.any = true
			minX, minY, minZ := verts[0].Pos[0], verts[0].Pos[1], verts[0].Pos[2]
			maxX, maxY, maxZ := minX, minY, minZ
			for i := 1; i < len(verts); i++ {
				p := verts[i].Pos
				if p[0] < minX {
					minX = p[0]
				} else if p[0] > maxX {
					maxX = p[0]
				}
				if p[1] < minY {
					minY = p[1]
				} else if p[1] > maxY {
					maxY = p[1]
				}
				if p[2] < minZ {
					minZ = p[2]
				} else if p[2] > maxZ {
					maxZ = p[2]
				}
			}
			b.minV = [3]float32{minX, minY, minZ}
			b.maxV = [3]float32{maxX, maxY, maxZ}
		}
		bounds[mi] = b
	}

	totalTris := 0
	for mi := range s.Meshes {
		totalTris += len(s.Meshes[mi].Indices) / 3
	}
	workers := runtime.GOMAXPROCS(0)
	if workers > 1 && len(s.Meshes) > 1 && (len(s.Meshes) >= 16 || totalTris >= 32_000) {
		if workers > len(s.Meshes) {
			workers = len(s.Meshes)
		}
		var next atomic.Int64
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for {
					mi := int(next.Add(1) - 1)
					if mi >= len(s.Meshes) {
						return
					}
					processMesh(mi)
				}
			}()
		}
		wg.Wait()
	} else {
		for mi := range s.Meshes {
			processMesh(mi)
		}
	}

	for mi := range s.Meshes {
		m := &s.Meshes[mi]
		s.Stats.MeshCount++
		s.Stats.VertexCount += len(m.Vertices)
		s.Stats.TriangleCount += len(m.Indices) / 3
		s.Stats.LayerCount += len(m.Layers)
		if m.UDIM >= 1001 {
			udims[m.UDIM] = true
		}
		if m.Group != "" && !texSets[m.Group] {
			texSets[m.Group] = true
			s.TextureSets = append(s.TextureSets, m.Group)
		}
		b := bounds[mi]
		if b.any {
			anyVert = true
			for k := range 3 {
				if b.minV[k] < minV[k] {
					minV[k] = b.minV[k]
				}
				if b.maxV[k] > maxV[k] {
					maxV[k] = b.maxV[k]
				}
			}
		}
	}
	for _, mat := range s.Materials {
		for _, tile := range mat.Tiles {
			if tile.UDIM >= 1001 {
				udims[tile.UDIM] = true
			}
		}
	}
	s.Stats.TextureSetCount = len(s.TextureSets)
	s.Stats.UDIMCount = len(udims)
	if s.Kind == KindZBrush {
		s.Stats.SubToolCount = len(s.Meshes)
	}
	if anyVert {
		s.BoundsMin = minV
		s.BoundsMax = maxV
	} else {
		s.BoundsMin = [3]float32{-1, -1, -1}
		s.BoundsMax = [3]float32{1, 1, 1}
	}
}

// ApplySculptLayers recomputes deformed vertex positions and normals for mesh
// mi from its BasePositions and active SculptLayers.
func (s *Scene) ApplySculptLayers(mi int) {
	if mi < 0 || mi >= len(s.Meshes) {
		return
	}
	m := &s.Meshes[mi]
	if len(m.BasePositions) != len(m.Vertices) || len(m.Layers) == 0 {
		return
	}
	for i := range m.Vertices {
		m.Vertices[i].Pos = m.BasePositions[i]
	}
	for _, layer := range m.Layers {
		if !layer.Enabled || layer.Intensity == 0 || len(layer.Deltas) != len(m.Vertices) {
			continue
		}
		w := layer.Intensity
		for i := range m.Vertices {
			m.Vertices[i].Pos[0] += layer.Deltas[i][0] * w
			m.Vertices[i].Pos[1] += layer.Deltas[i][1] * w
			m.Vertices[i].Pos[2] += layer.Deltas[i][2] * w
		}
	}
	recomputeSmoothNormals(m)
}

func polygonIndices(faceCount, vertexCount int, corner func(face, slot int) uint32) []uint32 {
	indices := make([]uint32, 0, faceCount*6)
	for face := range faceCount {
		first, second := corner(face, 0), corner(face, 1)
		third, fourth := corner(face, 2), corner(face, 3)
		if int(first) >= vertexCount || int(second) >= vertexCount || int(third) >= vertexCount {
			return nil
		}
		indices = append(indices, first, second, third)
		if fourth != third && fourth != math.MaxUint32 {
			if int(fourth) >= vertexCount {
				return nil
			}
			indices = append(indices, first, third, fourth)
		}
	}
	return indices
}

func ensureNormals(m *Mesh) {
	if len(m.Vertices) == 0 {
		return
	}
	hasAny := false
	for _, v := range m.Vertices {
		if v.Normal[0]*v.Normal[0]+v.Normal[1]*v.Normal[1]+v.Normal[2]*v.Normal[2] > 1e-6 {
			hasAny = true
			break
		}
	}
	if !hasAny {
		recomputeSmoothNormals(m)
	}
}

func recomputeSmoothNormals(m *Mesh) {
	for i := range m.Vertices {
		m.Vertices[i].Normal = [3]float32{0, 0, 0}
	}
	for i := 0; i+2 < len(m.Indices); i += 3 {
		i0, i1, i2 := m.Indices[i], m.Indices[i+1], m.Indices[i+2]
		if int(i0) >= len(m.Vertices) || int(i1) >= len(m.Vertices) || int(i2) >= len(m.Vertices) {
			continue
		}
		p0, p1, p2 := m.Vertices[i0].Pos, m.Vertices[i1].Pos, m.Vertices[i2].Pos
		e1 := [3]float32{p1[0] - p0[0], p1[1] - p0[1], p1[2] - p0[2]}
		e2 := [3]float32{p2[0] - p0[0], p2[1] - p0[1], p2[2] - p0[2]}
		nx := e1[1]*e2[2] - e1[2]*e2[1]
		ny := e1[2]*e2[0] - e1[0]*e2[2]
		nz := e1[0]*e2[1] - e1[1]*e2[0]
		for _, idx := range [3]uint32{i0, i1, i2} {
			m.Vertices[idx].Normal[0] += nx
			m.Vertices[idx].Normal[1] += ny
			m.Vertices[idx].Normal[2] += nz
		}
	}
	normalizeRange := func(start, end int) {
		for i := start; i < end; i++ {
			n := m.Vertices[i].Normal
			l := float32(math.Sqrt(float64(n[0]*n[0] + n[1]*n[1] + n[2]*n[2])))
			if l > 1e-6 {
				inv := 1.0 / l
				m.Vertices[i].Normal = [3]float32{n[0] * inv, n[1] * inv, n[2] * inv}
			} else {
				m.Vertices[i].Normal = [3]float32{0, 1, 0}
			}
		}
	}
	workers := runtime.GOMAXPROCS(0)
	if workers > 1 && len(m.Vertices) >= 131_072 {
		chunk := (len(m.Vertices) + workers - 1) / workers
		var wg sync.WaitGroup
		for w := range workers {
			start := w * chunk
			if start >= len(m.Vertices) {
				break
			}
			end := min(len(m.Vertices), start+chunk)
			wg.Add(1)
			go func(s, e int) {
				defer wg.Done()
				normalizeRange(s, e)
			}(start, end)
		}
		wg.Wait()
		return
	}
	normalizeRange(0, len(m.Vertices))
}

// PolyGroupColor returns a deterministic, perceptually distinct sRGB color for
// a PolyGroup ID (matching ZBrush's bright pastel polygroup visualization).
func PolyGroupColor(id uint32) [4]float32 {
	if id == 0 {
		return [4]float32{0.72, 0.72, 0.72, 1}
	}
	// Golden-ratio hue stepping keeps adjacent IDs visually distinct.
	h := math.Mod(float64(id)*0.618033988749895, 1.0)
	s := 0.52 + 0.18*float64((id*7)%3)/2.0
	l := 0.56 + 0.12*float64((id*13)%3)/2.0
	r, g, b := hslToRGB(h, s, l)
	return [4]float32{float32(r), float32(g), float32(b), 1}
}

func hslToRGB(h, s, l float64) (r, g, b float64) {
	if s == 0 {
		return l, l, l
	}
	var q float64
	if l < 0.5 {
		q = l * (1 + s)
	} else {
		q = l + s - l*s
	}
	p := 2*l - q
	hue := func(t float64) float64 {
		for t < 0 {
			t++
		}
		for t > 1 {
			t--
		}
		switch {
		case t < 1.0/6.0:
			return p + (q-p)*6*t
		case t < 0.5:
			return q
		case t < 2.0/3.0:
			return p + (q-p)*(2.0/3.0-t)*6
		default:
			return p
		}
	}
	return hue(h + 1.0/3.0), hue(h), hue(h - 1.0/3.0)
}

// MakePreviewSphere builds a smooth UV-mapped sphere mesh used to preview
// standalone materials (.zmt MatCap, .spsm Smart Material, Cinema 4D material
// spheres) in real-time 3D.
func MakePreviewSphere(name string, stacks, slicesCount int, radius float32, matIdx int) Mesh {
	if stacks < 8 {
		stacks = 24
	}
	if slicesCount < 12 {
		slicesCount = 36
	}
	verts := make([]Vertex, 0, (stacks+1)*(slicesCount+1))
	for i := 0; i <= stacks; i++ {
		v := float32(i) / float32(stacks)
		phi := float64(v) * math.Pi
		sinP, cosP := math.Sin(phi), math.Cos(phi)
		for j := 0; j <= slicesCount; j++ {
			u := float32(j) / float32(slicesCount)
			theta := float64(u) * 2 * math.Pi
			nx := float32(sinP * math.Cos(theta))
			ny := float32(cosP)
			nz := float32(sinP * math.Sin(theta))
			verts = append(verts, Vertex{
				Pos:        [3]float32{nx * radius, ny * radius, nz * radius},
				Normal:     [3]float32{nx, ny, nz},
				UV:         [2]float32{u, 1 - v},
				Color:      [4]float32{1, 1, 1, 1},
				GroupColor: [4]float32{0.78, 0.78, 0.78, 1},
			})
		}
	}
	stride := uint32(slicesCount + 1)
	indices := make([]uint32, 0, stacks*slicesCount*6)
	for i := 0; i < stacks; i++ {
		for j := 0; j < slicesCount; j++ {
			a := uint32(i)*stride + uint32(j)
			b := a + stride
			indices = append(indices, a, b, a+1, a+1, b, b+1)
		}
	}
	return Mesh{
		Name:          name,
		Group:         name,
		Visible:       true,
		MaterialIndex: matIdx,
		Vertices:      verts,
		Indices:       indices,
	}
}
