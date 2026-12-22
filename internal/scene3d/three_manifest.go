package scene3d

import (
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

//go:embed three_components.json
var threeManifestJSON []byte

// ErrThreeMissing reports that the bundled Three.js runtime directory was not found.
var ErrThreeMissing = errors.New("bundled Three.js 3D engine not found")

// ThreeArchive describes the pinned official Three.js npm release package.
type ThreeArchive struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// ThreeAddon describes a pinned offline rendering addon bundled alongside Three.js
// (such as three-gpu-pathtracer, three-mesh-bvh, oidn-webgpu, and OIDN weights).
type ThreeAddon struct {
	Name            string       `json:"name"`
	Version         string       `json:"version"`
	Repository      string       `json:"repository"`
	License         string       `json:"license"`
	Kind            string       `json:"kind"`
	RootDir         string       `json:"rootDir,omitempty"`
	TargetDir       string       `json:"targetDir,omitempty"`
	TargetPath      string       `json:"targetPath,omitempty"`
	Archive         ThreeArchive `json:"archive"`
	Files           []string     `json:"files,omitempty"`
	IncludePrefixes []string     `json:"includePrefixes,omitempty"`
	ExcludePatterns []string     `json:"excludePatterns,omitempty"`
}

// ThreeManifest records the pinned upstream Three.js release metadata.
type ThreeManifest struct {
	Version       string       `json:"version"`
	Release       string       `json:"release"`
	Repository    string       `json:"repository"`
	License       string       `json:"license"`
	Archive       ThreeArchive `json:"archive"`
	RootDir       string       `json:"rootDir"`
	RuntimeFiles  []string     `json:"runtimeFiles"`
	Addons        []ThreeAddon `json:"addons"`
	RequiredFiles []string     `json:"requiredFiles"`
}

// ThreeComponents is the pinned Three.js runtime manifest embedded at build time.
var ThreeComponents = func() ThreeManifest {
	var manifest ThreeManifest
	if err := json.Unmarshal(threeManifestJSON, &manifest); err != nil {
		panic("scene3d: invalid three_components.json: " + err.Error())
	}
	return manifest
}()

// ThreeDirectory locates the prepared Three.js runtime directory containing
// build/three.module.js and examples/jsm/loaders/, or returns "" when absent.
func ThreeDirectory() string {
	if envDir := os.Getenv("FREEVIEW_THREE_DIR"); envDir != "" {
		if validThreeDir(envDir) {
			return envDir
		}
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		if cand := filepath.Join(exeDir, "three"); validThreeDir(cand) {
			return cand
		}
		if cand := findLocalThree(exeDir); cand != "" {
			return cand
		}
	}
	if wd, err := os.Getwd(); err == nil {
		if cand := findLocalThree(wd); cand != "" {
			return cand
		}
	}
	return ""
}

// ThreeAvailable reports whether the bundled Three.js runtime files exist on disk.
func ThreeAvailable() bool { return ThreeDirectory() != "" }

func findLocalThree(start string) string {
	dir := start
	for range 8 {
		cand := filepath.Join(dir, ".local", "three", ThreeComponents.Version, "runtime")
		if validThreeDir(cand) {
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

func validThreeDir(dir string) bool {
	if dir == "" {
		return false
	}
	for _, rel := range ThreeComponents.RequiredFiles {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil || info.IsDir() {
			return false
		}
	}
	return true
}
