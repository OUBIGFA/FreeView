//go:build !windows

package imageconversion

import "errors"

func State() (Status, error) { return Status{}, errors.ErrUnsupported }
func SetEnabled(bool) error  { return errors.ErrUnsupported }
