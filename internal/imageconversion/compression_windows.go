//go:build windows

package imageconversion

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

// settingsKey holds the "compress images when converting" switch. The Explorer
// menu reads the same per-user value each time it is built
// (third_party/iris-image/src/shell/shell_extension.cpp), so changing it needs
// no package reinstall. Tests point it at a private subtree.
var settingsKey = `Software\FreeView\ImageConversion`

const compressValue = "Compress"

// Compression reports the switch. A missing key or value means off, the default.
func Compression() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, settingsKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer k.Close()
	value, _, err := k.GetIntegerValue(compressValue)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return value != 0, err
}

// SetCompression stores the switch for the current user.
func SetCompression(on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, settingsKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	var value uint32
	if on {
		value = 1
	}
	return k.SetDWordValue(compressValue, value)
}
