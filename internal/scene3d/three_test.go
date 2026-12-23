package scene3d

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestThreeManifestAndFormats(t *testing.T) {
	if ThreeComponents.Version == "" || ThreeComponents.Release == "" {
		t.Fatalf("missing Three.js manifest version: %+v", ThreeComponents)
	}
	if len(ThreeComponents.RuntimeFiles) < 40 || len(ThreeComponents.RequiredFiles) < 8 {
		t.Fatalf("unexpected manifest file counts: runtime=%d required=%d",
			len(ThreeComponents.RuntimeFiles), len(ThreeComponents.RequiredFiles))
	}
	if len(ThreeComponents.Addons) < 12 {
		t.Fatalf("expected pinned WebGPU path tracing, OIDN, CAD/BIM, and scientific addons, got %d", len(ThreeComponents.Addons))
	}
	for _, addon := range ThreeComponents.Addons {
		if addon.Name == "" || addon.Archive.URL == "" || addon.Archive.Size <= 0 || len(addon.Archive.SHA256) != 64 {
			t.Errorf("invalid addon manifest entry: %+v", addon)
		}
	}
	for _, name := range []string{
		"hero.glb", "scene.gltf", "char.fbx", "prop.obj",
		"asset.usd", "asset.usdz", "model.dae", "mesh.stl",
		"scan.ply", "part.3mf", "mesh.off", "voxel.vox",
		"part.step", "part.stp", "bracket.iges", "shape.brep", "doc.fcstd", "plan.dxf",
		"building.ifc", "city.gml",
		"scene.splat", "garden.spz", "room.ksplat",
		"cloud.pcd", "scan.xyz", "lidar.las", "lidar.laz", "points.pts", "scan.ptx",
		"cloud.vdb", "mesh.vtk", "surf.vtp", "vol.vti", "grid.vtu",
		"climate.nc", "scan.dcm", "brain.nrrd", "head.nhdr", "ct.mhd", "ct.mha",
	} {
		if !IsThree(name) || KindOf(name) != KindThree || !IsSupported(name) {
			t.Errorf("expected %s to be recognized as Three.js 3D asset", name)
		}
	}
	for _, name := range []string{"photo.png", "image.jpg", "clip.gif", "doc.pdf", "model.blend", "sculpt.ztl", "scene.c4d"} {
		if IsThree(name) {
			t.Errorf("expected %s not to be claimed by Three.js", name)
		}
	}
	// Default display mode must always be Material.
	glbOpts := DefaultThreeOptions("hero.glb")
	if glbOpts.DisplayMode != ThreeDisplayMaterial || glbOpts.UpDirection != "+Y" || !glbOpts.Grid || !glbOpts.Axis || !glbOpts.GroundShadow {
		t.Fatalf("unexpected GLB default options: %+v", glbOpts)
	}
	if glbOpts.ToneMapping != ThreeToneMappingAgX || !glbOpts.AmbientOcclusion || glbOpts.RayTracing || !glbOpts.RayTracingDenoise || glbOpts.EnvBackdrop {
		t.Fatalf("unexpected GLB F3D-inspired render defaults: %+v", glbOpts)
	}
	stlOpts := DefaultThreeOptions("bracket.stl")
	if stlOpts.DisplayMode != ThreeDisplayMaterial || stlOpts.UpDirection != "+Z" {
		t.Fatalf("unexpected STL default options: %+v", stlOpts)
	}
	stepOpts := DefaultThreeOptions("valve.step")
	if stepOpts.DisplayMode != ThreeDisplayMaterial || stepOpts.UpDirection != "+Z" {
		t.Fatalf("unexpected STEP default options: %+v", stepOpts)
	}
	splatOpts := DefaultThreeOptions("garden.splat")
	if splatOpts.UpDirection != "-Y" || splatOpts.Grid || splatOpts.GroundShadow || splatOpts.AmbientOcclusion || splatOpts.ToneMapping != ThreeToneMappingNone {
		t.Fatalf("unexpected SPLAT default options: %+v", splatOpts)
	}
	spzOpts := DefaultThreeOptions("garden.spz")
	if spzOpts.UpDirection != "+Y" || spzOpts.Grid || spzOpts.GroundShadow || spzOpts.ToneMapping != ThreeToneMappingNone {
		t.Fatalf("unexpected SPZ default options: %+v", spzOpts)
	}
	volOpts := DefaultThreeOptions("brain.nrrd")
	if volOpts.GroundShadow || volOpts.AmbientOcclusion {
		t.Fatalf("unexpected NRRD default options: %+v", volOpts)
	}
	for ext, want := range map[string]string{
		"scene.usdz": "OpenUSD",
		"part.step":  "STEP CAD",
		"house.ifc":  "IFC BIM",
		"plan.dxf":   "AutoCAD DXF",
		"room.spz":   "3D Gaussian Splatting",
		"scan.laz":   "LiDAR Point Cloud",
		"smoke.vdb":  "OpenVDB",
		"ct.dcm":     "DICOM",
		"mri.nrrd":   "NRRD",
		"ct.mha":     "MetaIO",
	} {
		if got := ThreeFormatLabel(ext); got != want {
			t.Fatalf("ThreeFormatLabel(%q) = %q, want %q", ext, got, want)
		}
	}
}

