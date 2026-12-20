//go:build windows

package scene3d

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/windows"
)

const (
	f3dLogQuiet = 4

	f3dWindowWGL    = 3
	f3dWindowOSMesa = 6
)

type f3dNodeStateC struct {
	ID          int32
	ParentID    int32
	Level       int32
	_           int32
	Label       uintptr
	Visible     int32
	HasChildren int32
	Collapsed   int32
	_           int32
}

type f3dSceneInfoC struct {
	NumberOfFiles  int32
	NumberOfActors int32
	NumberOfPoints int64
	NumberOfCells  int64
}

type f3dLib struct {
	handle windows.Handle

	logSetVerboseLevel func(level int32, forceStdErr int32)

	engineAutoloadPlugins func()
	engineCreateWGL       func(offscreen int32) uintptr
	engineCreateOSMesa    func() uintptr
	engineDestroy         func(engine uintptr)
	engineGetOptions      func(engine uintptr) uintptr
	engineSetOptions      func(engine uintptr, options uintptr)
	engineGetWindow       func(engine uintptr) uintptr
	engineGetScene        func(engine uintptr) uintptr

	optionsCreate                  func() uintptr
	optionsDestroy                 func(options uintptr)
	optionsSetAsBool               func(options uintptr, name *byte, value int32)
	optionsSetAsInt                func(options uintptr, name *byte, value int32)
	optionsSetAsDouble             func(options uintptr, name *byte, value float64)
	optionsSetAsString             func(options uintptr, name *byte, value *byte)
	optionsSetAsStringRep          func(options uintptr, name *byte, value *byte)
	optionsSetAsDoubleVector       func(options uintptr, name *byte, values *float64, count uintptr)
	optionsSetAsIntVector          func(options uintptr, name *byte, values *int32, count uintptr)

	sceneAdd                     func(scene uintptr, filePath *byte) int32
	sceneClear                   func(scene uintptr)
	sceneGetSceneInfo            func(scene uintptr, info *f3dSceneInfoC) int32
	sceneGetSceneHierarchy       func(scene uintptr, count *uint32) uintptr
	sceneDestroySceneHierarchy   func(nodes uintptr, count uint32)
	sceneSetNodeVisibility       func(scene uintptr, nodeID int32, visible int32) int32
	sceneGetAnimation            func(scene uintptr) uintptr

	animationCount              func(anim uintptr) uint32
	animationGetNames           func(anim uintptr, count *int32) uintptr
	animationDestroyStringArray func(arr uintptr, count int32)
	animationGetTimeRange       func(anim uintptr, minTime *float64, maxTime *float64)
	animationLoadTime           func(anim uintptr, timeVal float64)

	windowGetType       func(window uintptr) int32
	windowSetSize       func(window uintptr, width int32, height int32)
	windowRenderToImage func(window uintptr, noBackground int32) uintptr
	windowGetCamera     func(window uintptr) uintptr

	cameraGetPosition        func(camera uintptr, pos *[3]float64)
	cameraGetFocalPoint      func(camera uintptr, focal *[3]float64)
	cameraAzimuth            func(camera uintptr, angle float64)
	cameraElevation          func(camera uintptr, angle float64)
	cameraPan                func(camera uintptr, right float64, up float64, forward float64)
	cameraDolly              func(camera uintptr, val float64)
	cameraZoom               func(camera uintptr, factor float64)
	cameraResetToBounds      func(camera uintptr, zoomFactor float64)
	cameraSetCurrentAsDef    func(camera uintptr)
	cameraResetToDefault     func(camera uintptr)

	imageGetWidth        func(img uintptr) uint32
	imageGetHeight       func(img uintptr) uint32
	imageGetChannelCount func(img uintptr) uint32
	imageGetContent      func(img uintptr) uintptr
	imageDestroy         func(img uintptr)
}

var (
	f3dLibOnce sync.Once
	f3dLibInst *f3dLib
	f3dLibErr  error
)

