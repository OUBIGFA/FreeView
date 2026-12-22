package scene3d

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"sync"
	"unsafe"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// maxBatchVertices caps a single merged GPU vertex buffer (~224 MiB) so
	// large scenes never exceed D3D11 single-resource limits or uint32 indices.
	maxBatchVertices = 3_500_000
	// interactiveTriangleBudget caps triangles drawn during active camera drag
	// or zoom across all native 3D formats; full geometry renders on settle.
	interactiveTriangleBudget = 600_000
)

var hostLittleEndian = func() bool {
	var probe uint16 = 1
	return *(*byte)(unsafe.Pointer(&probe)) == 1
}()

// Studio 3D WGSL shader supporting:
// - Cook-Torrance PBR with studio 3-point + hemisphere IBL lighting
// - BaseColor / Normal / Roughness / Metallic / Height / AO / Emissive texture sampling
// - ZBrush Polypaint (vertex color), PolyGroups, and spherical MatCap lookup
// - Substance Painter channel solo modes (Albedo / Normal / Roughness / Metallic / Height / AO / Emissive)
// - Wireframe / silhouette edge emphasis
const studio3DWGSL = `
struct Uniforms {
	viewProj: mat4x4<f32>,
	viewMat: mat4x4<f32>,
	eyePos: vec4<f32>,
	baseColor: vec4<f32>,
	// params0: x=metallic, y=roughness, z=shadingMode, w=texFlags
	params0: vec4<f32>,
	// params1: x=hasPolypaint, y=hasNormalTex, z=hasRoughTex, w=hasMetalTex
	params1: vec4<f32>,
	// params2: x=hasHeightTex, y=hasAOTex, z=hasEmissiveTex, w=exposure
	params2: vec4<f32>,
	emissiveColor: vec4<f32>,
}

@group(0) @binding(0) var<uniform> u: Uniforms;
@group(0) @binding(1) var samp: sampler;
@group(0) @binding(2) var texBase: texture_2d<f32>;
@group(0) @binding(3) var texNormal: texture_2d<f32>;
@group(0) @binding(4) var texORM: texture_2d<f32>;
@group(0) @binding(5) var texMatCap: texture_2d<f32>;
@group(0) @binding(6) var texHeightEmissive: texture_2d<f32>;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
	@location(4) groupColor: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clipPos: vec4<f32>,
	@location(0) worldPos: vec3<f32>,
	@location(1) worldNormal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
	@location(4) groupColor: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clipPos = u.viewProj * vec4<f32>(in.pos, 1.0);
	out.worldPos = in.pos;
	out.worldNormal = in.normal;
	out.uv = in.uv;
	out.color = in.color;
	out.groupColor = in.groupColor;
	return out;
}

fn srgbToLinear(c: vec3<f32>) -> vec3<f32> {
	return pow(max(c, vec3<f32>(0.0, 0.0, 0.0)), vec3<f32>(2.2, 2.2, 2.2));
}

fn linearToSrgb(c: vec3<f32>) -> vec3<f32> {
	let mapped = c / (c + vec3<f32>(1.0, 1.0, 1.0));
	return pow(clamp(mapped, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0)), vec3<f32>(1.0 / 2.2, 1.0 / 2.2, 1.0 / 2.2));
}

fn evalLight(N: vec3<f32>, V: vec3<f32>, L: vec3<f32>, radiance: vec3<f32>, albedo: vec3<f32>, metallic: f32, roughness: f32) -> vec3<f32> {
	let NdotL = max(dot(N, L), 0.0);
	let NdotV = max(dot(N, V), 0.001);
	let H = normalize(V + L);
	let NdotH = max(dot(N, H), 0.0);
	let VdotH = max(dot(V, H), 0.0);

	let a = max(roughness * roughness, 0.04);
	let a2 = a * a;
	let denom = NdotH * NdotH * (a2 - 1.0) + 1.0;
	let D = a2 / max(3.14159265 * denom * denom, 0.0001);

	let k = (roughness + 1.0) * (roughness + 1.0) * 0.125;
	let Gv = NdotV / (NdotV * (1.0 - k) + k);
	let Gl = NdotL / (NdotL * (1.0 - k) + k);
	let G = Gv * Gl;

	let F0 = mix(vec3<f32>(0.04, 0.04, 0.04), albedo, metallic);
	let F = F0 + (vec3<f32>(1.0, 1.0, 1.0) - F0) * pow(1.0 - VdotH, 5.0);

	let spec = (D * G * F) / max(4.0 * NdotV * NdotL, 0.001);
	let kD = (vec3<f32>(1.0, 1.0, 1.0) - F) * (1.0 - metallic);
	let diff = kD * albedo / 3.14159265;
	return (diff + spec) * radiance * NdotL;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	let mode = i32(u.params0.z + 0.5);
	let uv = fract(in.uv);
	let texBaseSample = textureSample(texBase, samp, uv);
	let texNormSample = textureSample(texNormal, samp, uv);
	let texORMSample = textureSample(texORM, samp, uv);
	let texHESample = textureSample(texHeightEmissive, samp, uv);

	var N = normalize(in.worldNormal);
	let V = normalize(u.eyePos.xyz - in.worldPos);
	if (dot(N, V) < 0.0) {
		N = -N;
	}

	// Perturb normal slightly when a normal map is bound.
	if (u.params1.y > 0.5) {
		let tn = texNormSample.xyz * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
		var upVec = vec3<f32>(0.0, 1.0, 0.0);
		if (abs(N.y) > 0.96) {
			upVec = vec3<f32>(1.0, 0.0, 0.0);
		}
		let T = normalize(cross(upVec, N));
		let B = cross(N, T);
		N = normalize(T * tn.x + B * tn.y + N * max(tn.z, 0.1));
	}

	var baseSrgb = u.baseColor.rgb;
	if (u.params0.w > 0.5) {
		baseSrgb = texBaseSample.rgb;
	} else if (u.params1.x > 0.5) {
		baseSrgb = in.color.rgb;
	}
	let albedo = srgbToLinear(baseSrgb);

	var ao = 1.0;
	if (u.params2.y > 0.5) {
		ao = texORMSample.r;
	}
	var roughness = u.params0.y;
	if (u.params1.z > 0.5) {
		roughness = texORMSample.g;
	}
	roughness = clamp(roughness, 0.05, 1.0);

	var metallic = u.params0.x;
	if (u.params1.w > 0.5) {
		metallic = texORMSample.b;
	}
	metallic = clamp(metallic, 0.0, 1.0);

	let heightVal = texHESample.a;
	var emissive = u.emissiveColor.rgb;
	if (u.params2.z > 0.5) {
		emissive = srgbToLinear(texHESample.rgb);
	}

	// Channel solo modes for Substance Painter / PBR inspection.
	if (mode == 5) {
		return vec4<f32>(baseSrgb, 1.0);
	}
	if (mode == 6) {
		return vec4<f32>(N * 0.5 + vec3<f32>(0.5, 0.5, 0.5), 1.0);
	}
	if (mode == 7) {
		return vec4<f32>(roughness, roughness, roughness, 1.0);
	}
	if (mode == 8) {
		return vec4<f32>(metallic, metallic, metallic, 1.0);
	}
	if (mode == 9) {
		return vec4<f32>(heightVal, heightVal, heightVal, 1.0);
	}
	if (mode == 10) {
		return vec4<f32>(ao, ao, ao, 1.0);
	}
	if (mode == 11) {
		return vec4<f32>(linearToSrgb(emissive), 1.0);
	}

	// MatCap shading (ZBrush .ztl/.zpr/.zmt)
	if (mode == 1) {
		let vn = normalize((u.viewMat * vec4<f32>(N, 0.0)).xyz);
		let mcUV = vec2<f32>(vn.x * 0.49 + 0.5, 0.5 - vn.y * 0.49);
		let mc = textureSample(texMatCap, samp, mcUV).rgb;
		var tint = vec3<f32>(1.0, 1.0, 1.0);
		if (u.params1.x > 0.5) {
			tint = mix(vec3<f32>(1.0, 1.0, 1.0), in.color.rgb, 0.85);
		}
		return vec4<f32>(mc * tint, 1.0);
	}

	// PolyGroups shading (ZBrush)
	var effAlbedo = albedo;
	var effRoughness = roughness;
	var effMetallic = metallic;
	var effEmissive = emissive;
	if (mode == 3) {
		effAlbedo = srgbToLinear(in.groupColor.rgb);
	} else if (mode == 2) {
		effAlbedo = srgbToLinear(in.color.rgb);
	} else if (mode == 12) {
		effAlbedo = srgbToLinear(vec3<f32>(0.85, 0.85, 0.85));
		effRoughness = 0.72;
		effMetallic = 0.0;
		effEmissive = vec3<f32>(0.0, 0.0, 0.0);
	}

	// Studio 3-point + hemisphere ambient lighting
	let keyL = normalize(vec3<f32>(0.65, 0.82, 0.55));
	let fillL = normalize(vec3<f32>(-0.75, 0.35, 0.45));
	let rimL = normalize(vec3<f32>(0.10, 0.55, -0.82));

	var color = evalLight(N, V, keyL, vec3<f32>(2.6, 2.55, 2.45), effAlbedo, effMetallic, effRoughness);
	color = color + evalLight(N, V, fillL, vec3<f32>(0.95, 1.02, 1.15), effAlbedo, effMetallic, effRoughness);
	color = color + evalLight(N, V, rimL, vec3<f32>(1.1, 1.1, 1.18), effAlbedo, effMetallic, effRoughness);

	let hemi = N.y * 0.5 + 0.5;
	let sky = mix(vec3<f32>(0.10, 0.10, 0.11), vec3<f32>(0.30, 0.32, 0.35), hemi);
	let amb = sky * effAlbedo * (1.0 - effMetallic * 0.6) * ao;
	let reflSpec = sky * mix(vec3<f32>(0.04, 0.04, 0.04), effAlbedo, effMetallic) * (1.0 - effRoughness * 0.7) * ao;
	color = color + amb + reflSpec + effEmissive;

	if (mode == 4) {
		let fresnel = pow(1.0 - max(dot(N, V), 0.0), 2.5);
		color = mix(color * 0.65, vec3<f32>(0.92, 0.92, 0.92), fresnel * 0.8);
	}

	return vec4<f32>(linearToSrgb(color * u.params2.w), 1.0);
}
`

