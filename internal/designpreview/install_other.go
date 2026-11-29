//go:build !windows

package designpreview

import (
	"errors"
	"os/exec"
)

func hideWorker(cmd *exec.Cmd)             {}
func containWorker() error                 { return errors.ErrUnsupported }
func State() (Status, error)               { return Status{}, errors.ErrUnsupported }
func InstallShell() error                  { return errors.ErrUnsupported }
func UninstallShell() error                { return errors.ErrUnsupported }
func InstallGhostscript(path string) error { return errors.ErrUnsupported }
