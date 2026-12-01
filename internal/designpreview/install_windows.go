//go:build windows

package designpreview

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var msi = windows.NewLazySystemDLL("msi.dll")

func hideWorker(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW | windows.BELOW_NORMAL_PRIORITY_CLASS}
}

// A job owns the worker and any Ghostscript it starts. When cancellation kills
// the worker, Windows closes its last job handle and terminates its children.
func containWorker() error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return err
	}
	if err = windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		windows.CloseHandle(job)
		return err
	}
	// Keep the handle until process exit; closing it here would terminate us.
	return nil
}

func State() (Status, error) {
	status := Status{Ghostscript: GhostscriptPath()}
	upgrade := windows.StringToUTF16Ptr(Components.UpgradeCode)
	var product [39]uint16
	code, _, _ := msi.NewProc("MsiEnumRelatedProductsW").Call(uintptr(unsafe.Pointer(upgrade)), 0, 0, uintptr(unsafe.Pointer(&product[0])))
	if code == 259 {
		return status, nil
	}
	if code != 0 {
		return status, syscall.Errno(code)
	}
	status.Product = windows.UTF16ToString(product[:])
	state, _, _ := msi.NewProc("MsiQueryProductStateW").Call(uintptr(unsafe.Pointer(&product[0])))
	if int32(state) != 5 {
		return status, nil
	}
	status.Installed = true
	var version [128]uint16
	length := uint32(len(version))
	property := windows.StringToUTF16Ptr("VersionString")
	code, _, _ = msi.NewProc("MsiGetProductInfoW").Call(uintptr(unsafe.Pointer(&product[0])), uintptr(unsafe.Pointer(property)), uintptr(unsafe.Pointer(&version[0])), uintptr(unsafe.Pointer(&length)))
	if code != 0 {
		return status, syscall.Errno(code)
	}
	status.Version = windows.UTF16ToString(version[:])
	for _, format := range Formats {
		feature := windows.StringToUTF16Ptr("Handler_" + format)
		state, _, _ = msi.NewProc("MsiQueryFeatureStateW").Call(uintptr(unsafe.Pointer(&product[0])), uintptr(unsafe.Pointer(feature)))
		if int32(state) == 3 {
			status.Formats = append(status.Formats, format)
		}
	}
	return status, nil
}