var (
	studioShaderOnce sync.Once
	studioShaderMod  *gpu.ShaderModule
	studioShaderErr  error
)

func compileStudioShader() (*gpu.ShaderModule, error) {
	studioShaderOnce.Do(func() {
		studioShaderMod, studioShaderErr = gpu.CompileWGSL(studio3DWGSL)
	})
	return studioShaderMod, studioShaderErr
}

// Renderer manages GPU resources and frame submission for one Scene on a
// gpu.Device (hardware D3D11 gpu.View or headless gpu.SoftwareRenderer).
type Renderer struct {
	dev          *gpu.Device
	scope        *core.Scope
	layout       *gpu.BindGroupLayout
	pipe         *gpu.Pipeline
	wirePipe     *gpu.Pipeline
	sampler      *gpu.Sampler
	defaultWhite *gpu.Texture
	defaultNorm  *gpu.Texture
	defaultORM   *gpu.Texture
	defaultHE    *gpu.Texture
	matCapTex    *gpu.Texture
	batches      []gpuBatch
	uniformBuf   *gpu.Buffer
	scene        *Scene
}

type batchPart struct {
	meshIndex  int
	group      string
	firstIndex uint32
	indexCount uint32
	lodFirst   uint32
	lodCount   uint32
}

type gpuBatch struct {
	deformableMesh int // >= 0 when dedicated to one Sculpt-Layer mesh
	vbuf           *gpu.Buffer
	ibuf           *gpu.Buffer
	lodIbuf        *gpu.Buffer // optional decimated index buffer for smooth orbit/zoom
	ubuf           *gpu.Buffer
	bindGroup      *gpu.BindGroup
	parts          []batchPart
	totalIndices   uint32
	totalLod       uint32
	baseColor      [4]float32
	metallic       float32
	roughness      float32
	emissive       [3]float32
	hasPaint       bool
	gpuTextures
}

