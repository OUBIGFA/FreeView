package imageedit

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"

	"golang.org/x/sys/windows"
)

// nsgo builds the installer with -trimpath. Only untrimmed development
// builds and tests can locate the prepared CLI from the source file.
// Never search PATH or the directory of the image being edited.
func finPNGPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	bundled := filepath.Join(filepath.Dir(exe), "image-conversion", "finpng.exe")
	if _, file, _, ok := runtime.Caller(0); ok && filepath.IsAbs(file) {
		if _, err := os.Stat(bundled); os.IsNotExist(err) {
			return filepath.Join(filepath.Dir(file), "..", "..", ".local", "image-conversion", "build", "finpng.exe"), nil
		}
	}
	return bundled, nil
}

func encodePNG(src *image.RGBA) ([]byte, error) {
	engine, err := finPNGPath()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "FreeView-PNG-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(dir)
	input := filepath.Join(dir, "input.png")
	result := filepath.Join(dir, "result.png")
	f, err := os.Create(input)
	if err != nil {
		return nil, err
	}
	defer os.Remove(input)
	// Stream the uncompressed raster to disk. FinPNG takes PNG as input.
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	err = enc.Encode(f, src)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	defer os.Remove(result)
	cmd := exec.Command(engine, "-o2", "--verify", "--quiet", "input.png", "--out", "result.png")
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW | windows.BELOW_NORMAL_PRIORITY_CLASS}
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("FinPNG: %w", err)
	}
	return os.ReadFile(result)
}
