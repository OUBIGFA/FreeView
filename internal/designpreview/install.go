package designpreview

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Enabled describes the user's FreeView extension, independently of the
// effective provider that Windows selects or a standalone upstream install.
type Status struct {
	Enabled, Changed bool
	Formats          []string
	Ghostscript      string
}

var Formats = []string{"AI", "PSD", "PSB", "EPS", "PDF", "SVG"}
var ErrCanceled = errors.New("installation canceled")

// GhostscriptPath also honors custom installs. The worker passes the resolved
// path explicitly because upstream otherwise searches only its conventional paths.
func GhostscriptPath() string {
	if p := os.Getenv("GS_PROG"); regular(p) {
		return p
	}
	for _, exe := range []string{"gswin64c.exe", "gswin32c.exe"} {
		if p, err := exec.LookPath(exe); err == nil {
			return p
		}
	}
	var found []string
	for _, root := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")} {
		if root == "" {
			continue
		}
		for _, exe := range []string{"gswin64c.exe", "gswin32c.exe"} {
			matches, _ := filepath.Glob(filepath.Join(root, "gs", "gs*", "bin", exe))
			found = append(found, matches...)
		}
	}
	slices.Sort(found)
	if len(found) > 0 {
		return found[len(found)-1]
	}
	return ""
}

func regular(path string) bool { f, err := os.Stat(path); return err == nil && f.Mode().IsRegular() }

// Download verifies both size and SHA-256 before exposing a runnable installer.
// It is called only from the explicit Ghostscript install button.
func Download(ctx context.Context, client *http.Client, artifact Artifact, dir string) (string, error) {
	if filepath.Base(artifact.Name) != artifact.Name || artifact.Size <= 0 {
		return "", errors.New("invalid component manifest")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, artifact.Name)
	if Verify(path, artifact) == nil {
		return path, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, artifact.URL, nil)
	if err != nil {
		return "", err
	}
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download: %s", response.Status)
	}
	f, err := os.CreateTemp(dir, ".component-*.tmp")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(response.Body, artifact.Size+1))
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	if n != artifact.Size || !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), artifact.SHA256) {
		return "", errors.New("component download checksum mismatch")
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}
