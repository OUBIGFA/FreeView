package scene3d

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestF3DFormatsAndCatalogSeparation(t *testing.T) {
	wantF3D := []string{
		"model.glb", "scene.gltf", "char.fbx", "mesh.obj",
		"stage.usd", "stage.usda", "stage.usdc", "stage.usdz",
		"part.step", "part.stp", "part.iges", "part.igs", "drawing.dxf", "part.fcstd", "building.ifc",
		"print.stl", "scan.ply", "print.3mf", "mesh.dae", "cache.abc", "old.3ds",
		"splat.splat", "splat.spz", "cloud.las", "cloud.laz", "cloud.pcd", "cloud.pts",
		"smoke.vdb", "mesh.vtk", "mesh.vtp", "mesh.vtu",
	}
	for _, name := range wantF3D {
		if !IsF3D(name) || !IsSupported(name) || KindOf(name) != KindF3D {
			t.Errorf("%s: want KindF3D supported, got kind=%q isF3D=%v", name, KindOf(name), IsF3D(name))
		}
	}
	// 2D images and generic files must NOT be claimed by F3D.
	for _, notF3D := range []string{"photo.png", "photo.jpg", "photo.webp", "photo.exr", "photo.hdr", "photo.tif", "raw.bin", "doc.pdf", "scene.blend", "sculpt.ztl", "paint.spp", "proj.c4d"} {
		if IsF3D(notF3D) {
			t.Errorf("%s should not be classified as F3D", notF3D)
		}
	}
	// Existing native DCC formats remain supported.
	if KindOf("scene.blend") != KindBlender || KindOf("sculpt.ztl") != KindZBrush || KindOf("paint.spp") != KindSubstance || KindOf("proj.c4d") != KindCinema4D {
		t.Fatal("native DCC format classification regressed")
	}
	// Ensure no duplicate extensions in Extensions().
	seen := map[string]bool{}
	for _, ext := range Extensions() {
		if seen[ext] {
			t.Errorf("duplicate 3D extension: %s", ext)
		}
		seen[ext] = true
	}
}

func TestF3DFormatDefaults(t *testing.T) {
	if o := DefaultF3DOptions("scene.splat"); o.PointSprites != "gaussian" || o.Grid || o.ToneMapping || o.UpDirection != "-Y" {
		t.Fatalf("unexpected splat defaults: %+v", o)
	}
	if o := DefaultF3DOptions("part.step"); o.UpDirection != "+Z" || !o.AmbientOcclusion || o.ColoringField != "cells" {
		t.Fatalf("unexpected STEP defaults: %+v", o)
	}
	if o := DefaultF3DOptions("cloud.vdb"); !o.Volume || !o.VolumeInverse {
		t.Fatalf("unexpected VDB defaults: %+v", o)
	}
	if o := DefaultF3DOptions("building.ifc"); o.ColoringArray != "Colors" || o.ColoringField != "cells" {
		t.Fatalf("unexpected IFC defaults: %+v", o)
	}
	if o := DefaultF3DOptions("model.fbx"); !o.Grid || !o.Axis || !o.ToneMapping || o.UpDirection != "+Y" {
		t.Fatalf("unexpected FBX defaults: %+v", o)
	}
}