type gpuTextures struct {
	hasBase   bool
	hasNorm   bool
	hasRough  bool
	hasMetal  bool
	hasHeight bool
	hasAO     bool
	hasEmiss  bool
	texBase   *gpu.Texture
	texNorm   *gpu.Texture
	texORM    *gpu.Texture
	texHE     *gpu.Texture
}

// NewRenderer creates a 3D renderer bound to dev and uploads scene geometry
// and textures. All GPU handles are scoped to cx (may be nil for SoftwareRenderer).
func NewRenderer(cx *core.Scope, dev *gpu.Device, scene *Scene) (*Renderer, error) {
	mod, err := compileStudioShader()
	if err != nil {
		return nil, err
	}
	layout, err := dev.CreateBindGroupLayout(cx, []gpu.BindGroupLayoutEntry{
		{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
		{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
	})
	if err != nil {
		return nil, err
	}
	vlayout := []gpu.VertexBufferLayout{{
		Stride:   64,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: 0, Location: 0},
			{Format: gpu.VertexFloat32x3, Offset: 12, Location: 1},
			{Format: gpu.VertexFloat32x2, Offset: 24, Location: 2},
			{Format: gpu.VertexFloat32x4, Offset: 32, Location: 3},
			{Format: gpu.VertexFloat32x4, Offset: 48, Location: 4},
		},
	}}
	depthFmt := gpu.FormatDepth24Plus
	pipe, err := dev.CreatePipeline(cx, gpu.PipelineDesc{
		Label:         "freeview-3d-solid",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       []*gpu.BindGroupLayout{layout},
		VertexBuffers: vlayout,
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		DepthStencil:  &gpu.DepthStencilState{Format: depthFmt, DepthWrite: true, DepthCompare: gpu.CompareLessEqual},
		Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat()}},
	})
	if err != nil {
		return nil, err
	}
	wirePipe, err := dev.CreatePipeline(cx, gpu.PipelineDesc{
		Label:         "freeview-3d-wire",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       []*gpu.BindGroupLayout{layout},
		VertexBuffers: vlayout,
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyLineList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		DepthStencil:  &gpu.DepthStencilState{Format: depthFmt, DepthWrite: true, DepthCompare: gpu.CompareLessEqual},
		Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat()}},
	})
	if err != nil {
		return nil, err
	}
	samp, err := dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:     "freeview-3d-linear",
		MinFilter: gpu.FilterLinear,
		MagFilter: gpu.FilterLinear,
		AddressU:  gpu.AddressRepeat,
		AddressV:  gpu.AddressRepeat,
		AddressW:  gpu.AddressClampToEdge,
	})
	if err != nil {
		return nil, err
	}
	r := &Renderer{
		dev:      dev,
		scope:    cx,
		layout:   layout,
		pipe:     pipe,
		wirePipe: wirePipe,
		sampler:  samp,
		scene:    scene,
	}
	if r.defaultWhite, err = uploadSolidTex(cx, dev, color.RGBA{255, 255, 255, 255}); err != nil {
		return nil, err
	}
	if r.defaultNorm, err = uploadSolidTex(cx, dev, color.RGBA{128, 128, 255, 255}); err != nil {
		return nil, err
	}
	if r.defaultORM, err = uploadSolidTex(cx, dev, color.RGBA{255, 140, 0, 255}); err != nil {
		return nil, err
	}
	if r.defaultHE, err = uploadSolidTex(cx, dev, color.RGBA{0, 0, 0, 128}); err != nil {
		return nil, err
	}
	mcImg := scene.MatCap
	if mcImg == nil {
		mcImg = DefaultClayMatCap()
	}
	if r.matCapTex, err = uploadImageTex(cx, dev, mcImg); err != nil {
		return nil, err
	}
	if err := r.uploadScene(scene); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Renderer) uploadScene(scene *Scene) error {
	textures := make(map[*TextureTile]gpuTextures)

	totalSceneTris := 0
	for i := range scene.Meshes {
		m := &scene.Meshes[i]
		if len(m.Vertices) == 0 || len(m.Indices) < 3 {
			continue
		}
		totalSceneTris += len(m.Indices) / 3
	}
	buildLOD := totalSceneTris > interactiveTriangleBudget
	lodRatio := 1.0
	if buildLOD {
		lodRatio = float64(interactiveTriangleBudget) / float64(totalSceneTris)
	}

	type batchKey struct {
		matIdx   int
		udim     int
		hasPaint bool
	}
	type batchGroup struct {
		key           batchKey
		meshIndices   []int
		deformableIdx int // >= 0 for a single deformable mesh
	}
	groupIndex := make(map[batchKey]int)
	var groups []batchGroup
	for i := range scene.Meshes {
		m := &scene.Meshes[i]
		if len(m.Vertices) == 0 || len(m.Indices) < 3 {
			continue
		}
		key := batchKey{matIdx: m.MaterialIndex, udim: m.UDIM, hasPaint: m.HasPolypaint}
		if len(m.Layers) > 0 {
			groups = append(groups, batchGroup{key: key, meshIndices: []int{i}, deformableIdx: i})
			continue
		}
		if gi, ok := groupIndex[key]; ok {
			groups[gi].meshIndices = append(groups[gi].meshIndices, i)
		} else {
			groupIndex[key] = len(groups)
			groups = append(groups, batchGroup{key: key, meshIndices: []int{i}, deformableIdx: -1})
		}
	}

	resolveMaterial := func(key batchKey) (baseColor [4]float32, metallic, roughness float32, emissive [3]float32, gpuTex gpuTextures) {
		baseColor = [4]float32{0.76, 0.76, 0.76, 1}
		metallic = 0.05
		roughness = 0.48
		gpuTex = gpuTextures{
			texBase: r.defaultWhite,
			texNorm: r.defaultNorm,
			texORM:  r.defaultORM,
			texHE:   r.defaultHE,
		}
		if key.matIdx < 0 || key.matIdx >= len(scene.Materials) {
			return
		}
		mat := scene.Materials[key.matIdx]
		if mat.BaseColor[3] > 0 {
			baseColor = mat.BaseColor
		}
		metallic = mat.Metallic
		roughness = mat.Roughness
		emissive = mat.Emissive
		tile := pickTile(mat.Tiles, key.udim)
		if uploaded, ok := textures[tile]; ok {
			gpuTex = uploaded
			return
		}
		if tile == nil {
			return
		}
		if tile.BaseColor != nil {
			if tex, err := uploadImageTex(r.scope, r.dev, tile.BaseColor); err == nil {
				gpuTex.texBase, gpuTex.hasBase = tex, true
			}
		}
		if tile.Normal != nil {
			if tex, err := uploadImageTex(r.scope, r.dev, tile.Normal); err == nil {
				gpuTex.texNorm, gpuTex.hasNorm = tex, true
			}
		}
		if tile.AO != nil || tile.Roughness != nil || tile.Metallic != nil {
			orm := packORMImage(tile.AO, tile.Roughness, tile.Metallic)
			if tex, err := uploadImageTex(r.scope, r.dev, orm); err == nil {
				gpuTex.texORM = tex
				gpuTex.hasAO = tile.AO != nil
				gpuTex.hasRough = tile.Roughness != nil
				gpuTex.hasMetal = tile.Metallic != nil
			}
		}
		if tile.Height != nil || tile.Emissive != nil {
			he := packHeightEmissiveImage(tile.Emissive, tile.Height)
			if tex, err := uploadImageTex(r.scope, r.dev, he); err == nil {
				gpuTex.texHE = tex
				gpuTex.hasHeight = tile.Height != nil
				gpuTex.hasEmiss = tile.Emissive != nil
			}
		}
		textures[tile] = gpuTex
		return
	}

	uploadChunk := func(key batchKey, deformableIdx int, indices []int) error {
		totalVerts := 0
		totalIdx := 0
		for _, mi := range indices {
			m := &scene.Meshes[mi]
			totalVerts += len(m.Vertices)
			totalIdx += (len(m.Indices) / 3) * 3
		}
		if totalVerts == 0 || totalIdx < 3 {
			return nil
		}

		var vbBytes []byte
		var ibBytes []byte
		var batchIndices []uint32
		parts := make([]batchPart, 0, len(indices))

		if len(indices) == 1 {
			m := &scene.Meshes[indices[0]]
			usableIdx := (len(m.Indices) / 3) * 3
			vbBytes = verticesAsBytes(m.Vertices)
			batchIndices = m.Indices[:usableIdx]
			ibBytes = uint32sAsBytes(batchIndices)
			parts = append(parts, batchPart{
				meshIndex:  indices[0],
				group:      m.Group,
				firstIndex: 0,
				indexCount: uint32(usableIdx),
			})
		} else {
			mergedVerts := make([]Vertex, totalVerts)
			batchIndices = make([]uint32, totalIdx)
			vOff := 0
			iOff := 0
			for _, mi := range indices {
				m := &scene.Meshes[mi]
				usableIdx := (len(m.Indices) / 3) * 3
				if usableIdx < 3 {
					continue
				}
				copy(mergedVerts[vOff:], m.Vertices)
				baseV := uint32(vOff)
				dst := batchIndices[iOff : iOff+usableIdx]
				src := m.Indices[:usableIdx]
				for k, idx := range src {
					dst[k] = idx + baseV
				}
				parts = append(parts, batchPart{
					meshIndex:  mi,
					group:      m.Group,
					firstIndex: uint32(iOff),
					indexCount: uint32(usableIdx),
				})
				vOff += len(m.Vertices)
				iOff += usableIdx
			}
			vbBytes = verticesAsBytes(mergedVerts[:vOff])
			batchIndices = batchIndices[:iOff]
			ibBytes = uint32sAsBytes(batchIndices)
		}

		vbuf, err := r.dev.CreateBuffer(r.scope, gpu.BufferDesc{
			Label: "mesh-vb",
			Size:  uint64(len(vbBytes)),
			Usage: gpu.UsageVertex | gpu.UsageCopyDst,
			Data:  vbBytes,
		})
		if err != nil {
			return err
		}
		ibuf, err := r.dev.CreateBuffer(r.scope, gpu.BufferDesc{
			Label: "mesh-ib",
			Size:  uint64(len(ibBytes)),
			Usage: gpu.UsageIndex | gpu.UsageCopyDst,
			Data:  ibBytes,
		})
		if err != nil {
			return err
		}

		var lodIbuf *gpu.Buffer
		var totalLod uint32
		if buildLOD {
			lodIndices := buildBatchLODIndices(batchIndices, parts, lodRatio)
			if len(lodIndices) >= 3 && len(lodIndices) < len(batchIndices) {
				lodBytes := uint32sAsBytes(lodIndices)
				lodIbuf, err = r.dev.CreateBuffer(r.scope, gpu.BufferDesc{
					Label: "mesh-lod-ib",
					Size:  uint64(len(lodBytes)),
					Usage: gpu.UsageIndex | gpu.UsageCopyDst,
					Data:  lodBytes,
				})
				if err != nil {
					return err
				}
				totalLod = uint32(len(lodIndices))
			}
		}

		ubuf, err := r.dev.CreateBuffer(r.scope, gpu.BufferDesc{
			Label: "mesh-ub",
			Size:  256,
			Usage: gpu.UsageUniform | gpu.UsageCopyDst,
		})
		if err != nil {
			return err
		}

		baseColor, metallic, roughness, emissive, gpuTex := resolveMaterial(key)
		batch := gpuBatch{
			deformableMesh: deformableIdx,
			vbuf:           vbuf,
			ibuf:           ibuf,
			lodIbuf:        lodIbuf,
			ubuf:           ubuf,
			parts:          parts,
			totalIndices:   uint32(len(batchIndices)),
			totalLod:       totalLod,
			baseColor:      baseColor,
			metallic:       metallic,
			roughness:      roughness,
			emissive:       emissive,
			hasPaint:       key.hasPaint,
			gpuTextures:    gpuTex,
		}
		bg, err := r.dev.CreateBindGroup(r.scope, r.layout, []gpu.BindGroupEntry{
			{Binding: 0, Buffer: batch.ubuf, Size: 256},
			{Binding: 1, Sampler: r.sampler},
			{Binding: 2, Texture: batch.texBase},
			{Binding: 3, Texture: batch.texNorm},
			{Binding: 4, Texture: batch.texORM},
			{Binding: 5, Texture: r.matCapTex},
			{Binding: 6, Texture: batch.texHE},
		})
		if err != nil {
			return err
		}
		batch.bindGroup = bg
		r.batches = append(r.batches, batch)
		return nil
	}

	for _, grp := range groups {
		if grp.deformableIdx >= 0 {
			if err := uploadChunk(grp.key, grp.deformableIdx, grp.meshIndices); err != nil {
				return err
			}
			continue
		}
		chunkStart := 0
		chunkVerts := 0
		for idx, mi := range grp.meshIndices {
			vc := len(scene.Meshes[mi].Vertices)
			if idx > chunkStart && chunkVerts+vc > maxBatchVertices {
				if err := uploadChunk(grp.key, -1, grp.meshIndices[chunkStart:idx]); err != nil {
					return err
				}
				chunkStart = idx
				chunkVerts = 0
			}
			chunkVerts += vc
		}
		if chunkStart < len(grp.meshIndices) {
			if err := uploadChunk(grp.key, -1, grp.meshIndices[chunkStart:]); err != nil {
				return err
			}
		}
	}
	return nil
}

