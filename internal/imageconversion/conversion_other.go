//go:build !windows

package imageconversion

import "errors"

func State() (Status, error) { return Status{}, errors.ErrUnsupported }
func SetEnabled(bool) error  { return errors.ErrUnsupported }

func Compression() (bool, error) { return false, errors.ErrUnsupported }
func SetCompression(bool) error  { return errors.ErrUnsupported }