func loadF3DLib() (*f3dLib, error) {
	f3dLibOnce.Do(func() {
		dir := F3DDirectory()
		if dir == "" {
			f3dLibErr = ErrF3DMissing
			return
		}
		binDir := filepath.Join(dir, "bin")
		if err := windows.SetDllDirectory(binDir); err != nil {
			f3dLibErr = fmt.Errorf("set F3D DLL directory: %w", err)
			return
		}
		dllPath := filepath.Join(binDir, "f3d_c_api.dll")
		handle, err := windows.LoadLibraryEx(dllPath, 0, windows.LOAD_WITH_ALTERED_SEARCH_PATH)
		if err != nil {
			f3dLibErr = fmt.Errorf("load f3d_c_api.dll: %w", err)
			return
		}
		lib := &f3dLib{handle: handle}
		h := uintptr(handle)

		purego.RegisterLibFunc(&lib.logSetVerboseLevel, h, "f3d_log_set_verbose_level")

		purego.RegisterLibFunc(&lib.engineAutoloadPlugins, h, "f3d_engine_autoload_plugins")
		purego.RegisterLibFunc(&lib.engineCreateWGL, h, "f3d_engine_create_wgl")
		purego.RegisterLibFunc(&lib.engineCreateOSMesa, h, "f3d_engine_create_osmesa")
		purego.RegisterLibFunc(&lib.engineDestroy, h, "f3d_engine_destroy")
		purego.RegisterLibFunc(&lib.engineGetOptions, h, "f3d_engine_get_options")
		purego.RegisterLibFunc(&lib.engineSetOptions, h, "f3d_engine_set_options")
		purego.RegisterLibFunc(&lib.engineGetWindow, h, "f3d_engine_get_window")
		purego.RegisterLibFunc(&lib.engineGetScene, h, "f3d_engine_get_scene")

		purego.RegisterLibFunc(&lib.optionsCreate, h, "f3d_options_create")
		purego.RegisterLibFunc(&lib.optionsDestroy, h, "f3d_options_destroy")
		purego.RegisterLibFunc(&lib.optionsSetAsBool, h, "f3d_options_set_as_bool")
		purego.RegisterLibFunc(&lib.optionsSetAsInt, h, "f3d_options_set_as_int")
		purego.RegisterLibFunc(&lib.optionsSetAsDouble, h, "f3d_options_set_as_double")
		purego.RegisterLibFunc(&lib.optionsSetAsString, h, "f3d_options_set_as_string")
		purego.RegisterLibFunc(&lib.optionsSetAsStringRep, h, "f3d_options_set_as_string_representation")
		purego.RegisterLibFunc(&lib.optionsSetAsDoubleVector, h, "f3d_options_set_as_double_vector")
		purego.RegisterLibFunc(&lib.optionsSetAsIntVector, h, "f3d_options_set_as_int_vector")

		purego.RegisterLibFunc(&lib.sceneAdd, h, "f3d_scene_add")
		purego.RegisterLibFunc(&lib.sceneClear, h, "f3d_scene_clear")
		purego.RegisterLibFunc(&lib.sceneGetSceneInfo, h, "f3d_scene_get_scene_info")
		purego.RegisterLibFunc(&lib.sceneGetSceneHierarchy, h, "f3d_scene_get_scene_hierarchy")
		purego.RegisterLibFunc(&lib.sceneDestroySceneHierarchy, h, "f3d_scene_destroy_scene_hierarchy")
		purego.RegisterLibFunc(&lib.sceneSetNodeVisibility, h, "f3d_scene_set_node_visibility")
		purego.RegisterLibFunc(&lib.sceneGetAnimation, h, "f3d_scene_get_animation")

		purego.RegisterLibFunc(&lib.animationCount, h, "f3d_animation_count")
		purego.RegisterLibFunc(&lib.animationGetNames, h, "f3d_animation_get_names")
		purego.RegisterLibFunc(&lib.animationDestroyStringArray, h, "f3d_animation_destroy_string_array")
		purego.RegisterLibFunc(&lib.animationGetTimeRange, h, "f3d_animation_get_time_range")
		purego.RegisterLibFunc(&lib.animationLoadTime, h, "f3d_animation_load_time")

		purego.RegisterLibFunc(&lib.windowGetType, h, "f3d_window_get_type")
		purego.RegisterLibFunc(&lib.windowSetSize, h, "f3d_window_set_size")
		purego.RegisterLibFunc(&lib.windowRenderToImage, h, "f3d_window_render_to_image")
		purego.RegisterLibFunc(&lib.windowGetCamera, h, "f3d_window_get_camera")

		purego.RegisterLibFunc(&lib.cameraGetPosition, h, "f3d_camera_get_position")
		purego.RegisterLibFunc(&lib.cameraGetFocalPoint, h, "f3d_camera_get_focal_point")
		purego.RegisterLibFunc(&lib.cameraAzimuth, h, "f3d_camera_azimuth")
		purego.RegisterLibFunc(&lib.cameraElevation, h, "f3d_camera_elevation")
		purego.RegisterLibFunc(&lib.cameraPan, h, "f3d_camera_pan")
		purego.RegisterLibFunc(&lib.cameraDolly, h, "f3d_camera_dolly")
		purego.RegisterLibFunc(&lib.cameraZoom, h, "f3d_camera_zoom")
		purego.RegisterLibFunc(&lib.cameraResetToBounds, h, "f3d_camera_reset_to_bounds")
		purego.RegisterLibFunc(&lib.cameraSetCurrentAsDef, h, "f3d_camera_set_current_as_default")
		purego.RegisterLibFunc(&lib.cameraResetToDefault, h, "f3d_camera_reset_to_default")

		purego.RegisterLibFunc(&lib.imageGetWidth, h, "f3d_image_get_width")
		purego.RegisterLibFunc(&lib.imageGetHeight, h, "f3d_image_get_height")
		purego.RegisterLibFunc(&lib.imageGetChannelCount, h, "f3d_image_get_channel_count")
		purego.RegisterLibFunc(&lib.imageGetContent, h, "f3d_image_get_content")
		purego.RegisterLibFunc(&lib.imageDestroy, h, "f3d_image_destroy")

		lib.logSetVerboseLevel(f3dLogQuiet, 1)
		lib.engineAutoloadPlugins()
		f3dLibInst = lib
	})
	return f3dLibInst, f3dLibErr
}

