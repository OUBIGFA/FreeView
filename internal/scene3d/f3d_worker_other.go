//go:build !windows

package scene3d

import (
	"errors"
	"os/exec"
)

// RunF3DWorker is only supported on Windows.
func RunF3DWorker() error {
	return errors.New("F3D worker is only supported on Windows")
}

func hideF3DWorker(*exec.Cmd) {}
