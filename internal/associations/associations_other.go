//go:build !windows

package associations

import "errors"

// Snapshot keeps non-Windows builds and package tests deterministic. FreeView
// currently targets Windows, where the registry-backed implementation is used.
func Snapshot(extensions []string) []Entry {
	return snapshot(extensions, nil)
}

func registered() bool { return false }

func ChooseDefault(owner uintptr, ext string) (bool, error) {
	return false, errors.ErrUnsupported
}