type nativeF3DEngine struct {
	lib         *f3dLib
	engine      uintptr
	window      uintptr
	scene       uintptr
	backend     string
	loaded      bool
	curFilePath string
	curOpts     F3DOptions
	lastW       int
	lastH       int
}

func newNativeF3DEngine() (*nativeF3DEngine, error) {
	lib, err := loadF3DLib()
	if err != nil {
		return nil, err
	}
	eng := lib.engineCreateWGL(1)
	backend := "WGL"
	if eng == 0 {
		eng = lib.engineCreateOSMesa()
		backend = "OSMesa"
	}
	if eng == 0 {
		return nil, errors.New("F3D failed to initialize WGL or OSMesa offscreen context")
	}
	win := lib.engineGetWindow(eng)
	if win != 0 && lib.windowGetType(win) == f3dWindowOSMesa {
		backend = "OSMesa"
	}
	sc := lib.engineGetScene(eng)
	if win == 0 || sc == 0 {
		lib.engineDestroy(eng)
		return nil, errors.New("F3D window or scene handle unavailable")
	}
	return &nativeF3DEngine{
		lib:     lib,
		engine:  eng,
		window:  win,
		scene:   sc,
		backend: backend,
	}, nil
}

func (e *nativeF3DEngine) Close() {
	if e.engine != 0 {
		e.lib.engineDestroy(e.engine)
		e.engine = 0
	}
}

