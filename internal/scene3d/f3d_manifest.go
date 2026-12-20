package scene3d

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
)

//go:embed f3d_components.json
var f3dManifestJSON []byte

// F3DArchive describes the pinned official F3D Windows release package.
type F3DArchive struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// F3DManifest records the pinned upstream F3D release metadata.
type F3DManifest struct {
	Upstream      string     `json:"upstream"`
	Version       string     `json:"version"`
	Tag           string     `json:"tag"`
	License       string     `json:"license"`
	Archive       F3DArchive `json:"archive"`
	RootDir       string     `json:"rootDir"`
	RequiredFiles []string   `json:"requiredFiles"`
}

// F3DComponents is the pinned F3D runtime manifest embedded at build time.
var F3DComponents = func() F3DManifest {
	var manifest F3DManifest
	if err := json.Unmarshal(f3dManifestJSON, &manifest); err != nil {
		panic(err)
	}
	return manifest
}()

// F3DDirectory locates the prepared F3D runtime directory containing
// bin/f3d_c_api.dll and bin/f3d.dll, or returns "" when unavailable.
func F3DDirectory() string {
	if envDir := os.Getenv("FREEVIEW_F3D_DIR"); envDir != "" {
		if validF3DDir(envDir) {
			return envDir
		}
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		if cand := filepath.Join(exeDir, "f3d"); validF3DDir(cand) {
			return cand
		}
		if cand := findLocalF3D(exeDir); cand != "" {
			return cand
		}
	}
	if wd, err := os.Getwd(); err == nil {
		if cand := findLocalF3D(wd); cand != "" {
			return cand
		}
	}
	return ""
}

// F3DAvailable reports whether the F3D runtime DLLs are present on disk.
func F3DAvailable() bool { return F3DDirectory() != "" }

func findLocalF3D(start string) string {
	dir := start
	for range 8 {
		cand := filepath.Join(dir, ".local", "f3d", F3DComponents.Version, "runtime")
		if validF3DDir(cand) {
			return cand
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func validF3DDir(dir string) bool {
	binDir := filepath.Join(dir, "bin")
	for _, name := range []string{"f3d_c_api.dll", "f3d.dll"} {
		fi, err := os.Stat(filepath.Join(binDir, name))
		if err != nil || fi.IsDir() {
			return false
		}
	}
	return true
}