// InstallShell opens the original format-selection/maintenance UI. Windows
// Installer owns elevation, transaction rollback, upgrades and uninstall.
func InstallShell() error {
	state, err := State()
	if err != nil {
		return err
	}
	if state.Installed && state.Version != Components.Version {
		return fmt.Errorf("ai-psd-thumbnails %s is already installed; manage it in Windows Installed apps", state.Version)
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	// Windows display language, independent of FreeView's language preference.
	language, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage").Call()
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	args, err := shellInstallerArgs(Directory(), cache, uint16(language), state.Installed)
	if err != nil {
		return err
	}
	return runInstaller(filepath.Join(system, "msiexec.exe"), args, false)
}

func shellInstallerArgs(directory, cache string, language uint16, installed bool) ([]string, error) {
	path := filepath.Join(directory, Components.MSI.Name)
	if err := Verify(path, Components.MSI); err != nil {
		return nil, err
	}
	// PRIMARYLANGID removes the regional sublanguage bits; 0x04 is Chinese.
	if language&0x03ff == 0x04 {
		transform := filepath.Join(directory, Components.ChineseTransform.Name)
		if err := Verify(transform, Components.ChineseTransform); err != nil {
			return nil, err
		}
		// Maintenance ignores a new TRANSFORMS argument. Apply the verified
		// text-only transform to a private source copy instead; keep the source
		// for Windows Installer repairs after FreeView itself is uninstalled.
		target := filepath.Join(cache, "FreeView", "components", Components.ChineseTransform.SHA256, Components.MSI.Name)
		if err := translateInstaller(path, transform, target); err != nil {
			return nil, err
		}
		path = target
	}
	args := []string{"/i", path, "/norestart"}
	if installed {
		// Use this UI's source, not the previous language cached by MSI. The
		// normal omus repair modes stay intact; no installation runs until the
		// user confirms the original wizard's chosen operation.
		args = append(args, "REINSTALLMODE=vomus")
	}
	return args, nil
}

func translateInstaller(source, transform, target string) error {
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	if err = os.WriteFile(target, data, 0600); err != nil {
		return err
	}
	var db uint32
	code, _, _ := msi.NewProc("MsiOpenDatabaseW").Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(target))), 1, uintptr(unsafe.Pointer(&db)))
	if code != 0 {
		return syscall.Errno(code)
	}
	defer msi.NewProc("MsiCloseHandle").Call(uintptr(db))
	// MSITRANSFORM_ERROR_CHANGECODEPAGE permits English 1252 -> Chinese 936.
	code, _, _ = msi.NewProc("MsiDatabaseApplyTransformW").Call(uintptr(db), uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(transform))), 32)
	if code != 0 {
		return syscall.Errno(code)
	}
	// A changed MSI needs its own PackageCode; keep ProductCode, version and
	// ProductLanguage unchanged so this is still the same installed component.
	digest := strings.ToUpper(Components.ChineseTransform.SHA256)
	packageCode := fmt.Sprintf("{%s-%s-%s-%s-%s}", digest[:8], digest[8:12], digest[12:16], digest[16:20], digest[20:32])
	var summary uint32
	code, _, _ = msi.NewProc("MsiGetSummaryInformationW").Call(uintptr(db), 0, 1, uintptr(unsafe.Pointer(&summary)))
	if code != 0 {
		return syscall.Errno(code)
	}
	defer msi.NewProc("MsiCloseHandle").Call(uintptr(summary))
	code, _, _ = msi.NewProc("MsiSummaryInfoSetPropertyW").Call(uintptr(summary), 9, 30, 0, 0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(packageCode))))
	if code != 0 {
		return syscall.Errno(code)
	}
	code, _, _ = msi.NewProc("MsiSummaryInfoPersist").Call(uintptr(summary))
	if code != 0 {
		return syscall.Errno(code)
	}
	code, _, _ = msi.NewProc("MsiDatabaseCommit").Call(uintptr(db))
	if code != 0 {
		return syscall.Errno(code)
	}
	return nil
}

func UninstallShell() error {
	state, err := State()
	if err != nil || !state.Installed {
		return err
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	return runInstaller(filepath.Join(system, "msiexec.exe"), []string{"/x", state.Product, "/norestart"}, false)
}

func InstallGhostscript(path string) error {
	if err := Verify(path, Components.Ghostscript); err != nil {
		return err
	}
	// Keep the official wizard visible; the user chooses destination and confirms.
	return runInstaller(path, nil, true)
}

func runInstaller(file string, args []string, elevate bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(windows.S_FALSE) {
		return err
	}
	defer windows.CoUninitialize()
	// SHELLEXECUTEINFOW, SEE_MASK_NOCLOSEPROCESS | SEE_MASK_NOASYNC.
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
	info.Size = uint32(unsafe.Sizeof(info))
	info.Mask = 0x40 | 0x100
	info.Show = windows.SW_SHOWNORMAL
	info.File = windows.StringToUTF16Ptr(file)
	info.Parameters = windows.StringToUTF16Ptr(windows.ComposeCommandLine(args))
	if elevate {
		info.Verb = windows.StringToUTF16Ptr("runas")
	}
	ok, _, err := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return ErrCanceled
		}
		return err
	}
	if info.Process == 0 {
		return errors.New("installer returned no process handle")
	}
	defer windows.CloseHandle(info.Process)
	if _, err = windows.WaitForSingleObject(info.Process, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	if err = windows.GetExitCodeProcess(info.Process, &code); err != nil {
		return err
	}
	switch code {
	case 0, 3010:
		return nil
	case 1602:
		return ErrCanceled
	default:
		return fmt.Errorf("installer exit code %d", code)
	}
}
