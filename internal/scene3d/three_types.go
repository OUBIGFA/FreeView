package scene3d

// ThreeDisplayMode selects the 3D surface shading / inspection visualization.
type ThreeDisplayMode string

const (
	ThreeDisplayMaterial     ThreeDisplayMode = "material"      // PBR / original materials (default)
	ThreeDisplayMaterialWire ThreeDisplayMode = "material-wire" // original materials + wireframe overlay
	ThreeDisplayClay         ThreeDisplayMode = "clay"          // neutral matte studio clay (white model)
	ThreeDisplayClayWire     ThreeDisplayMode = "clay-wire"     // neutral clay + wireframe overlay
	ThreeDisplayWireframe    ThreeDisplayMode = "wireframe"     // pure transparent wireframe topology
	ThreeDisplayUnlit        ThreeDisplayMode = "unlit"         // flat albedo / base color without lighting
	ThreeDisplayNormals      ThreeDisplayMode = "normals"       // surface normal visualization
	ThreeDisplayMatCap       ThreeDisplayMode = "matcap"        // studio ceramic MatCap curvature inspection
	ThreeDisplayUV           ThreeDisplayMode = "uv"            // procedural labeled UV checker grid
)

// ThreeLightingPreset selects the studio lighting rig balance.
type ThreeLightingPreset string

const (
	ThreeLightingStudio   ThreeLightingPreset = "studio"
	ThreeLightingContrast ThreeLightingPreset = "contrast"
	ThreeLightingSoft     ThreeLightingPreset = "soft"
	ThreeLightingOutdoor  ThreeLightingPreset = "outdoor"
)

// ThreeToneMapping selects the HDR-to-display tone mapping curve.
type ThreeToneMapping string

const (
	ThreeToneMappingAgX     ThreeToneMapping = "agx"
	ThreeToneMappingNeutral ThreeToneMapping = "neutral"
	ThreeToneMappingACES    ThreeToneMapping = "aces"
	ThreeToneMappingNone    ThreeToneMapping = "none"
)

// ThreeCameraPreset names a standard camera framing command.
type ThreeCameraPreset string

const (
	ThreeCameraReset  ThreeCameraPreset = "reset"
	ThreeCameraFront  ThreeCameraPreset = "front"
	ThreeCameraBack   ThreeCameraPreset = "back"
	ThreeCameraRight  ThreeCameraPreset = "right"
	ThreeCameraLeft   ThreeCameraPreset = "left"
	ThreeCameraTop    ThreeCameraPreset = "top"
	ThreeCameraBottom ThreeCameraPreset = "bottom"
)

// ThreeOptions controls interactive Three.js viewport rendering state.
type ThreeOptions struct {
	DisplayMode       ThreeDisplayMode    `json:"displayMode"`
	Lighting          ThreeLightingPreset `json:"lighting"`
	ToneMapping       ThreeToneMapping    `json:"toneMapping"`
	AmbientOcclusion  bool                `json:"ambientOcclusion"`
	EnvBackdrop       bool                `json:"envBackdrop"`
	EnvRotation       float64             `json:"envRotation"`
	RayTracing        bool                `json:"rayTracing"`
	RayTracingDenoise bool                `json:"rayTracingDenoise"`
	Grid              bool                `json:"grid"`
	Axis              bool                `json:"axis"`
	GroundShadow      bool                `json:"groundShadow"`
	Orthographic      bool                `json:"orthographic"`
	BackfaceCulling   bool                `json:"backfaceCulling"`
	AutoRotate        bool                `json:"autoRotate"`
	UpDirection       string              `json:"upDirection"` // "+Y", "+Z", "-Y", "-Z"
}

// ThreeNode describes one selectable object in the loaded Three.js scene graph.
type ThreeNode struct {
	ID      int    `json:"id"`
	Label   string `json:"label"`
	Level   int    `json:"level"`
	Visible bool   `json:"visible"`
}

// ThreeAnimation describes one animation clip discovered in the loaded scene.
type ThreeAnimation struct {
	Name     string  `json:"name"`
	Duration float64 `json:"duration"`
}

// ThreeSceneMeta holds geometry, node hierarchy, and animation metadata reported
// back by the Three.js viewer after loading a model.
type ThreeSceneMeta struct {
	Token         uint64           `json:"token"`
	MeshCount     int              `json:"meshCount"`
	VertexCount   int              `json:"vertexCount"`
	TriangleCount int              `json:"triangleCount"`
	MaterialCount int              `json:"materialCount"`
	Renderer      string           `json:"renderer"`
	Nodes         []ThreeNode      `json:"nodes"`
	Animations    []ThreeAnimation `json:"animations"`
}