func TestThreeAssetStoreServesViewerRuntimeAndModelSafely(t *testing.T) {
	dir := t.TempDir()
	runtimeDir := filepath.Join(dir, "three")
	modelDir := filepath.Join(dir, "models")
	secretFile := filepath.Join(dir, "secret.txt")
	if err := os.MkdirAll(filepath.Join(runtimeDir, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(modelDir, "textures"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeDir, "build", "three.module.js"), []byte("export const REVISION = '188';"), 0o644); err != nil {
		t.Fatal(err)
	}
	modelPath := filepath.Join(modelDir, "hero model.obj")
	mtlPath := filepath.Join(modelDir, "hero model.mtl")
	texPath := filepath.Join(modelDir, "textures", "albedo.png")
	if err := os.WriteFile(modelPath, []byte("v 0 0 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mtlPath, []byte("newmtl mat\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(texPath, []byte{0x89, 'P', 'N', 'G'}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretFile, []byte("private"), 0o644); err != nil {
		t.Fatal(err)
	}

	store := NewThreeAssetStore(runtimeDir)

	// Embedded viewer HTML and JS
	idx := store.Serve(&core.WebSchemeRequest{Method: "GET", URL: ThreeIndexURL})
	if idx.Status != 200 || !strings.Contains(string(idx.Body), "importmap") {
		t.Fatalf("index.html response unexpected: status=%d", idx.Status)
	}
	for _, spec := range []string{"three/webgpu", "three/tsl", "three/examples/jsm/", "three-gpu-pathtracer/webgpu", "oidn-webgpu", "web-ifc", "openvdb", "netcdfjs", "iobuffer", "width: 100% !important"} {
		if !strings.Contains(string(idx.Body), spec) {
			t.Errorf("index.html missing expected entry %q", spec)
		}
	}
	js := store.Serve(&core.WebSchemeRequest{Method: "GET", URL: ThreeAppOrigin + "/viewer.js"})
	if js.Status != 200 || !strings.Contains(js.Headers["Content-Type"], "javascript") {
		t.Fatalf("viewer.js response unexpected: status=%d headers=%v", js.Status, js.Headers)
	}
	for _, mod := range []string{"/loaders_cad.js", "/loaders_sci.js"} {
		m := store.Serve(&core.WebSchemeRequest{Method: "GET", URL: ThreeAppOrigin + mod})
		if m.Status != 200 || !strings.Contains(m.Headers["Content-Type"], "javascript") {
			t.Fatalf("%s response unexpected: status=%d headers=%v", mod, m.Status, m.Headers)
		}
	}
	// Regression guard: renderer.setSize must never lock inline CSS dimensions (updateStyle=false).
	for _, line := range strings.Split(string(js.Body), "\n") {
		if strings.Contains(line, "renderer.setSize(") && !strings.Contains(line, ", false)") {
			t.Errorf("viewer.js calls renderer.setSize without updateStyle=false: %s", strings.TrimSpace(line))
		}
	}
	if got := mimeForPath("rt_hdr_alb_nrm_small.tza"); got != "application/octet-stream" {
		t.Errorf("mimeForPath(.tza) = %q, want application/octet-stream", got)
	}

	// Three.js runtime file
	rt := store.Serve(&core.WebSchemeRequest{Method: "GET", URL: ThreeAppOrigin + "/three/build/three.module.js"})
	if rt.Status != 200 || !strings.Contains(string(rt.Body), "REVISION") {
		t.Fatalf("three.module.js response unexpected: status=%d", rt.Status)
	}

	// Registered disk model + sibling mtl + nested texture
	sc := NewThreeScene(modelPath, nil)
	token, modelURL := store.Register(sc)
	if token == 0 || !strings.HasPrefix(modelURL, ThreeAppOrigin+"/model/") {
		t.Fatalf("unexpected model registration: token=%d url=%q", token, modelURL)
	}
	resp := store.Serve(&core.WebSchemeRequest{Method: "GET", URL: modelURL})
	if resp.Status != 200 || string(resp.Body) != "v 0 0 0\n" {
		t.Fatalf("model response = %d %q", resp.Status, string(resp.Body))
	}
	texURL := ThreeAppOrigin + "/model/" + strings.Split(strings.TrimPrefix(modelURL, ThreeAppOrigin+"/model/"), "/")[0] + "/textures/albedo.png"
	texResp := store.Serve(&core.WebSchemeRequest{Method: "GET", URL: texURL})
	if texResp.Status != 200 || texResp.Headers["Content-Type"] != "image/png" {
		t.Fatalf("sibling texture response = %d headers=%v", texResp.Status, texResp.Headers)
	}

	// Directory traversal escape must be blocked.
	escapeURL := ThreeAppOrigin + "/model/" + strings.Split(strings.TrimPrefix(modelURL, ThreeAppOrigin+"/model/"), "/")[0] + "/../secret.txt"
	escResp := store.Serve(&core.WebSchemeRequest{Method: "GET", URL: escapeURL})
	if escResp.Status == 200 {
		t.Fatalf("path traversal should be rejected, got status 200")
	}

	// Archive-backed model serves memory bytes and prunes previous token.
	archScene := NewThreeScene("packed.glb", []byte("glTF-bytes"))
	_, archURL := store.Register(archScene)
	if old := store.Serve(&core.WebSchemeRequest{Method: "GET", URL: modelURL}); old.Status != 404 {
		t.Fatalf("previous token should be invalidated, got %d", old.Status)
	}
	archResp := store.Serve(&core.WebSchemeRequest{Method: "GET", URL: archURL})
	if archResp.Status != 200 || string(archResp.Body) != "glTF-bytes" {
		t.Fatalf("archive response = %d %q", archResp.Status, string(archResp.Body))
	}
	if postResp := store.Serve(&core.WebSchemeRequest{Method: "POST", URL: archURL}); postResp.Status != 405 {
		t.Fatalf("POST should return 405, got %d", postResp.Status)
	}
}

func TestThreeLocalRuntimeReady(t *testing.T) {
	dir := ThreeDirectory()
	if dir == "" {
		t.Skip("prepared Three.js runtime not present; run python tools/prepare_three.py")
	}
	for _, rel := range ThreeComponents.RuntimeFiles {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			t.Errorf("missing Three.js runtime file %s: %v", rel, err)
		}
	}
}