// buildBatchLODIndices builds a proportional, uniformly-sampled triangle index
// buffer for interactive camera orbit/zoom without duplicating vertex buffers.
func buildBatchLODIndices(src []uint32, parts []batchPart, ratio float64) []uint32 {
	est := int(float64(len(src))*ratio) + len(parts)*3
	if est < 3 {
		est = 3
	}
	out := make([]uint32, 0, min(est, len(src)))
	for pi := range parts {
		part := &parts[pi]
		tris := int(part.indexCount / 3)
		if tris <= 0 {
			continue
		}
		target := max(1, int(math.Round(float64(tris)*ratio)))
		if target > tris {
			target = tris
		}
		part.lodFirst = uint32(len(out))
		part.lodCount = uint32(target * 3)
		base := int(part.firstIndex)
		if target == tris {
			out = append(out, src[base:base+tris*3]...)
			continue
		}
		for k := range target {
			tri := (k * tris) / target
			off := base + tri*3
			out = append(out, src[off], src[off+1], src[off+2])
		}
	}
	return out
}

// HasInteractiveLOD reports whether this renderer built decimated LOD index
// buffers for smooth interactive camera movement.
func (r *Renderer) HasInteractiveLOD() bool {
	if r == nil {
		return false
	}
	for i := range r.batches {
		if r.batches[i].lodIbuf != nil {
			return true
		}
	}
	return false
}

