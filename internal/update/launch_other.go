//go:build !windows

package update

import "os/exec"

func configureDetachedInstaller(cmd *exec.Cmd) {}
