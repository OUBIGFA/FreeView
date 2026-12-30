//go:build windows

package designpreview

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestBundledShellFormatSelectionAndRestore(t *testing.T) {
	root := overlayFixture(t).root
	dir := t.TempDir()
	before, err := shellStatus(root)
	if err != nil || before.Enabled || !slices.Equal(before.Formats, Formats) {
		t.Fatal(before, err)
	}
	change := func(on bool, formats ...string) {
		t.Helper()
		if err := applyShell(root, dir, on, formats, false); err != nil {
			t.Fatal(err)
		}
		s, err := shellStatus(root)
		if err != nil || s.Enabled != on || s.Changed || !slices.Equal(s.Formats, formats) {
			t.Fatal(s, err)
		}
	}
	const path = `Software\Classes\SystemFileAssociations\.psd\ShellEx\` + thumbnailIID
	k, _, err := registry.CreateKey(root, path, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if err = k.SetExpandStringValue("", "original"); err != nil {
		t.Fatal(err)
	}
	change(false, "PSD", "PDF")
	if registryText(root, path, "") != "original" {
		t.Fatal("preselection changed a handler")
	}
	change(true, "PSD", "PDF")
	if registryText(root, path, "") != thumbClass || registryText(root, previewList, previewClass) != "FreeView" {
		t.Fatal("missing classes")
	}
	if registryText(root, `Software\Classes\CLSID\`+previewClass+`\InprocServer32`, "") != filepath.Join(dir, shellDLLName) {
		t.Fatal("wrong DLL")
	}
	change(true, "PDF")
	if value, kind, err := k.GetStringValue(""); err != nil || kind != registry.EXPAND_SZ || value != "original" {
		t.Fatal(value, kind, err)
	}
	if registryText(root, previewList, previewClass) != "" {
		t.Fatal("PDF registered preview handler")
	}
	change(true, Formats...)
	if err = k.SetStringValue("", "another app"); err != nil {
		t.Fatal(err)
	}
	if status, err := shellStatus(root); err != nil || !status.Changed {
		t.Fatal(status, err)
	}
	change(false, Formats...)
	if registryText(root, path, "") != "another app" {
		t.Fatal("overwrote external change")
	}
	for _, class := range []string{previewClass, thumbClass} {
		if _, err := registry.OpenKey(root, `Software\Classes\CLSID\`+class, registry.READ); !errors.Is(err, registry.ErrNotExist) {
			t.Fatal("orphan class", class, err)
		}
	}
}

func TestShellUninstallAndRollback(t *testing.T) {
	root := overlayFixture(t).root
	dir := t.TempDir()
	const pdf = `Software\Classes\SystemFileAssociations\.pdf\ShellEx\` + thumbnailIID
	const svg = `Software\Classes\SystemFileAssociations\.svg\ShellEx\` + thumbnailIID
	k, _, err := registry.CreateKey(root, svg, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if err = k.SetDWordValue("", 7); err != nil {
		t.Fatal(err)
	}
	if err = applyShell(root, dir, true, Formats, false); err == nil {
		t.Fatal("accepted non-string handler")
	}
	if registryText(root, pdf, "") != "" {
		t.Fatal("partial transaction")
	}
	if err = applyShell(root, dir, true, []string{"PDF"}, false); err != nil {
		t.Fatal(err)
	}
	if err = applyShell(root, dir, false, nil, true); err != nil {
		t.Fatal(err)
	}
	if registryText(root, pdf, "") != "" || registryText(root, shellKey, shellValue) != "" {
		t.Fatal("uninstall left registration")
	}
	if err = applyShell(root, dir, true, []string{`PSD\invalid`}, false); err == nil {
		t.Fatal("unexpected format")
	}
}

func TestBundledShellPlans(t *testing.T) {
	for mask := 0; mask < 1<<len(Formats); mask++ {
		var selected []string
		for i, format := range Formats {
			if mask&(1<<i) != 0 {
				selected = append(selected, format)
			}
		}
		keys := handlerKeys("dir", selected)
		for _, format := range Formats {
			for _, iid := range []string{thumbnailIID, previewIID} {
				want := slices.Contains(selected, format) && !(format == "PDF" && iid == previewIID)
				got := slices.ContainsFunc(keys, func(item handlerKey) bool {
					return strings.HasSuffix(item.path, `\.`+strings.ToLower(format)+`\ShellEx\`+iid)
				})
				if got != want {
					t.Fatalf("%d: %s %s", mask, format, iid)
				}
			}
		}
	}
}
