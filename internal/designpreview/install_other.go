//go:build !windows

package designpreview

import (
	"errors"
	"os/exec"
)

func hideWorker(cmd *exec.Cmd)             {}
func containWorker() error                 { return errors.ErrUnsupported }
func State() (Status, error)               { return Status{}, errors.ErrUnsupported }
func SetShell(bool, []string) error        { return errors.ErrUnsupported }
func RemoveShell() error                   { return errors.ErrUnsupported }
func InstallGhostscript(path string) error { return errors.ErrUnsupported }