func (e *nativeF3DEngine) Load(filePath string, width, height int, opts *F3DOptions) (*F3DSceneSummary, []byte, int, int, error) {
	if filePath == "" {
		return nil, nil, 0, 0, errors.New("empty 3D file path")
	}
	e.lib.sceneClear(e.scene)
	e.loaded = false
	e.curFilePath = filePath

	effective := DefaultF3DOptions(filePath)
	if opts != nil {
		effective = *opts
	}
	e.resetAndApplyOptions(effective)
	e.curOpts = effective

	cPath := cStr(filePath)
	ok := e.lib.sceneAdd(e.scene, &cPath[0])
	runtime.KeepAlive(cPath)
	if ok == 0 {
		return nil, nil, 0, 0, fmt.Errorf("F3D could not read %s", filepath.Base(filePath))
	}
	e.loaded = true

	w, h := clampF3DSize(width, height)
	e.setWindowSize(w, h)
	if cam := e.lib.windowGetCamera(e.window); cam != 0 {
		e.lib.cameraResetToBounds(cam, 0.9)
		e.lib.cameraAzimuth(cam, 35)
		e.lib.cameraElevation(cam, 20)
		e.lib.cameraResetToBounds(cam, 0.9)
		e.lib.cameraSetCurrentAsDef(cam)
	}

	pix, rw, rh, err := e.renderPixels()
	if err != nil {
		return nil, nil, 0, 0, err
	}
	summary := e.readSummary()
	return summary, pix, rw, rh, nil
}

func (e *nativeF3DEngine) Render(req F3DRenderRequest) (*F3DSceneSummary, []byte, int, int, error) {
	if !e.loaded {
		return nil, nil, 0, 0, errors.New("no 3D scene loaded")
	}
	if req.Options != nil {
		e.applyDynamicOptions(*req.Options)
		e.curOpts = *req.Options
	}
	if len(req.NodeVisibility) > 0 {
		for nodeID, visible := range req.NodeVisibility {
			e.lib.sceneSetNodeVisibility(e.scene, int32(nodeID), boolToInt32(visible))
		}
	}
	var summary *F3DSceneSummary
	if req.AnimIndex != nil {
		optsHandle := e.lib.engineGetOptions(e.engine)
		idx := int32(*req.AnimIndex)
		setOptIntVec(e.lib, optsHandle, "scene.animation.indices", []int32{idx})
		summary = e.readSummary()
	}
	if req.AnimTime != nil {
		if anim := e.lib.sceneGetAnimation(e.scene); anim != 0 {
			e.lib.animationLoadTime(anim, *req.AnimTime)
		}
	}
	if req.Width > 0 && req.Height > 0 {
		w, h := clampF3DSize(req.Width, req.Height)
		e.setWindowSize(w, h)
	}
	if req.Camera != nil {
		e.applyCamera(*req.Camera)
	}
	pix, rw, rh, err := e.renderPixels()
	if err != nil {
		return nil, nil, 0, 0, err
	}
	return summary, pix, rw, rh, nil
}

func (e *nativeF3DEngine) setWindowSize(w, h int) {
	if w == e.lastW && h == e.lastH {
		return
	}
	e.lib.windowSetSize(e.window, int32(w), int32(h))
	e.lastW, e.lastH = w, h
}