// UpdateMeshVertices re-uploads deformed vertex positions/normals (e.g. after a
// ZBrush Sculpt Layer slider changes).
func (r *Renderer) UpdateMeshVertices(meshIdx int) {
	if r == nil || r.scene == nil {
		return
	}
	for i := range r.batches {
		if r.batches[i].deformableMesh == meshIdx {
			data := verticesAsBytes(r.scene.Meshes[meshIdx].Vertices)
			r.dev.WriteBuffer(r.batches[i].vbuf, 0, data)
		}
	}
}

// Render submits one 3D frame onto the device's swapchain using camera, shading
// mode, and optional texture-set visibility filter.
func (r *Renderer) Render(cam OrbitCamera, shading ShadingMode, hiddenGroups map[string]bool) {
	r.RenderWithQuality(cam, shading, hiddenGroups, false)
}

// RenderWithQuality renders a frame; when interactive is true and the scene
// exceeded interactiveTriangleBudget, decimated LOD index buffers are drawn to
// keep orbit/zoom responsive before snapping back to full resolution on settle.
func (r *Renderer) RenderWithQuality(cam OrbitCamera, shading ShadingMode, hiddenGroups map[string]bool, interactive bool) {
	if r == nil || r.dev == nil {
		return
	}
	w, h := r.dev.SurfaceSize()
	if w <= 0 || h <= 0 {
		return
	}
	view, _, vp := cam.Matrices(float32(w) / float32(h))
	eye := cam.Eye()

	// Write per-batch uniforms into a zero-allocation stack buffer before the pass.
	var ub [256]byte
	for i := range r.batches {
		batch := &r.batches[i]
		writeUniforms(&ub, vp, view, eye, batch, shading)
		r.dev.WriteBuffer(batch.ubuf, 0, ub[:])
	}

	enc := r.dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label: "freeview-3d-main",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x181818), // matches FreeView lightbox canvas
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	})
	pass.SetPipeline(r.pipe)
	hasHidden := len(hiddenGroups) > 0
	for i := range r.batches {
		batch := &r.batches[i]
		useLOD := interactive && batch.lodIbuf != nil
		ibuf := batch.ibuf
		totalCount := batch.totalIndices
		if useLOD {
			ibuf = batch.lodIbuf
			totalCount = batch.totalLod
		}
		if totalCount < 3 {
			continue
		}
		if !hasHidden && r.allPartsVisible(batch) {
			pass.SetBindGroup(0, batch.bindGroup)
			pass.SetVertexBuffer(0, batch.vbuf, 0)
			pass.SetIndexBuffer(ibuf, gpu.IndexUint32, 0)
			pass.DrawIndexed(totalCount, 0, 0)
			continue
		}
		bound := false
		var runStart, runCount uint32
		flush := func() {
			if runCount == 0 {
				return
			}
			if !bound {
				pass.SetBindGroup(0, batch.bindGroup)
				pass.SetVertexBuffer(0, batch.vbuf, 0)
				pass.SetIndexBuffer(ibuf, gpu.IndexUint32, 0)
				bound = true
			}
			pass.DrawIndexed(runCount, runStart, 0)
			runCount = 0
		}
		for pi := range batch.parts {
			part := &batch.parts[pi]
			m := &r.scene.Meshes[part.meshIndex]
			if !m.Visible || (part.group != "" && hiddenGroups[part.group]) {
				flush()
				continue
			}
			first, count := part.firstIndex, part.indexCount
			if useLOD {
				first, count = part.lodFirst, part.lodCount
			}
			if count == 0 {
				continue
			}
			if runCount == 0 {
				runStart = first
				runCount = count
			} else if runStart+runCount == first {
				runCount += count
			} else {
				flush()
				runStart = first
				runCount = count
			}
		}
		flush()
	}
	pass.End()
	r.dev.Submit(enc.Finish())
}