func TestF3DManifestAndFraming(t *testing.T) {
	if F3DComponents.Version == "" || F3DComponents.Archive.SHA256 == "" || len(F3DComponents.RequiredFiles) == 0 {
		t.Fatalf("incomplete F3D manifest: %+v", F3DComponents)
	}
	var reqBuf bytes.Buffer
	origReq := F3DRenderRequest{
		Cmd:      "render",
		Width:    320,
		Height:   240,
		Camera:   &F3DCameraDelta{AzimuthDeg: 15, ElevationDeg: -10, Dolly: 1.15},
		NodeVisibility: map[int]bool{2: false},
	}
	if err := writeF3DRequest(&reqBuf, origReq); err != nil {
		t.Fatal(err)
	}
	gotReq, err := readF3DRequest(&reqBuf)
	if err != nil {
		t.Fatal(err)
	}
	if gotReq.Cmd != "render" || gotReq.Camera == nil || gotReq.Camera.AzimuthDeg != 15 || gotReq.NodeVisibility[2] {
		t.Fatalf("request roundtrip mismatch: %+v", gotReq)
	}

	var respBuf bytes.Buffer
	pix := bytes.Repeat([]byte{20, 40, 60, 255}, 4*3)
	if err := writeF3DResponse(&respBuf, F3DRenderResponse{
		OK:     true,
		Width:  4,
		Height: 3,
		Summary: &F3DSceneSummary{Version: "4.0.1", Backend: "WGL", Actors: 1, Points: 8, Cells: 12},
	}, pix); err != nil {
		t.Fatal(err)
	}
	resp, img, err := readF3DResponse(&respBuf)
	if err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.Summary == nil || resp.Summary.Points != 8 || img == nil || img.Bounds().Dx() != 4 || img.Bounds().Dy() != 3 {
		t.Fatalf("response roundtrip mismatch: %+v %v", resp, img)
	}
	if px := img.RGBAAt(1, 1); px.R != 20 || px.G != 40 || px.B != 60 || px.A != 255 {
		t.Fatalf("pixel mismatch: %+v", px)
	}
}

// makeMinimalGLB creates a valid glTF 2.0 binary (.glb) containing a lit colored cube
// with one animated translation channel so both static and animation F3D paths are tested.
func makeMinimalGLB(t *testing.T) []byte {
	t.Helper()
	le := binary.LittleEndian
	var bin bytes.Buffer
	// 3 vertices (triangle)
	verts := [][3]float32{{-1, -1, 0}, {1, -1, 0}, {0, 1, 0}}
	for _, v := range verts {
		for _, c := range v {
			_ = binary.Write(&bin, le, math.Float32bits(c))
		}
	}
	// 3 indices (u16) + 2 bytes padding to 4-byte boundary
	for _, idx := range []uint16{0, 1, 2} {
		_ = binary.Write(&bin, le, idx)
	}
	bin.Write([]byte{0, 0})
	// Animation keyframe times: 0.0, 1.0 (8 bytes at offset 44)
	_ = binary.Write(&bin, le, math.Float32bits(0.0))
	_ = binary.Write(&bin, le, math.Float32bits(1.0))
	// Animation translations: (0,0,0) -> (0,0.5,0) (24 bytes at offset 52)
	for _, tr := range [][3]float32{{0, 0, 0}, {0, 0.5, 0}} {
		for _, c := range tr {
			_ = binary.Write(&bin, le, math.Float32bits(c))
		}
	}
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}

	gltf := map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"scene": 0,
		"scenes": []any{map[string]any{"name": "MainScene", "nodes": []int{0}}},
		"nodes": []any{map[string]any{"name": "HeroTri", "mesh": 0}},
		"materials": []any{map[string]any{
			"name": "RedMat",
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor": []float64{0.9, 0.25, 0.2, 1.0},
				"metallicFactor":  0.1,
				"roughnessFactor": 0.5,
			},
		}},
		"meshes": []any{map[string]any{
			"name": "TriMesh",
			"primitives": []any{map[string]any{
				"attributes": map[string]any{"POSITION": 0},
				"indices":    1,
				"material":   0,
			}},
		}},
		"animations": []any{map[string]any{
			"name": "Bounce",
			"samplers": []any{map[string]any{
				"input":         2,
				"interpolation": "LINEAR",
				"output":        3,
			}},
			"channels": []any{map[string]any{
				"sampler": 0,
				"target":  map[string]any{"node": 0, "path": "translation"},
			}},
		}},
		"buffers": []any{map[string]any{"byteLength": bin.Len()}},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 36},
			map[string]any{"buffer": 0, "byteOffset": 36, "byteLength": 6},
			map[string]any{"buffer": 0, "byteOffset": 44, "byteLength": 8},
			map[string]any{"buffer": 0, "byteOffset": 52, "byteLength": 24},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float64{-1, -1, 0}, "max": []float64{1, 1, 0}},
			map[string]any{"bufferView": 1, "componentType": 5123, "count": 3, "type": "SCALAR"},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": 2, "type": "SCALAR", "min": []float64{0}, "max": []float64{1}},
			map[string]any{"bufferView": 3, "componentType": 5126, "count": 2, "type": "VEC3"},
		},
	}
	jsonBytes, err := json.Marshal(gltf)
	if err != nil {
		t.Fatal(err)
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, ' ')
	}
	totalLen := 12 + 8 + len(jsonBytes) + 8 + bin.Len()
	var out bytes.Buffer
	out.WriteString("glTF")
	_ = binary.Write(&out, le, uint32(2))
	_ = binary.Write(&out, le, uint32(totalLen))
	_ = binary.Write(&out, le, uint32(len(jsonBytes)))
	_ = binary.Write(&out, le, uint32(0x4E4F534A)) // JSON
	out.Write(jsonBytes)
	_ = binary.Write(&out, le, uint32(bin.Len()))
	_ = binary.Write(&out, le, uint32(0x004E4942)) // BIN
	out.Write(bin.Bytes())
	return out.Bytes()
}