func (e *nativeF3DEngine) resetAndApplyOptions(opts F3DOptions) {
	fresh := e.lib.optionsCreate()
	if fresh != 0 {
		e.lib.engineSetOptions(e.engine, fresh)
		e.lib.optionsDestroy(fresh)
	}
	handle := e.lib.engineGetOptions(e.engine)
	if handle == 0 {
		return
	}
	// Keep F3D's own HUD quiet; FreeView draws its own lightbox controls.
	setOptBool(e.lib, handle, "ui.loader_progress", false)
	setOptBool(e.lib, handle, "ui.filename", false)
	setOptBool(e.lib, handle, "ui.hdri_filename", false)
	setOptBool(e.lib, handle, "ui.drop_zone.enable", false)
	setOptBool(e.lib, handle, "ui.notifications.enable", false)
	setOptBool(e.lib, handle, "ui.fps", false)
	setOptBool(e.lib, handle, "ui.metadata", false)
	setOptBool(e.lib, handle, "ui.scene_hierarchy.enable", false)
	setOptString(e.lib, handle, "ui.animation_progress", "none")

	if opts.UpDirection != "" {
		setOptStringRep(e.lib, handle, "scene.up_direction", opts.UpDirection)
	}
	if opts.ColoringMode != "" {
		setOptString(e.lib, handle, "model.coloring", opts.ColoringMode)
	}
	if opts.ColoringField != "" {
		setOptString(e.lib, handle, "model.scivis.field", opts.ColoringField)
	}
	if opts.ColoringArray != "" {
		setOptString(e.lib, handle, "model.scivis.array_name", opts.ColoringArray)
	}
	if opts.PointSprites != "" {
		setOptString(e.lib, handle, "model.point_sprites.type", opts.PointSprites)
		if opts.PointSpritesSize > 0 {
			setOptDouble(e.lib, handle, "model.point_sprites.size", opts.PointSpritesSize)
		}
		setOptBool(e.lib, handle, "model.point_sprites.absolute_size", opts.PointSpritesAbs)
	}
	if opts.PointSize > 0 {
		setOptDouble(e.lib, handle, "render.point_size", opts.PointSize)
	}
	if opts.Volume {
		setOptBool(e.lib, handle, "model.volume.enable", true)
		setOptBool(e.lib, handle, "model.volume.inverse", opts.VolumeInverse)
	}
	e.applyDynamicOptions(opts)
}

func (e *nativeF3DEngine) applyDynamicOptions(opts F3DOptions) {
	handle := e.lib.engineGetOptions(e.engine)
	if handle == 0 {
		return
	}
	bg := opts.Background
	setOptDoubleVec(e.lib, handle, "render.background.color", bg[:])
	setOptBool(e.lib, handle, "render.show_edges", opts.ShowEdges)
	setOptBool(e.lib, handle, "render.grid.enable", opts.Grid)
	if opts.Grid {
		setOptDouble(e.lib, handle, "render.grid.reflection", 0.25)
	}
	setOptBool(e.lib, handle, "ui.axis", opts.Axis)
	setOptBool(e.lib, handle, "render.effect.ambient_occlusion", opts.AmbientOcclusion)
	setOptBool(e.lib, handle, "render.effect.tone_mapping", opts.ToneMapping)
	setOptBool(e.lib, handle, "model.unlit", opts.Unlit)
	setOptBool(e.lib, handle, "scene.camera.orthographic", opts.Orthographic)
	setOptBool(e.lib, handle, "render.hdri.ambient", opts.HDRIAmbient)
	if opts.BackfaceHidden {
		setOptString(e.lib, handle, "render.backface_type", "hidden")
	} else {
		setOptString(e.lib, handle, "render.backface_type", "visible")
	}
	if opts.AntiAliasing != "" {
		setOptString(e.lib, handle, "render.effect.antialiasing.mode", opts.AntiAliasing)
	}
	if opts.Blending != "" {
		setOptString(e.lib, handle, "render.effect.blending.mode", opts.Blending)
	}
	if opts.LightIntensity > 0 {
		setOptDouble(e.lib, handle, "render.light.intensity", opts.LightIntensity)
	}
	if opts.UpDirection != "" && opts.UpDirection != e.curOpts.UpDirection {
		setOptStringRep(e.lib, handle, "scene.up_direction", opts.UpDirection)
		if cam := e.lib.windowGetCamera(e.window); cam != 0 {
			e.lib.cameraResetToBounds(cam, 0.9)
		}
	}
}

