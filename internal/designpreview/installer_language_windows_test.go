//go:build windows

package designpreview

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestShellInstallerUsesWindowsDisplayLanguage(t *testing.T) {
	dir := installerFixture(t)
	// All Chinese Windows locales use the bundled Simplified Chinese UI;
	// the application's own language does not participate in this decision.
	for _, language := range []uint16{0x0804, 0x0404, 0x0c04, 0x1004, 0x1404, 0x7804} {
		cache := t.TempDir()
		args, err := shellInstallerArgs(dir, cache, language, false)
		want := []string{"/i", filepath.Join(cache, "FreeView", "components", Components.ChineseTransform.SHA256, Components.MSI.Name), "/norestart"}
		if err != nil || !slices.Equal(args, want) {
			t.Fatalf("Chinese locale %04x: %v, %v", language, args, err)
		}
		assertChineseInstaller(t, args[1])
	}
	for _, language := range []uint16{0x0409, 0x0809, 0x0411, 0x0407, 0x040c, 0} {
		args, err := shellInstallerArgs(dir, t.TempDir(), language, false)
		want := []string{"/i", filepath.Join(dir, Components.MSI.Name), "/norestart"}
		if err != nil || !slices.Equal(args, want) {
			t.Fatalf("non-Chinese locale %04x: %v, %v", language, args, err)
		}
	}
	for _, language := range []uint16{0x0804, 0x0409} {
		args, err := shellInstallerArgs(dir, t.TempDir(), language, true)
		if err != nil || args[len(args)-1] != "REINSTALLMODE=vomus" {
			t.Fatalf("maintenance must use the selected language's source: %v %v", args, err)
		}
	}
}

func assertChineseInstaller(t *testing.T, path string) {
	t.Helper()
	var db, view, row uint32
	check := func(code uintptr) {
		t.Helper()
		if code != 0 {
			t.Fatalf("MSI read failed: %d", code)
		}
	}
	code, _, _ := msi.NewProc("MsiOpenDatabaseW").Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(path))), 0, uintptr(unsafe.Pointer(&db)))
	check(code)
	defer msi.NewProc("MsiCloseHandle").Call(uintptr(db))
	query := "SELECT `Text` FROM `Control` WHERE `Dialog_`='FormatsDlg' AND `Control`='PDF'"
	code, _, _ = msi.NewProc("MsiDatabaseOpenViewW").Call(uintptr(db), uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(query))), uintptr(unsafe.Pointer(&view)))
	check(code)
	defer msi.NewProc("MsiCloseHandle").Call(uintptr(view))
	code, _, _ = msi.NewProc("MsiViewExecute").Call(uintptr(view), 0)
	check(code)
	code, _, _ = msi.NewProc("MsiViewFetch").Call(uintptr(view), uintptr(unsafe.Pointer(&row)))
	check(code)
	defer msi.NewProc("MsiCloseHandle").Call(uintptr(row))
	var text [128]uint16
	size := uint32(len(text))
	code, _, _ = msi.NewProc("MsiRecordGetStringW").Call(uintptr(row), 1, uintptr(unsafe.Pointer(&text[0])), uintptr(unsafe.Pointer(&size)))
	check(code)
	if got := windows.UTF16ToString(text[:]); got != "PDF（仅缩略图）" {
		t.Fatalf("translated label = %q", got)
	}
}

func TestChineseInstallerRejectsDamagedTranslation(t *testing.T) {
	dir := t.TempDir()
	source := installerFixture(t)
	data, err := os.ReadFile(filepath.Join(source, Components.MSI.Name))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, Components.MSI.Name), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := shellInstallerArgs(dir, t.TempDir(), 0x0804, false); err == nil {
		t.Fatal("missing translation accepted")
	}
	if err := os.WriteFile(filepath.Join(dir, "zh-CN.mst"), []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := shellInstallerArgs(dir, t.TempDir(), 0x0804, false); err == nil {
		t.Fatal("damaged translation passed to Windows Installer")
	}
}

func installerFixture(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	dir := filepath.Join(filepath.Dir(file), "..", "..", ".local", "design-preview", Components.Version)
	if _, err := os.Stat(filepath.Join(dir, Components.MSI.Name)); err != nil {
		t.Skip("requires cached MSI from tools/prepare_design_preview.py")
	}
	// The generated translation lives beside its reproducible build inputs.
	target := t.TempDir()
	for _, name := range []string{Components.MSI.Name, Components.ChineseTransform.Name} {
		path := filepath.Join(dir, name)
		if name == Components.ChineseTransform.Name {
			path = filepath.Join(dir, "localization", name)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(target, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return target
}