func (r *Renderer) allPartsVisible(batch *gpuBatch) bool {
	for pi := range batch.parts {
		if !r.scene.Meshes[batch.parts[pi].meshIndex].Visible {
			return false
		}
	}
	return true
}

// RenderOffscreen renders a Scene into an RGBA image via nsgo/gpu's software
// renderer (used for thumbnails, material sphere gallery cards, and tests).
func RenderOffscreen(scene *Scene, width, height int, shading ShadingMode) (*image.RGBA, error) {
	var cam OrbitCamera
	if scene != nil {
		cam.FrameBounds(scene.BoundsMin, scene.BoundsMax)
	}
	return RenderSceneOffscreen(scene, width, height, cam, shading, nil)
}

// RenderSceneOffscreen renders a Scene from an explicit camera, shading mode,
// and optional group visibility map into an RGBA image via nsgo/gpu's software
// renderer.
func RenderSceneOffscreen(scene *Scene, width, height int, cam OrbitCamera, shading ShadingMode, hiddenGroups map[string]bool) (*image.RGBA, error) {
	if width <= 0 {
		width = 256
	}
	if height <= 0 {
		height = 256
	}
	sw := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer sw.Close()
	r, err := NewRenderer(nil, sw.Device(), scene)
	if err != nil {
		return nil, err
	}
	r.RenderWithQuality(cam, shading, hiddenGroups, true)
	if err := sw.LastError(); err != nil {
		return nil, err
	}
	return sw.Image(), nil
}

