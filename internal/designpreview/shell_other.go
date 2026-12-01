//go:build !windows

package designpreview

import "errors"

func InspectShell() (ShellState, error) { return ShellState{}, errors.ErrUnsupported }
func SetOverlay(string, bool) error     { return errors.ErrUnsupported }
func RestoreOverlay(string) error       { return errors.ErrUnsupported }
