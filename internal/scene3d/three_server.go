package scene3d

import (
	"embed"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/core"
)

//go:embed three_viewer/index.html three_viewer/viewer.js three_viewer/loaders_cad.js three_viewer/loaders_sci.js
var threeViewerFS embed.FS

const (
	ThreeScheme    = "freeview3d"
	ThreeAppOrigin = "freeview3d://app"
	ThreeIndexURL  = "freeview3d://app/index.html"
)

type registeredModel struct {
	filePath    string
	baseDir     string
	fileName    string
	archiveData []byte
}

// ThreeAssetStore serves the embedded Three.js viewer HTML/JS, the bundled
// Three.js runtime modules, and the active 3D model (plus sibling textures,
// .bin, and .mtl files inside the model's directory) on the same custom-scheme
// origin (freeview3d://app/...).
type ThreeAssetStore struct {
	mu           sync.RWMutex
	nextID       atomic.Uint64
	activeID     uint64
	models       map[uint64]registeredModel
	runtimeCache map[string][]byte
	threeDir     string
}

// NewThreeAssetStore creates a store backed by runtimeDir (or ThreeDirectory()
// when empty).
func NewThreeAssetStore(runtimeDir string) *ThreeAssetStore {
	return &ThreeAssetStore{
		models:       make(map[uint64]registeredModel),
		runtimeCache: make(map[string][]byte),
		threeDir:     runtimeDir,
	}
}

// Register exposes sc under a fresh unique URL token and returns the token and
// same-origin model URL. Earlier tokens are pruned so only the active model's
// directory remains accessible.
func (s *ThreeAssetStore) Register(sc *Scene) (uint64, string) {
	token := s.nextID.Add(1)
	fileName := filepath.Base(sc.ThreePath)
	if fileName == "" || fileName == "." || fileName == string(filepath.Separator) {
		fileName = "model.glb"
	}
	entry := registeredModel{
		filePath:    sc.ThreePath,
		fileName:    fileName,
		archiveData: sc.ThreeData,
	}
	if len(sc.ThreeData) == 0 && sc.ThreePath != "" {
		if abs, err := filepath.Abs(sc.ThreePath); err == nil {
			entry.filePath = abs
			entry.baseDir = filepath.Dir(abs)
		} else {
			entry.baseDir = filepath.Dir(sc.ThreePath)
		}
	}
	s.mu.Lock()
	s.models = map[uint64]registeredModel{token: entry}
	s.activeID = token
	s.mu.Unlock()
	encoded := url.PathEscape(fileName)
	return token, ThreeAppOrigin + "/model/" + strconv.FormatUint(token, 10) + "/" + encoded
}

// Clear removes any currently exposed model mapping.
func (s *ThreeAssetStore) Clear() {
	s.mu.Lock()
	s.models = make(map[uint64]registeredModel)
	s.activeID = 0
	s.mu.Unlock()
}

// Serve handles WebView2 custom scheme requests for freeview3d://app/...
func (s *ThreeAssetStore) Serve(req *core.WebSchemeRequest) *core.WebSchemeResponse {
	if req == nil || (req.Method != "" && req.Method != "GET" && req.Method != "HEAD") {
		return &core.WebSchemeResponse{Status: 405, Headers: map[string]string{"Allow": "GET, HEAD"}}
	}
	u, err := url.Parse(req.URL)
	if err != nil || !strings.EqualFold(u.Scheme, ThreeScheme) || !strings.EqualFold(u.Host, "app") {
		return &core.WebSchemeResponse{Status: 404}
	}
	rawPath := u.Path
	if rawPath == "" || rawPath == "/" {
		rawPath = "/index.html"
	}
	clean := path.Clean("/" + rawPath)
	switch {
	case clean == "/index.html":
		return s.serveEmbedded("three_viewer/index.html", "text/html; charset=utf-8")
	case clean == "/viewer.js":
		return s.serveEmbedded("three_viewer/viewer.js", "text/javascript; charset=utf-8")
	case clean == "/loaders_cad.js":
		return s.serveEmbedded("three_viewer/loaders_cad.js", "text/javascript; charset=utf-8")
	case clean == "/loaders_sci.js":
		return s.serveEmbedded("three_viewer/loaders_sci.js", "text/javascript; charset=utf-8")
	case strings.HasPrefix(clean, "/three/"):
		return s.serveThreeRuntime(strings.TrimPrefix(clean, "/three/"))
	case strings.HasPrefix(clean, "/model/"):
		return s.serveModelFile(strings.TrimPrefix(clean, "/model/"), req.Method == "HEAD")
	default:
		return &core.WebSchemeResponse{Status: 404}
	}
}

func (s *ThreeAssetStore) serveEmbedded(name, contentType string) *core.WebSchemeResponse {
	data, err := threeViewerFS.ReadFile(name)
	if err != nil {
		return &core.WebSchemeResponse{Status: 404}
	}
	return &core.WebSchemeResponse{
		Status: 200,
		Headers: map[string]string{
			"Content-Type":  contentType,
			"Cache-Control": "no-store",
		},
		Body: data,
	}
}

