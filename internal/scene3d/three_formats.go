package scene3d

import (
	"path/filepath"
	"slices"
	"strings"
)

// ThreeExtensions lists mainstream 3D model, scene, CAD/BIM, 3D Gaussian
// Splatting, point-cloud, voxel, and scientific/medical volume formats
// rendered offline by the bundled Three.js WebGPU/WebGL2 engine.
// 2D image formats remain on FreeView's native 2D image pipeline.
var ThreeExtensions = []string{
	// DCC & interchange 3D scenes / models
	".glb", ".gltf", ".fbx", ".obj",
	".usd", ".usda", ".usdc", ".usdz",
	".dae", ".kmz", ".3ds", ".wrl", ".vrml", ".lwo", ".md2",
	// Mesh, voxel & 3D printing
	".stl", ".ply", ".3mf", ".amf", ".off", ".drc", ".vox",
	// CAD & BIM
	".step", ".stp", ".stpnc", ".p21", ".210",
	".iges", ".igs", ".dxf", ".fcstd", ".brep", ".ifc", ".gml",
	// 3D Gaussian Splatting & LiDAR / point clouds
	".splat", ".spz", ".ksplat",
	".pcd", ".xyz", ".pts", ".ptx", ".las", ".laz",
	// VFX volumes & scientific / medical 3D
	".vdb", ".vtk", ".vtp", ".vtu", ".vti", ".vtr", ".vts", ".vtm",
	".nc", ".cdf", ".ncdf",
	".dcm", ".nrrd", ".nhdr", ".mhd", ".mha",
}

// IsThree reports whether name uses an extension rendered by Three.js.
func IsThree(name string) bool {
	return slices.Contains(ThreeExtensions, strings.ToLower(filepath.Ext(name)))
}

// DefaultThreeOptions returns FreeView's default Three.js rendering options:
// Material display mode with studio lighting, subtle ground grid, axes, and
// soft ground shadows, plus format-aware up-axis and presentation defaults.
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
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".stl", ".3mf", ".amf", ".off", ".3ds",
		".step", ".stp", ".stpnc", ".p21", ".210",
		".iges", ".igs", ".fcstd", ".brep", ".dxf", ".gml",
		".pcd", ".xyz", ".pts", ".ptx", ".las", ".laz":
		opts.UpDirection = "+Z"
	case ".splat", ".ksplat":
		opts.UpDirection = "-Y"
		opts.Grid = false
		opts.GroundShadow = false
		opts.AmbientOcclusion = false
		opts.ToneMapping = ThreeToneMappingNone
	case ".spz":
		opts.UpDirection = "+Y"
		opts.Grid = false
		opts.GroundShadow = false
		opts.AmbientOcclusion = false
		opts.ToneMapping = ThreeToneMappingNone
	case ".vdb", ".dcm", ".nrrd", ".nhdr", ".mhd", ".mha":
		opts.GroundShadow = false
		opts.AmbientOcclusion = false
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
	case ".off":
		return "OFF"
	case ".drc":
		return "Draco"
	case ".vox":
		return "MagicaVoxel"
	case ".step", ".stp", ".stpnc", ".p21", ".210":
		return "STEP CAD"
	case ".iges", ".igs":
		return "IGES CAD"
	case ".dxf":
		return "AutoCAD DXF"
	case ".fcstd":
		return "FreeCAD"
	case ".brep":
		return "OpenCASCADE BRep"
	case ".ifc":
		return "IFC BIM"
	case ".gml":
		return "CityGML"
	case ".splat", ".spz", ".ksplat":
		return "3D Gaussian Splatting"
	case ".pcd":
		return "PCD Point Cloud"
	case ".xyz":
		return "XYZ Point Cloud"
	case ".pts", ".ptx":
		return "Point Cloud"
	case ".las", ".laz":
		return "LiDAR Point Cloud"
	case ".vdb":
		return "OpenVDB"
	case ".vtk", ".vtp", ".vtu", ".vti", ".vtr", ".vts", ".vtm":
		return "VTK"
	case ".nc", ".cdf", ".ncdf":
		return "NetCDF"
	case ".dcm":
		return "DICOM"
	case ".nrrd", ".nhdr":
		return "NRRD"
	case ".mhd", ".mha":
		return "MetaIO"
	default:
		ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(filePath), "."))
		if ext == "" {
			return "3D"
		}
		return ext
	}
}
