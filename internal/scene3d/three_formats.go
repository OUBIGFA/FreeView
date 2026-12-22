package scene3d

import (
	"path/filepath"
	"slices"
	"strings"
)

// ThreeExtensions lists mainstream 3D model, scene, voxel, and point-cloud
// formats rendered offline by the bundled Three.js WebGL2 engine.
// 2D image formats remain on FreeView's native 2D image pipeline.
var ThreeExtensions = []string{
	// DCC & interchange 3D scenes / models
	".glb", ".gltf", ".fbx", ".obj",
	".usd", ".usda", ".usdc", ".usdz",
	".dae", ".kmz", ".3ds", ".wrl", ".vrml", ".lwo", ".md2",
	// Mesh, voxel & 3D printing
	".stl", ".ply", ".3mf", ".amf", ".drc", ".vox", ".vtk",
	// Point clouds
	".pcd", ".xyz",
}

// IsThree reports whether name uses an extension rendered by Three.js.
func IsThree(name string) bool {
	return slices.Contains(ThreeExtensions, strings.ToLower(filepath.Ext(name)))
}

// DefaultThreeOptions returns FreeView's default Three.js rendering options:
// Material display mode with studio lighting, subtle ground grid, axes, and
// soft ground shadows, plus format-aware up-axis defaults.
func DefaultThreeOptions(filePath string) ThreeOptions {
	opts := ThreeOptions{
		DisplayMode:       ThreeDisplayMaterial,
		Lighting:          ThreeLightingStudio,
		ToneMapping:       ThreeToneMappingAgX,
		AmbientOcclusion:  true,
		EnvBackdrop:       false,
		EnvRotation:       0,
		RayTracing:        false,
		RayTracingDenoise: true,
		Grid:              true,
		Axis:              true,
		GroundShadow:      true,
		Orthographic:      false,
		BackfaceCulling:   false,
		AutoRotate:        false,
		UpDirection:       "+Y",
	}
	switch strings.ToLower(filepath.Ext(filePath)) {
	case ".stl", ".3mf", ".amf", ".pcd", ".xyz", ".3ds":
		opts.UpDirection = "+Z"
	}
	return opts
}

// ThreeFormatLabel returns a concise format family label for display in the HUD.
func ThreeFormatLabel(filePath string) string {
	switch strings.ToLower(filepath.Ext(filePath)) {
	case ".glb":
		return "glTF Binary"
	case ".gltf":
		return "glTF"
	case ".fbx":
		return "Autodesk FBX"
	case ".obj":
		return "Wavefront OBJ"
	case ".usd", ".usda", ".usdc", ".usdz":
		return "OpenUSD"
	case ".dae":
		return "COLLADA"
	case ".kmz":
		return "KMZ"
	case ".3ds":
		return "Autodesk 3DS"
	case ".wrl", ".vrml":
		return "VRML"
	case ".lwo":
		return "LightWave LWO"
	case ".md2":
		return "Quake MD2"
	case ".stl":
		return "STL"
	case ".ply":
		return "PLY"
	case ".3mf":
		return "3MF"
	case ".amf":
		return "AMF"
	case ".drc":
		return "Draco"
	case ".vox":
		return "MagicaVoxel"
	case ".vtk":
		return "VTK"
	case ".pcd":
		return "PCD Point Cloud"
	case ".xyz":
		return "XYZ Point Cloud"
	default:
		ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(filePath), "."))
		if ext == "" {
			return "3D"
		}
		return ext
	}
}