func (s *ThreeAssetStore) serveThreeRuntime(rel string) *core.WebSchemeResponse {
	dir := s.threeDir
	if dir == "" {
		dir = ThreeDirectory()
	}
	if dir == "" {
		return &core.WebSchemeResponse{Status: 404}
	}
	target, ok := safeJoin(dir, rel)
	if !ok {
		return &core.WebSchemeResponse{Status: 403}
	}
	s.mu.RLock()
	data, cached := s.runtimeCache[target]
	s.mu.RUnlock()
	if !cached {
		var err error
		data, err = os.ReadFile(target)
		if err != nil {
			return &core.WebSchemeResponse{Status: 404}
		}
		if len(data) <= 8<<20 {
			s.mu.Lock()
			if s.runtimeCache == nil {
				s.runtimeCache = make(map[string][]byte)
			}
			s.runtimeCache[target] = data
			s.mu.Unlock()
		}
	}
	return &core.WebSchemeResponse{
		Status: 200,
		Headers: map[string]string{
			"Content-Type":  mimeForPath(target),
			"Cache-Control": "public, max-age=3600",
		},
		Body: data,
	}
}

func (s *ThreeAssetStore) serveModelFile(rest string, headOnly bool) *core.WebSchemeResponse {
	tokStr, rel, ok := strings.Cut(rest, "/")
	if !ok || rel == "" {
		return &core.WebSchemeResponse{Status: 404}
	}
	token, err := strconv.ParseUint(tokStr, 10, 64)
	if err != nil {
		return &core.WebSchemeResponse{Status: 404}
	}
	s.mu.RLock()
	entry, exists := s.models[token]
	s.mu.RUnlock()
	if !exists {
		return &core.WebSchemeResponse{Status: 404}
	}
	if len(entry.archiveData) > 0 {
		if rel == entry.fileName || strings.EqualFold(path.Base(rel), entry.fileName) {
			body := entry.archiveData
			if headOnly {
				body = nil
			}
			return &core.WebSchemeResponse{
				Status: 200,
				Headers: map[string]string{
					"Content-Type":   mimeForPath(entry.fileName),
					"Content-Length": strconv.Itoa(len(entry.archiveData)),
					"Cache-Control":  "no-store",
				},
				Body: body,
			}
		}
		return &core.WebSchemeResponse{Status: 404}
	}
	if entry.baseDir == "" {
		return &core.WebSchemeResponse{Status: 404}
	}
	target, ok := safeJoin(entry.baseDir, rel)
	if !ok {
		return &core.WebSchemeResponse{Status: 403}
	}
	if headOnly {
		fi, err := os.Stat(target)
		if err != nil || !fi.Mode().IsRegular() {
			return &core.WebSchemeResponse{Status: 404}
		}
		return &core.WebSchemeResponse{
			Status: 200,
			Headers: map[string]string{
				"Content-Type":   mimeForPath(target),
				"Content-Length": strconv.FormatInt(fi.Size(), 10),
				"Cache-Control":  "no-store",
			},
		}
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return &core.WebSchemeResponse{Status: 404}
	}
	return &core.WebSchemeResponse{
		Status: 200,
		Headers: map[string]string{
			"Content-Type":   mimeForPath(target),
			"Content-Length": strconv.Itoa(len(data)),
			"Cache-Control":  "no-store",
		},
		Body: data,
	}
}

// safeJoin joins a slash-separated relative URL path under baseDir and rejects
// absolute paths or parent-directory escapes.
func safeJoin(baseDir, rel string) (string, bool) {
	if rel == "" || strings.Contains(rel, "\x00") || strings.Contains(rel, "\\") {
		return "", false
	}
	cleaned := path.Clean("/" + rel)
	trimmed := strings.TrimPrefix(cleaned, "/")
	if trimmed == "" || trimmed == "." || strings.HasPrefix(trimmed, "..") {
		return "", false
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", false
	}
	candidate := filepath.Join(absBase, filepath.FromSlash(trimmed))
	relCheck, err := filepath.Rel(absBase, candidate)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) || filepath.IsAbs(relCheck) {
		return "", false
	}
	return candidate, true
}

func mimeForPath(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".gltf":
		return "application/json; charset=utf-8"
	case ".wasm":
		return "application/wasm"
	case ".glb":
		return "model/gltf-binary"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".svg":
		return "image/svg+xml"
	case ".ktx2":
		return "image/ktx2"
	case ".dds":
		return "image/vnd-ms.dds"
	case ".tga":
		return "image/x-tga"
	case ".tif", ".tiff":
		return "image/tiff"
	case ".hdr":
		return "image/vnd.radiance"
	case ".exr":
		return "image/x-exr"
	case ".tza":
		return "application/octet-stream"
	case ".xml", ".dae", ".amf", ".gml", ".vtp", ".vtu", ".vti", ".vtr", ".vts", ".vtm":
		return "application/xml; charset=utf-8"
	case ".txt", ".obj", ".mtl", ".usda", ".wrl", ".vrml", ".xyz", ".pcd", ".vtk", ".off", ".pts", ".ptx", ".dxf", ".ifc", ".step", ".stp", ".stpnc", ".p21", ".210", ".iges", ".igs", ".brep", ".nhdr", ".mhd", ".md":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}