func countNonBgPixels(pix []byte, bgR, bgG, bgB byte) int {
	lit := 0
	for i := 0; i+3 < len(pix); i += 4 {
		dr := int(pix[i]) - int(bgR)
		dg := int(pix[i+1]) - int(bgG)
		db := int(pix[i+2]) - int(bgB)
		if dr*dr+dg*dg+db*db > 400 {
			lit++
		}
	}
	return lit
}

func TestF3DNativeEngineMultiFormatAndControls(t *testing.T) {
	if runtime.GOOS != "windows" || !F3DAvailable() {
		t.Skip("F3D Windows runtime not prepared locally")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	eng, err := newNativeF3DEngine()
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	dir := t.TempDir()
	fixtures := map[string][]byte{
		"cube.obj": []byte("v -1 -1 -1\nv 1 -1 -1\nv 1 1 -1\nv -1 1 -1\nv -1 -1 1\nv 1 -1 1\nv 1 1 1\nv -1 1 1\nf 1 2 3 4\nf 5 6 7 8\nf 1 2 6 5\nf 2 3 7 6\nf 3 4 8 7\nf 4 1 5 8\n"),
		"tri.stl":  []byte("solid t\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid t\n"),
		"tri.ply":  []byte("ply\nformat ascii 1.0\nelement vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list uchar int vertex_indices\nend_header\n0 0 0\n1 0 0\n0 1 0\n3 0 1 2\n"),
		"tri.off":  []byte("OFF\n3 1 0\n0 0 0\n1 0 0\n0 1 0\n3 0 1 2\n"),
		"box.dae": []byte(`<?xml version="1.0" encoding="utf-8"?>
<COLLADA xmlns="http://www.collada.org/2005/11/COLLADASchema" version="1.4.1">
  <asset><up_axis>Y_UP</up_axis></asset>
  <library_geometries>
    <geometry id="tri-mesh" name="TriMesh">
      <mesh>
        <source id="pos">
          <float_array id="pos-arr" count="9">0 0 0 1 0 0 0 1 0</float_array>
          <technique_common><accessor source="#pos-arr" count="3" stride="3"><param name="X" type="float"/><param name="Y" type="float"/><param name="Z" type="float"/></accessor></technique_common>
        </source>
        <vertices id="verts"><input semantic="POSITION" source="#pos"/></vertices>
        <triangles count="1"><input semantic="VERTEX" source="#verts" offset="0"/><p>0 1 2</p></triangles>
      </mesh>
    </geometry>
  </library_geometries>
  <library_visual_scenes>
    <visual_scene id="Scene" name="Scene">
      <node id="TriNode" name="TriNode"><instance_geometry url="#tri-mesh"/></node>
    </visual_scene>
  </library_visual_scenes>
  <scene><instance_visual_scene url="#Scene"/></scene>
</COLLADA>`),
		"tri.vtk":  []byte("# vtk DataFile Version 3.0\ntri\nASCII\nDATASET POLYDATA\nPOINTS 3 float\n0 0 0\n1 0 0\n0 1 0\nPOLYGONS 1 4\n3 0 1 2\n"),
		"stage.usda": []byte("#usda 1.0\ndef Mesh \"Box\" {\n    int[] faceVertexCounts = [3]\n    int[] faceVertexIndices = [0, 1, 2]\n    point3f[] points = [(0, 0, 0), (1, 0, 0), (0, 1, 0)]\n}\n"),
		"animated.glb": makeMinimalGLB(t),
		"中文模型.obj": []byte("v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n"),
	}

	for name, content := range fixtures {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
		summary, pix, w, h, err := eng.Load(path, 320, 240, nil)
		if err != nil {
			t.Fatalf("Load %s failed: %v", name, err)
		}
		if w != 320 || h != 240 || len(pix) != 320*240*4 {
			t.Fatalf("%s unexpected frame size: %dx%d (%d bytes)", name, w, h, len(pix))
		}
		if summary == nil || summary.Points < 3 {
			t.Fatalf("unexpected summary for %s: %+v", name, summary)
		}
		if lit := countNonBgPixels(pix, 24, 24, 24); lit < 200 {
			t.Fatalf("%s rendered nearly blank frame (%d non-bg pixels)", name, lit)
		}
		if name == "animated.glb" {
			if !slices.Contains(summary.Animations, "Bounce") {
				t.Fatalf("expected Bounce animation in GLB, got %v", summary.Animations)
			}
			if summary.AnimRange[1] <= summary.AnimRange[0] {
				t.Fatalf("expected non-empty animation range, got %v", summary.AnimRange)
			}
			// Test orbit, wireframe, orthographic, and animation time scrubbing.
			opts := DefaultF3DOptions(path)
			opts.ShowEdges = true
			opts.AmbientOcclusion = true
			opts.Orthographic = true
			tMid := 0.5
			_, pix2, _, _, err := eng.Render(F3DRenderRequest{
				Width:    320,
				Height:   240,
				Options:  &opts,
				Camera:   &F3DCameraDelta{AzimuthDeg: 35, ElevationDeg: 15, PanRight: 10, Dolly: 1.1},
				AnimTime: &tMid,
			})
			if err != nil {
				t.Fatalf("Render interactive delta failed: %v", err)
			}
			if bytes.Equal(pix, pix2) {
				t.Fatal("camera/option/animation render produced identical pixels")
			}
		}
	}

	// Broken file must fail cleanly without crashing the engine.
	badPath := filepath.Join(dir, "broken.glb")
	if err := os.WriteFile(badPath, []byte("not a valid glb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := eng.Load(badPath, 200, 200, nil); err == nil {
		t.Fatal("expected broken.glb to return an error")
	}
}

func TestF3DWorkerLoopOverPipes(t *testing.T) {
	if runtime.GOOS != "windows" || !F3DAvailable() {
		t.Skip("F3D Windows runtime not prepared locally")
	}
	dir := t.TempDir()
	objPath := filepath.Join(dir, "box.obj")
	if err := os.WriteFile(objPath, []byte("v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c2sR, c2sW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	s2cR, s2cW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- serveF3DWorker(c2sR, s2cW)
		_ = s2cW.Close()
	}()

	if err := writeF3DRequest(c2sW, F3DRenderRequest{Cmd: "load", FilePath: objPath, Width: 160, Height: 120}); err != nil {
		t.Fatal(err)
	}
	resp, img, err := readF3DResponse(s2cR)
	if err != nil {
		t.Fatal(err)
	}
	if !resp.OK || img == nil || img.Bounds() != image.Rect(0, 0, 160, 120) {
		t.Fatalf("unexpected worker load reply: %+v %v", resp, img)
	}
	if err := writeF3DRequest(c2sW, F3DRenderRequest{Cmd: "quit"}); err != nil {
		t.Fatal(err)
	}
	_, _, _ = readF3DResponse(s2cR)
	_ = c2sW.Close()
	_ = s2cR.Close()
	_ = c2sR.Close()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("worker exited with error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not exit cleanly")
	}
}

func TestF3DSessionContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sess := NewF3DSession("")
	defer sess.Close()
	if _, err := sess.Load(ctx, "model.glb", nil, 128, 128, nil); err == nil {
		t.Fatal("expected canceled context to fail")
	}
}