// DefaultClayMatCap generates a smooth ZBrush-style warm red-wax / studio clay
// spherical MatCap texture (128x128) used when a file does not embed its own.
func DefaultClayMatCap() *image.RGBA {
	const sz = 128
	img := image.NewRGBA(image.Rect(0, 0, sz, sz))
	l1 := norm3([3]float32{0.45, 0.65, 0.61})
	l2 := norm3([3]float32{-0.6, 0.25, 0.75})
	for y := range sz {
		ny := 1.0 - (float32(y)+0.5)/float32(sz)*2.0
		for x := range sz {
			nx := (float32(x)+0.5)/float32(sz)*2.0 - 1.0
			r2 := nx*nx + ny*ny
			nz := float32(0)
			if r2 < 1 {
				nz = float32(math.Sqrt(float64(1 - r2)))
			}
			n := norm3([3]float32{nx, ny, nz})
			d1 := max(dot3(n, l1), 0)
			d2 := max(dot3(n, l2), 0)
			h1 := norm3([3]float32{l1[0], l1[1], l1[2] + 1})
			spec := float32(math.Pow(float64(max(dot3(n, h1), 0)), 32))
			rim := float32(math.Pow(float64(max(1-n[2], 0)), 3)) * 0.22
			// Neutral sculpted studio clay (keeps FreeView neutral aesthetic while readable)
			base := [3]float32{0.62, 0.56, 0.52}
			cr := base[0]*(0.18+0.78*d1+0.25*d2) + spec*0.35 + rim*0.30
			cg := base[1]*(0.17+0.76*d1+0.25*d2) + spec*0.35 + rim*0.30
			cb := base[2]*(0.17+0.74*d1+0.27*d2) + spec*0.35 + rim*0.32
			img.SetRGBA(x, y, color.RGBA{
				R: clampByte(cr),
				G: clampByte(cg),
				B: clampByte(cb),
				A: 255,
			})
		}
	}
	return img
}

func clampByte(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(v*255 + 0.5)
}

func pickTile(tiles []TextureTile, udim int) *TextureTile {
	if len(tiles) == 0 {
		return nil
	}
	if udim >= 1001 {
		for i := range tiles {
			if tiles[i].UDIM == udim {
				return &tiles[i]
			}
		}
	}
	return &tiles[0]
}

func uploadSolidTex(cx *core.Scope, dev *gpu.Device, c color.RGBA) (*gpu.Texture, error) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetRGBA(x, y, c)
		}
	}
	return uploadImageTex(cx, dev, img)
}

func uploadImageTex(cx *core.Scope, dev *gpu.Device, img *image.RGBA) (*gpu.Texture, error) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	// Cap individual GPU texture side to 2048 so huge 4K/8K UDIM sets stay responsive and within VRAM budget.
	if w > 2048 || h > 2048 {
		img = downscaleBox(img, 2048)
		b = img.Bounds()
		w, h = b.Dx(), b.Dy()
	}
	tex, err := dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     "freeview-3d-tex",
		Dimension: gpu.Dim2D,
		Width:     uint32(w),
		Height:    uint32(h),
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		return nil, err
	}
	dev.WriteTextureRGBA(tex, 0, 0, img)
	return tex, nil
}

func downscaleBox(src *image.RGBA, maxSide int) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	scale := float64(maxSide) / float64(max(sw, sh))
	dw := max(int(math.Round(float64(sw)*scale)), 1)
	dh := max(int(math.Round(float64(sh)*scale)), 1)
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		sy := min(int(float64(y)/scale), sh-1)
		for x := range dw {
			sx := min(int(float64(x)/scale), sw-1)
			so := src.PixOffset(sb.Min.X+sx, sb.Min.Y+sy)
			do := dst.PixOffset(x, y)
			copy(dst.Pix[do:do+4], src.Pix[so:so+4])
		}
	}
	return dst
}

