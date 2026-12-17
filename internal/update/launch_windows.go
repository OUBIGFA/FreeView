//go:build windows

package update

import (
	"os/exec"
	"syscall"
)

const (
	createNewProcessGroup = 0x00000200
	detachedProcess       = 0x00000008
	createBreakawayJob    = 0x01000000
)

// configureDetachedInstaller detaches the installer from FreeView's console,
// process group, and stdin/stdout pipes so FreeView can exit immediately after
// spawning it and release all locks on FreeView.exe.
func configureDetachedInstaller(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNewProcessGroup | detachedProcess,
	}
}
