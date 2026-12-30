// Package designpreview reuses the pinned ai-psd-thumbnails engine and shell handlers.
// Decoding is isolated in a child process; loading this package has no shell or
// network side effects. The caller owns the opt-in and cancellation policy.
package designpreview

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/OUBIGFA/FreeView/internal/thumbs"
)

//go:embed components.json
var manifestJSON []byte

type Artifact struct {
	Name, URL, SHA256 string
	Size              int64
}
type Manifest struct {
	Version     string
	Files       []Artifact
	Ghostscript Artifact
}

var Components = func() Manifest {
	var m Manifest
	if err := json.Unmarshal(manifestJSON, &m); err != nil {
		panic(err)
	}
	return m
}()

const WorkerArg = "--design-preview-worker"

var ErrMissing = errors.New("the bundled design preview engine is missing or damaged")

// Supports covers every format provided by the upstream engine.
func Supports(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".ai", ".psd", ".psb", ".eps", ".pdf", ".svg":
		return true
	}
	return false
}

func IsPhotoshop(name string) bool {
	ext := filepath.Ext(name)
	return strings.EqualFold(ext, ".psd") || strings.EqualFold(ext, ".psb")
}

// Directory resolves resources beside the program, independently of working directory.
func Directory() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), "design-preview")
}

func Verify(path string, artifact Artifact) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() != artifact.Size {
		return fmt.Errorf("%s: incorrect size", artifact.Name)
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != artifact.SHA256 {
		return fmt.Errorf("%s: SHA-256 mismatch", artifact.Name)
	}
	return nil
}

// Decode starts the same executable in worker mode. A fresh process makes a
// newly installed Ghostscript visible and contains native crashes/timeouts.
func Decode(ctx context.Context, data []byte, size int) (*image.RGBA, error) {
	if size < 1 || size > 4096 || len(data) == 0 || int64(len(data)) > 2<<30 {
		return nil, errors.New("invalid design preview input")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return decode(ctx, exe, data, size)
}

func decode(ctx context.Context, exe string, data []byte, size int) (*image.RGBA, error) {
	return runWorker(ctx, exe, data, size, "")
}

// PhotoshopThumbnail lets the worker seek directly to preview data without
// copying a potentially multi-gigabyte document into the viewer or a pipe.
func PhotoshopThumbnail(ctx context.Context, path string, size int) (*image.RGBA, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return runWorker(ctx, exe, nil, size, path)
}

func runWorker(ctx context.Context, exe string, data []byte, size int, path string) (*image.RGBA, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, WorkerArg, strconv.Itoa(size))
	hideWorker(cmd)
	if path != "" {
		cmd.Args = append(cmd.Args, path)
	} else {
		cmd.Stdin = bytes.NewReader(data)
	}
	// Upstream's development override is deliberately pinned to our bundled PDFium.
	cmd.Env = append(os.Environ(), "PDFIUM_DLL_PATH="+filepath.Join(filepath.Dir(exe), "design-preview"))
	if gs := GhostscriptPath(); gs != "" {
		cmd.Env = append(cmd.Env, "GS_PROG="+gs)
	}
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		if e, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("design preview: %w %s", err, strings.TrimSpace(string(e.Stderr)))
		}
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		return nil, err
	}
	rgba := image.NewRGBA(img.Bounds())
	draw.Draw(rgba, rgba.Rect, img, img.Bounds().Min, draw.Src)
	return rgba, nil
}

// Worker is entered before nsgo creates windows or reads user settings.
func Worker(args []string, input io.Reader, output io.Writer) error {
	if len(args) < 1 || len(args) > 2 || (len(args) == 2 && (!filepath.IsAbs(args[1]) || !IsPhotoshop(args[1]))) {
		return errors.New("invalid design worker arguments")
	}
	size, err := strconv.Atoi(args[0])
	if err != nil || size < 1 || size > 4096 {
		return errors.New("invalid preview size")
	}
	if err := containWorker(); err != nil {
		return err
	}
	if err := verifyEngine(Directory()); err != nil {
		return err
	}
	if len(args) == 2 {
		img, err := thumbs.ProviderFile(filepath.Join(Directory(), shellDLLName), args[1], size)
		if err != nil {
			return err
		}
		return png.Encode(output, img)
	}
	data, err := io.ReadAll(io.LimitReader(input, (2<<30)+1))
	if err != nil {
		return err
	}
	if img := legacyAIThumbnail(data, size); img != nil {
		return png.Encode(output, img)
	}
	img, err := thumbs.Provider(filepath.Join(Directory(), "thumb_viewer.dll"), data, size)
	if err != nil {
		return err
	}
	return png.Encode(output, img)
}

func verifyEngine(dir string) error {
	for _, file := range Components.Files {
		if err := Verify(filepath.Join(dir, file.Name), file); err != nil {
			return fmt.Errorf("%w: %v", ErrMissing, err)
		}
	}
	return nil
}
