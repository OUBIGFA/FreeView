//go:build windows

package imageconversion

import (
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

// Uses a private registry subtree so the user's own switch is never touched.
func TestCompressionSwitchDefaultsOff(t *testing.T) {
	old := settingsKey
	path := fmt.Sprintf(`Software\FreeView\Tests\conversion-%d-%d`, os.Getpid(), time.Now().UnixNano())
	settingsKey = path
	t.Cleanup(func() { registry.DeleteKey(registry.CURRENT_USER, path); settingsKey = old })
	if on, err := Compression(); on || err != nil {
		t.Fatalf("missing key read as %v, %v; want off", on, err)
	}
	for _, want := range []bool{true, false} {
		if err := SetCompression(want); err != nil {
			t.Fatal(err)
		}
		if on, err := Compression(); on != want || err != nil {
			t.Fatalf("stored %v, read %v, %v", want, on, err)
		}
	}
}
