//go:build windows

package associations

import (
	"os"
	"runtime"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func TestFreeViewHandler(t *testing.T) {
	const id = "io.github.oubigfa.freeview.File.test"
	for _, tt := range []struct {
		actual, registered string
		want               bool
	}{
		{id, id, true}, {`Applications\FreeView.EXE`, "", true},
		{"", "", false}, {"FreeView", id, false}, {"Photos", id, false},
	} {
		if freeViewHandler(tt.actual, tt.registered) != tt.want {
			t.Errorf("unexpected identity for %q with %q", tt.actual, tt.registered)
		}
	}
	for _, invalid := range []string{"", ".", "png", ".jpg.png", `.jpg\x`, ".bad\x00"} {
		if ok, err := ChooseDefault(0, invalid); ok || err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
}

// Opt-in native check. Acquire the actual COM interface without showing
// a dialog or changing a file association on the test machine.
func TestInstalledPicker(t *testing.T) {
	if os.Getenv("FREEVIEW_TEST_PICKER") != "1" {
		t.Skip("requires a desktop Windows installation")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(windows.S_FALSE) {
		t.Fatal(err)
	}
	defer windows.CoUninitialize()
	l, err := newLauncher()
	if err != nil {
		t.Fatal(err)
	}
	l.release()
	for _, ext := range []string{".jpg", ".png", ".webp"} {
		id := queryString(ext, assocProgID)
		ours := readDefault(registry.CURRENT_USER, capabilities+`\FileAssociations`, ext)
		t.Logf("%s effective=%q FreeView=%t", ext, id, freeViewHandler(id, ours))
	}
}

func TestApplicationFromCommand(t *testing.T) {
	for _, test := range []struct {
		command, want string
	}{
		{`"Program Files\Photos\Photos.exe" "%1"`, "Photos"},
		{`Tools\Viewer.EXE /open "%1"`, "Viewer"},
		{`"%ProgramFiles%\App\App.exe" "%1"`, ""},
		{"", ""},
	} {
		if got := applicationFromCommand(test.command); got != test.want {
			t.Errorf("applicationFromCommand(%q) = %q, want %q", test.command, got, test.want)
		}
	}
}
