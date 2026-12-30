//go:build !windows

package thumbs

import (
	"errors"
	"image"
)

// File needs the Windows shell; elsewhere it reports errors.ErrUnsupported.
func File(path string, size int) (*image.RGBA, error) {
	return nil, errors.ErrUnsupported
}

// Provider requires the Windows COM runtime.
func Provider(path string, data []byte, size int) (*image.RGBA, error) {
	return nil, errors.ErrUnsupported
}

func ProviderFile(path, file string, size int) (*image.RGBA, error) {
	return nil, errors.ErrUnsupported
}

// TypeIcon needs the Windows shell; elsewhere it reports errors.ErrUnsupported.
func TypeIcon(name string) (*image.RGBA, error) {
	return nil, errors.ErrUnsupported
}
