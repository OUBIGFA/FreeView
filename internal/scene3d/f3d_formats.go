package scene3d

import (
	"path/filepath"
	"slices"
	"strings"
)

// F3DExtensions lists 3D model, scene, CAD, BIM, point-cloud, volume, and
// 3D Gaussian Splatting extensions handled by the bundled F3D engine.
// 2D image formats (PNG, JPEG, WebP, EXR, HDR, TGA, TIFF, BMP) stay on
// FreeView's native 2D image pipeline; overly generic extensions (.bin, .e, .g)
// are omitted so non-3D files are not claimed in folder browsing.
var F3DExtensions = []string{
	// DCC & interchange 3D scenes / models
	".glb", ".gltf", ".fbx", ".obj",
	".usd", ".usda", ".usdc", ".usdz",
	".dae", ".abc", ".3ds", ".wrl", ".vrml", ".x", ".mdl",
	// Mesh & 3D printing
	".stl", ".ply", ".3mf", ".amf", ".off", ".drc",
	// CAD & BIM
	".step", ".stp", ".stpnc", ".p21", ".210",
	".iges", ".igs", ".dxf", ".fcstd", ".brep", ".xbf", ".ifc", ".gml",
	// 3D Gaussian Splatting & LiDAR / point clouds
	".splat", ".spz", ".pts", ".pcd", ".las", ".laz", ".bpf", ".ptx",
	// VFX volumes & scientific / medical 3D
	".vdb", ".vtk", ".vtp", ".vtu", ".vtr", ".vti", ".vts", ".vtm", ".vtkhdf",
	".exo", ".ex2", ".nc", ".cdf", ".ncdf",
	".dcm", ".nrrd", ".nhdr", ".mhd", ".mha",
}

// IsF3D reports whether name uses an extension rendered by the F3D engine.
func IsF3D(name string) bool {
	return slices.Contains(F3DExtensions, strings.ToLower(filepath.Ext(name)))
}

// DefaultF3DOptions returns FreeView's baseline lightbox rendering options
// combined with F3D's official per-format defaults from share/f3d/configs/.
func DefaultF3DOptions(filePath string) F3DOptions {
	opts := F3DOptions{
		Grid:           true,
		Axis:           true,
		ToneMapping:    true,
		HDRIAmbient:    true,
		AntiAliasing:   "fxaa",
		Blending:       "ddp",
		UpDirection:    "+Y",
		LightIntensity: 1.0,
		Background:     [3]float64{24.0 / 255.0, 24.0 / 255.0, 24.0 / 255.0},
	}
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".splat", ".spz":
		opts.PointSprites = "gaussian"
		opts.PointSpritesAbs = true
		opts.PointSpritesSize = 1.0
		opts.ColoringMode = "direct"
		opts.ColoringArray = "color"
		opts.ToneMapping = false
		opts.Grid = false
		opts.AntiAliasing = "none"
		opts.Blending = "sort"
		opts.Background = [3]float64{0, 0, 0}
		if ext == ".splat" {
			opts.UpDirection = "-Y"
		}
	case ".step", ".stp", ".stpnc", ".p21", ".210", ".iges", ".igs", ".brep", ".xbf", ".fcstd":
		opts.UpDirection = "+Z"
		opts.AmbientOcclusion = true
		opts.ColoringMode = "direct"
		opts.ColoringField = "cells"
	case ".ifc":
		opts.UpDirection = "+Z"
		opts.ColoringMode = "direct"
		opts.ColoringField = "cells"
		opts.ColoringArray = "Colors"
	case ".vdb":
		opts.ColoringMode = "scivis"
		opts.Volume = true
		opts.VolumeInverse = true
	case ".las", ".laz", ".bpf", ".pcd", ".ptx", ".pts":
		opts.UpDirection = "+Z"
		opts.PointSize = 5.0
		opts.ColoringMode = "direct"
		opts.ColoringArray = "NormalizedColor"
	case ".off", ".3mf", ".amf", ".mdl":
		opts.UpDirection = "+Z"
	case ".dxf":
		opts.UpDirection = "-Z"
	case ".dcm", ".nrrd", ".nhdr", ".mhd", ".mha":
		opts.ColoringMode = "scivis"
		opts.Volume = true
	}
	return opts
}

// F3DFormatLabel returns a concise format family label for display in the HUD.
func F3DFormatLabel(filePath string) string {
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
	case ".abc":
		return "Alembic"
	case ".3ds":
		return "Autodesk 3DS"
	case ".wrl", ".vrml":
		return "VRML"
	case ".x":
		return "DirectX"
	case ".mdl":
		return "Quake MDL"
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
	case ".step", ".stp", ".stpnc", ".p21", ".210":
		return "STEP CAD"
	case ".iges", ".igs":
		return "IGES CAD"
	case ".dxf":
		return "AutoCAD DXF"
	case ".fcstd":
		return "FreeCAD"
	case ".brep", ".xbf":
		return "OpenCASCADE"
	case ".ifc":
		return "IFC BIM"
	case ".gml":
		return "CityGML"
	case ".splat", ".spz":
		return "3D Gaussian Splatting"
	case ".pts", ".pcd", ".las", ".laz", ".bpf", ".ptx":
		return "Point Cloud"
	case ".vdb":
		return "OpenVDB"
	case ".vtk", ".vtp", ".vtu", ".vtr", ".vti", ".vts", ".vtm", ".vtkhdf":
		return "VTK"
	case ".exo", ".ex2":
		return "Exodus II"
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
