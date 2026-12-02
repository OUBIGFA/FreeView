//go:build windows

package imageconversion

import (
	"context"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestPackageQueryDoesNotInstall(t *testing.T) {
	before, err := State()
	if err != nil {
		t.Fatal(err)
	}
	after, err := State()
	if err != nil || after != before {
		t.Fatalf("read changed package state: %v %v", after, err)
	}
}

func TestWrongAccountCannotChangePackage(t *testing.T) {
	before, err := State()
	if err != nil {
		t.Fatal(err)
	}
	file, err := powershell()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, file, "-NoProfile", "-NonInteractive", "-EncodedCommand", scriptArgument("disable", "", "S-1-0-0"))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "same Windows account") {
		t.Fatalf("wrong account accepted: %s %v", out, err)
	}
	after, err := State()
	if err != nil || after != before {
		t.Fatalf("rejected action changed package: %v %v", after, err)
	}
}