func (e *nativeF3DEngine) applyCamera(delta F3DCameraDelta) {
	cam := e.lib.windowGetCamera(e.window)
	if cam == 0 {
		return
	}
	if delta.Reset {
		e.lib.cameraResetToDefault(cam)
		return
	}
	if delta.AzimuthDeg != 0 {
		e.lib.cameraAzimuth(cam, delta.AzimuthDeg)
	}
	if delta.ElevationDeg != 0 {
		e.lib.cameraElevation(cam, delta.ElevationDeg)
	}
	if delta.PanRight != 0 || delta.PanUp != 0 {
		var pos, focal [3]float64
		e.lib.cameraGetPosition(cam, &pos)
		e.lib.cameraGetFocalPoint(cam, &focal)
		dx, dy, dz := pos[0]-focal[0], pos[1]-focal[1], pos[2]-focal[2]
		dist := math.Sqrt(dx*dx + dy*dy + dz*dz)
		if dist < 1e-4 {
			dist = 1.0
		}
		scale := dist * 0.0018
		e.lib.cameraPan(cam, delta.PanRight*scale, delta.PanUp*scale, 0)
	}
	if delta.Dolly > 0 && delta.Dolly != 1.0 {
		if e.curOpts.Orthographic {
			e.lib.cameraZoom(cam, delta.Dolly)
		} else {
			e.lib.cameraDolly(cam, delta.Dolly)
		}
	}
}

func (e *nativeF3DEngine) renderPixels() ([]byte, int, int, error) {
	img := e.lib.windowRenderToImage(e.window, 0)
	if img == 0 {
		return nil, 0, 0, errors.New("F3D render_to_image failed")
	}
	defer e.lib.imageDestroy(img)
	w := int(e.lib.imageGetWidth(img))
	h := int(e.lib.imageGetHeight(img))
	ch := int(e.lib.imageGetChannelCount(img))
	ptr := e.lib.imageGetContent(img)
	if w <= 0 || h <= 0 || (ch != 3 && ch != 4) || ptr == 0 {
		return nil, 0, 0, fmt.Errorf("invalid F3D image buffer: %dx%dx%d", w, h, ch)
	}
	src := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), w*h*ch)
	out := make([]byte, w*h*4)
	rowSrcStride := w * ch
	rowDstStride := w * 4
	// F3D readback uses OpenGL bottom-to-top row order; flip into top-to-bottom RGBA.
	for y := range h {
		srcRow := src[(h-1-y)*rowSrcStride : (h-y)*rowSrcStride]
		dstRow := out[y*rowDstStride : (y+1)*rowDstStride]
		if ch == 4 {
			copy(dstRow, srcRow)
			continue
		}
		for x := range w {
			si := x * 3
			di := x * 4
			dstRow[di] = srcRow[si]
			dstRow[di+1] = srcRow[si+1]
			dstRow[di+2] = srcRow[si+2]
			dstRow[di+3] = 255
		}
	}
	return out, w, h, nil
}