func packORMImage(ao, rough, metal *image.RGBA) *image.RGBA {
	w, h := 2, 2
	for _, im := range []*image.RGBA{ao, rough, metal} {
		if im != nil {
			b := im.Bounds()
			if b.Dx() > w {
				w = b.Dx()
			}
			if b.Dy() > h {
				h = b.Dy()
			}
		}
	}
	if w > 1024 || h > 1024 {
		scale := 1024.0 / float64(max(w, h))
		w = max(int(float64(w)*scale), 1)
		h = max(int(float64(h)*scale), 1)
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	sampleGray := func(im *image.RGBA, x, y int, def uint8) uint8 {
		if im == nil {
			return def
		}
		b := im.Bounds()
		sx := min(x*b.Dx()/w, b.Dx()-1)
		sy := min(y*b.Dy()/h, b.Dy()-1)
		return im.Pix[im.PixOffset(b.Min.X+sx, b.Min.Y+sy)]
	}
	for y := range h {
		for x := range w {
			o := out.PixOffset(x, y)
			out.Pix[o] = sampleGray(ao, x, y, 255)
			out.Pix[o+1] = sampleGray(rough, x, y, 140)
			out.Pix[o+2] = sampleGray(metal, x, y, 0)
			out.Pix[o+3] = 255
		}
	}
	return out
}

func packHeightEmissiveImage(emissive, height *image.RGBA) *image.RGBA {
	w, h := 2, 2
	for _, im := range []*image.RGBA{emissive, height} {
		if im != nil {
			b := im.Bounds()
			if b.Dx() > w {
				w = b.Dx()
			}
			if b.Dy() > h {
				h = b.Dy()
			}
		}
	}
	if w > 1024 || h > 1024 {
		scale := 1024.0 / float64(max(w, h))
		w = max(int(float64(w)*scale), 1)
		h = max(int(float64(h)*scale), 1)
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			o := out.PixOffset(x, y)
			if emissive != nil {
				b := emissive.Bounds()
				sx := min(x*b.Dx()/w, b.Dx()-1)
				sy := min(y*b.Dy()/h, b.Dy()-1)
				so := emissive.PixOffset(b.Min.X+sx, b.Min.Y+sy)
				out.Pix[o] = emissive.Pix[so]
				out.Pix[o+1] = emissive.Pix[so+1]
				out.Pix[o+2] = emissive.Pix[so+2]
			}
			if height != nil {
				b := height.Bounds()
				sx := min(x*b.Dx()/w, b.Dx()-1)
				sy := min(y*b.Dy()/h, b.Dy()-1)
				out.Pix[o+3] = height.Pix[height.PixOffset(b.Min.X+sx, b.Min.Y+sy)]
			} else {
				out.Pix[o+3] = 128
			}
		}
	}
	return out
}

func verticesAsBytes(verts []Vertex) []byte {
	if len(verts) == 0 {
		return nil
	}
	if hostLittleEndian && unsafe.Sizeof(Vertex{}) == 64 {
		return unsafe.Slice((*byte)(unsafe.Pointer(&verts[0])), len(verts)*64)
	}
	return packVertices(verts)
}

func uint32sAsBytes(vals []uint32) []byte {
	if len(vals) == 0 {
		return nil
	}
	if hostLittleEndian && unsafe.Sizeof(uint32(0)) == 4 {
		return unsafe.Slice((*byte)(unsafe.Pointer(&vals[0])), len(vals)*4)
	}
	return packUint32s(vals)
}

func packVertices(verts []Vertex) []byte {
	out := make([]byte, len(verts)*64)
	for i, v := range verts {
		base := i * 64
		putF32(out[base+0:], v.Pos[0])
		putF32(out[base+4:], v.Pos[1])
		putF32(out[base+8:], v.Pos[2])
		putF32(out[base+12:], v.Normal[0])
		putF32(out[base+16:], v.Normal[1])
		putF32(out[base+20:], v.Normal[2])
		putF32(out[base+24:], v.UV[0])
		putF32(out[base+28:], v.UV[1])
		putF32(out[base+32:], v.Color[0])
		putF32(out[base+36:], v.Color[1])
		putF32(out[base+40:], v.Color[2])
		putF32(out[base+44:], v.Color[3])
		putF32(out[base+48:], v.GroupColor[0])
		putF32(out[base+52:], v.GroupColor[1])
		putF32(out[base+56:], v.GroupColor[2])
		putF32(out[base+60:], v.GroupColor[3])
	}
	return out
}

func packUint32s(vals []uint32) []byte {
	out := make([]byte, len(vals)*4)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(out[i*4:], v)
	}
	return out
}

func writeUniforms(out *[256]byte, vp, view [16]float32, eye [3]float32, gm *gpuBatch, shading ShadingMode) {
	off := 0
	for _, f := range vp {
		putF32(out[off:], f)
		off += 4
	}
	for _, f := range view {
		putF32(out[off:], f)
		off += 4
	}
	// eyePos (vec4)
	putF32(out[off+0:], eye[0])
	putF32(out[off+4:], eye[1])
	putF32(out[off+8:], eye[2])
	putF32(out[off+12:], 1)
	off += 16
	// baseColor (vec4)
	for k := range 4 {
		putF32(out[off+k*4:], gm.baseColor[k])
	}
	off += 16
	// params0: metallic, roughness, shadingMode, hasBaseTex
	putF32(out[off+0:], gm.metallic)
	putF32(out[off+4:], gm.roughness)
	putF32(out[off+8:], float32(shading))
	putF32(out[off+12:], b2f(gm.hasBase))
	off += 16
	// params1: hasPolypaint, hasNormalTex, hasRoughTex, hasMetalTex
	putF32(out[off+0:], b2f(gm.hasPaint))
	putF32(out[off+4:], b2f(gm.hasNorm))
	putF32(out[off+8:], b2f(gm.hasRough))
	putF32(out[off+12:], b2f(gm.hasMetal))
	off += 16
	// params2: hasHeightTex, hasAOTex, hasEmissiveTex, exposure
	putF32(out[off+0:], b2f(gm.hasHeight))
	putF32(out[off+4:], b2f(gm.hasAO))
	putF32(out[off+8:], b2f(gm.hasEmiss))
	putF32(out[off+12:], 1.0)
	off += 16
	// emissiveColor (vec4)
	putF32(out[off+0:], gm.emissive[0])
	putF32(out[off+4:], gm.emissive[1])
	putF32(out[off+8:], gm.emissive[2])
	putF32(out[off+12:], 1.0)
}

func putF32(dst []byte, v float32) {
	binary.LittleEndian.PutUint32(dst, math.Float32bits(v))
}

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}
