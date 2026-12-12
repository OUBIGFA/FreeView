//go:build windows

package imageconversion

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

//go:embed package.ps1
var packageScript string

func powershell() (string, error) {
	dir, err := windows.GetSystemDirectory()
	return filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe"), err
}

// Encode fixed code and separately quoted data; apostrophes in an installation
// path must never turn into PowerShell statements, especially during elevation.
func scriptArgument(operation, path, sid string) string {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	script := "& {\n" + packageScript + "\n} " + quote(operation) + " " + quote(path) + " " + quote(sid)
	u := utf16.Encode([]rune(script))
	b := make([]byte, len(u)*2)
	for i, word := range u {
		binary.LittleEndian.PutUint16(b[i*2:], word)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func State() (Status, error) {
	if windows.RtlGetVersion().BuildNumber < 22000 {
		return Status{}, fmt.Errorf("Windows 11 is required")
	}
	file, err := powershell()
	if err != nil {
		return Status{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, file, "-NoProfile", "-NonInteractive", "-EncodedCommand", scriptArgument("status", "", ""))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	data, err := cmd.Output()
	if err != nil {
		if failure, ok := err.(*exec.ExitError); ok {
			data = failure.Stderr
		}
		return Status{}, fmt.Errorf("query image conversion: %w: %s", err, strings.TrimSpace(string(data)))
	}
	status, err := parseStatus(data)
	if err != nil {
		return Status{}, err
	}
	bundle, err := bundledPackage()
	if err != nil {
		return Status{}, err
	}
	return markOutdated(status, bundle)
}

// bundledPackage is the component the FreeView installer puts beside the app.
func bundledPackage() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(executable), "image-conversion", "FreeView.ImageConversion.msix"), nil
}

// SetEnabled is called only by the settings switch and its update button;
// enabling over an outdated registration replaces it with the bundled build.
// The system package owns its binaries so updating/removing the viewer cannot
// leave a dangling Explorer DLL.
func SetEnabled(enabled bool) error {
	operation, path := "disable", ""
	if enabled {
		operation = "enable"
		var err error
		if path, err = bundledPackage(); err != nil {
			return err
		}
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("image conversion component is missing: %w", err)
		}
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	file, err := powershell()
	if err != nil {
		return err
	}
	args := []string{"-NoProfile", "-NonInteractive", "-EncodedCommand", scriptArgument(operation, path, user.User.Sid.String())}
	if enabled {
		if err := elevated(file, args); err != nil {
			return err
		}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, file, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
		if output, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("remove image conversion: %w: %s", err, strings.TrimSpace(string(output)))
		}
	}
	state, err := State()
	if err != nil {
		return err
	}
	if enabled && (!state.Ready || state.Outdated) || !enabled && state.Installed {
		return fmt.Errorf("Windows did not apply the image conversion change")
	}
	return nil
}

func elevated(file string, args []string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(windows.S_FALSE) {
		return err
	}
	defer windows.CoUninitialize()
	var info struct {
		Size, Mask                        uint32
		Window                            windows.Handle
		Verb, File, Parameters, Directory *uint16
		Show                              int32
		Instance, IDList                  uintptr
		Class                             *uint16
		ClassKey                          windows.Handle
		HotKey                            uint32
		Icon, Process                     windows.Handle
	}
	info.Size, info.Mask = uint32(unsafe.Sizeof(info)), 0x40|0x100
	info.Verb = windows.StringToUTF16Ptr("runas")
	info.File = windows.StringToUTF16Ptr(file)
	info.Parameters = windows.StringToUTF16Ptr(windows.ComposeCommandLine(args))
	info.Show = windows.SW_HIDE
	ok, _, err := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		if err == windows.ERROR_CANCELLED {
			return ErrCanceled
		}
		return err
	}
	if info.Process == 0 {
		return fmt.Errorf("Windows returned no component installer process")
	}
	defer windows.CloseHandle(info.Process)
	if _, err := windows.WaitForSingleObject(info.Process, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.Process, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("Windows could not register image conversion (0x%08X)", code)
	}
	return nil
}