func (e *nativeF3DEngine) readSummary() *F3DSceneSummary {
	summary := &F3DSceneSummary{
		Version: F3DComponents.Version,
		Backend: e.backend,
	}
	var info f3dSceneInfoC
	if e.lib.sceneGetSceneInfo(e.scene, &info) != 0 {
		summary.Actors = int(info.NumberOfActors)
		summary.Points = info.NumberOfPoints
		summary.Cells = info.NumberOfCells
	}
	var nodeCount uint32
	if nodesPtr := e.lib.sceneGetSceneHierarchy(e.scene, &nodeCount); nodesPtr != 0 && nodeCount > 0 {
		nodes := unsafe.Slice((*f3dNodeStateC)(unsafe.Pointer(nodesPtr)), nodeCount)
		summary.Nodes = make([]F3DNode, 0, min(int(nodeCount), 512))
		for i := range min(int(nodeCount), 512) {
			n := nodes[i]
			summary.Nodes = append(summary.Nodes, F3DNode{
				ID:          int(n.ID),
				ParentID:    int(n.ParentID),
				Level:       int(n.Level),
				Label:       readCString(n.Label),
				Visible:     n.Visible != 0,
				HasChildren: n.HasChildren != 0,
			})
		}
		e.lib.sceneDestroySceneHierarchy(nodesPtr, nodeCount)
	}
	if anim := e.lib.sceneGetAnimation(e.scene); anim != 0 {
		animCnt := e.lib.animationCount(anim)
		if animCnt > 0 {
			var nameCnt int32
			if namesPtr := e.lib.animationGetNames(anim, &nameCnt); namesPtr != 0 && nameCnt > 0 {
				ptrs := unsafe.Slice((*uintptr)(unsafe.Pointer(namesPtr)), nameCnt)
				summary.Animations = make([]string, 0, nameCnt)
				for _, p := range ptrs {
					summary.Animations = append(summary.Animations, readCString(p))
				}
				e.lib.animationDestroyStringArray(namesPtr, nameCnt)
			} else {
				for i := range animCnt {
					summary.Animations = append(summary.Animations, fmt.Sprintf("Animation %d", i+1))
				}
			}
			var minT, maxT float64
			e.lib.animationGetTimeRange(anim, &minT, &maxT)
			summary.AnimRange = [2]float64{minT, maxT}
		}
	}
	return summary
}

func clampF3DSize(w, h int) (int, int) {
	if w < 64 {
		w = 64
	}
	if h < 64 {
		h = 64
	}
	if w > 3840 {
		w = 3840
	}
	if h > 2160 {
		h = 2160
	}
	return w, h
}

func cStr(s string) []byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}

func readCString(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	const maxLen = 4096
	buf := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), maxLen)
	for i, ch := range buf {
		if ch == 0 {
			return string(buf[:i])
		}
	}
	return string(buf)
}

func boolToInt32(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

func setOptBool(lib *f3dLib, opts uintptr, name string, v bool) {
	cn := cStr(name)
	lib.optionsSetAsBool(opts, &cn[0], boolToInt32(v))
	runtime.KeepAlive(cn)
}

func setOptDouble(lib *f3dLib, opts uintptr, name string, v float64) {
	cn := cStr(name)
	lib.optionsSetAsDouble(opts, &cn[0], v)
	runtime.KeepAlive(cn)
}

func setOptString(lib *f3dLib, opts uintptr, name, v string) {
	cn, cv := cStr(name), cStr(v)
	lib.optionsSetAsString(opts, &cn[0], &cv[0])
	runtime.KeepAlive(cn)
	runtime.KeepAlive(cv)
}

func setOptStringRep(lib *f3dLib, opts uintptr, name, v string) {
	cn, cv := cStr(name), cStr(v)
	lib.optionsSetAsStringRep(opts, &cn[0], &cv[0])
	runtime.KeepAlive(cn)
	runtime.KeepAlive(cv)
}

func setOptDoubleVec(lib *f3dLib, opts uintptr, name string, vals []float64) {
	if len(vals) == 0 {
		return
	}
	cn := cStr(name)
	lib.optionsSetAsDoubleVector(opts, &cn[0], &vals[0], uintptr(len(vals)))
	runtime.KeepAlive(cn)
	runtime.KeepAlive(vals)
}

func setOptIntVec(lib *f3dLib, opts uintptr, name string, vals []int32) {
	if len(vals) == 0 {
		return
	}
	cn := cStr(name)
	lib.optionsSetAsIntVector(opts, &cn[0], &vals[0], uintptr(len(vals)))
	runtime.KeepAlive(cn)
	runtime.KeepAlive(vals)
}
