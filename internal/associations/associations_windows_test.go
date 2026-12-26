//go:build windows

package associations

import "testing"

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
