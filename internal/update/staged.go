package update

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/Masterminds/semver/v3"
)

const stagedManifestName = "staged.json"

// Staged describes a verified installer waiting to install on exit or demand.
type Staged struct {
	Version string `json:"version"`
	File    string `json:"file"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	Path    string `json:"-"`
}

// Stage records path as the verified installer for r and removes superseded
// installers or partial downloads in dir.
func Stage(dir string, r Release, path string) (Staged, error) {
	if dir == "" || r.Version == "" || r.Size <= 0 || r.SHA256 == "" {
		return Staged{}, errors.New("invalid staged release")
	}
	if err := verifyInstallerFile(path, r.Size, r.SHA256); err != nil {
		return Staged{}, err
	}
	file := filepath.Base(path)
	expected := filepath.Join(dir, file)
	if !strings.EqualFold(filepath.Clean(path), filepath.Clean(expected)) {
		return Staged{}, errors.New("staged installer must reside in the updates directory")
	}
	staged := Staged{
		Version: r.Version,
		File:    file,
		SHA256:  strings.ToLower(r.SHA256),
		Size:    r.Size,
		Path:    expected,
	}
	data, err := json.Marshal(staged)
	if err != nil {
		return Staged{}, err
	}
	tmp, err := os.CreateTemp(dir, ".staged-*.tmp")
	if err != nil {
		return Staged{}, err
	}
	tmpName := tmp.Name()
	_, err = tmp.Write(append(data, '\n'))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(tmpName)
		return Staged{}, err
	}
	if err := os.Rename(tmpName, filepath.Join(dir, stagedManifestName)); err != nil {
		os.Remove(tmpName)
		return Staged{}, err
	}
	cleanupOtherVersions(dir, file)
	return staged, nil
}

// LoadStaged returns the staged installer when it is strictly newer than
// currentVersion and still passes size and SHA-256 verification. Already
// applied or invalid entries are cleaned up automatically.
func LoadStaged(dir, currentVersion string) (Staged, bool) {
	if dir == "" || currentVersion == "" {
		return Staged{}, false
	}
	manifestPath := filepath.Join(dir, stagedManifestName)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return Staged{}, false
	}
	var staged Staged
	if err := json.Unmarshal(data, &staged); err != nil || staged.Version == "" || staged.File == "" || filepath.Base(staged.File) != staged.File {
		os.Remove(manifestPath)
		return Staged{}, false
	}
	have, err1 := semver.NewVersion(currentVersion)
	want, err2 := semver.NewVersion(staged.Version)
	if err1 != nil || err2 != nil {
		return Staged{}, false
	}
	staged.Path = filepath.Join(dir, staged.File)
	if !want.GreaterThan(have) {
		os.Remove(manifestPath)
		os.Remove(staged.Path)
		os.Remove(staged.Path + ".part")
		return Staged{}, false
	}
	if err := verifyInstallerFile(staged.Path, staged.Size, staged.SHA256); err != nil {
		os.Remove(manifestPath)
		return Staged{}, false
	}
	return staged, true
}

// ClearStaged removes the staged manifest without deleting a verified file
// that another run may still reuse.
func ClearStaged(dir string) {
	if dir == "" {
		return
	}
	os.Remove(filepath.Join(dir, stagedManifestName))
}

func cleanupOtherVersions(dir, keepFile string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.EqualFold(name, keepFile) || strings.EqualFold(name, stagedManifestName) {
			continue
		}
		lower := strings.ToLower(name)
		if (strings.HasPrefix(lower, "freeview-") && (strings.HasSuffix(lower, ".exe") || strings.HasSuffix(lower, ".exe.part"))) ||
			(strings.HasPrefix(lower, ".freeview-download-") && strings.HasSuffix(lower, ".tmp")) {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}
