//go:build windows

package designpreview

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// tools/design_shell.c translates only these two private classes. Reusing the
// upstream IDs in HKCU would redirect every machine-wide installation too.
const (
	thumbClass   = "{C86CFAC4-676A-4C90-A198-9AACA4903F12}"
	previewClass = "{59A93A62-CB9E-45B5-862D-1A91B00A85FB}"
	previewHost  = "{6d2b5079-2f0b-48dd-ab7f-97cec514d30b}"
	previewList  = `Software\Microsoft\Windows\CurrentVersion\PreviewHandlers`
	shellKey     = `Software\FreeView`
	shellValue   = "DesignHandlers"
	shellDLLName = "FreeViewDesign.dll"
)

type handlerKey struct {
	path   string
	values map[string]string
}

// Mirror upstream installer/registry-shellex.wxs per user. No AppID key,
// default program, global image association or PDF preview handler is changed.
func handlerKeys(dir string, formats []string) []handlerKey {
	var keys []handlerKey
	server := filepath.Join(dir, shellDLLName)
	for _, h := range []struct{ class, iid string }{{thumbClass, thumbnailIID}, {previewClass, previewIID}} {
		used := false
		for _, format := range Formats {
			if !slices.Contains(formats, format) || (format == "PDF" && h.class == previewClass) {
				continue
			}
			used = true
			path := `Software\Classes\SystemFileAssociations\.` + strings.ToLower(format) + `\ShellEx\` + h.iid
			keys = append(keys, handlerKey{path, map[string]string{"": h.class}})
		}
		if !used {
			continue
		}
		path := `Software\Classes\CLSID\` + h.class
		values := map[string]string{"": "FreeView"}
		if h.class == previewClass {
			values["AppID"] = previewHost
			keys = append(keys, handlerKey{previewList, map[string]string{previewClass: "FreeView"}})
		}
		keys = append(keys, handlerKey{path, values}, handlerKey{path + `\InprocServer32`, map[string]string{"": server, "ThreadingModel": "Apartment"}})
	}
	return keys
}

type savedHandler struct {
	Created  bool
	Original map[string]registryValue
}

type shellRecord struct {
	Directory string   // empty when disabled
	Formats   []string // remembered even while disabled
	Backup    map[string]savedHandler
}

func (r shellRecord) keys() []handlerKey {
	if r.Directory == "" {
		return nil
	}
	return handlerKeys(r.Directory, r.Formats)
}

func readShellRecord(root registry.Key) (shellRecord, error) {
	k, err := registry.OpenKey(root, shellKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return shellRecord{Formats: slices.Clone(Formats)}, nil
	}
	if err != nil {
		return shellRecord{}, err
	}
	defer k.Close()
	return loadShellRecord(k)
}

func loadShellRecord(k registry.Key) (shellRecord, error) {
	data, _, err := k.GetStringValue(shellValue)
	if errors.Is(err, registry.ErrNotExist) {
		return shellRecord{Formats: slices.Clone(Formats)}, nil
	}
	if err != nil {
		return shellRecord{}, err
	}
	var r shellRecord
	err = json.Unmarshal([]byte(data), &r)
	return r, err
}

func State() (Status, error) {
	status, err := shellStatus(registry.CURRENT_USER)
	status.Ghostscript = GhostscriptPath()
	return status, err
}

func shellStatus(root registry.Key) (Status, error) {
	r, err := readShellRecord(root)
	if err != nil {
		return Status{}, err
	}
	status := Status{Enabled: r.Directory != "", Formats: r.Formats}
	for _, item := range r.keys() {
		for name, want := range item.values {
			if registryText(root, item.path, name) != want {
				status.Changed = true
			}
		}
	}
	return status, nil
}

func SetShell(on bool, formats []string) error {
	dir := Directory()
	if on {
		if len(formats) == 0 {
			return errors.New("select a format first")
		}
		if err := verifyEngine(dir); err != nil {
			return err
		}
		if !regular(filepath.Join(dir, shellDLLName)) {
			return ErrMissing
		}
	}
	return applyShell(registry.CURRENT_USER, dir, on, formats, false)
}

// RemoveShell runs before the uninstaller removes the DLLs, never on upgrade.
func RemoveShell() error { return applyShell(registry.CURRENT_USER, Directory(), false, nil, true) }

var ktm = windows.NewLazySystemDLL("ktmw32.dll")
var advapi = windows.NewLazySystemDLL("advapi32.dll")

// The handler set and its restore data commit together. Closing an uncommitted
// transaction rolls back all changes, including on a failed format switch.
type shellTransaction struct {
	root   registry.Key
	handle uintptr
}

func (tx shellTransaction) key(path string) (registry.Key, bool, error) {
	var k registry.Key
	var disposition uint32
	code, _, _ := advapi.NewProc("RegCreateKeyTransactedW").Call(uintptr(tx.root),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(path))), 0, 0, 0, registry.QUERY_VALUE|registry.SET_VALUE, 0,
		uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&disposition)), tx.handle, 0)
	if code != 0 {
		return 0, false, syscall.Errno(code)
	}
	return k, disposition == 1, nil
}

func (tx shellTransaction) restore(item handlerKey, saved savedHandler) error {
	k, created, err := tx.key(item.path)
	if err != nil {
		return err
	}
	defer k.Close()
	for name, written := range item.values {
		now, err := readRegistryValue(k, name)
		if errors.Is(err, registry.ErrUnexpectedType) {
			continue
		}
		if err != nil {
			return err
		}
		// A later edit belongs to its author. Do not undo it on disable.
		if now != (registryValue{true, registry.SZ, written}) {
			continue
		}
		original, ok := saved.Original[name]
		if !ok {
			return errors.New("missing previous handler")
		}
		if err = writeRegistryValue(k, name, original); err != nil {
			return err
		}
	}
	if created || saved.Created {
		info, err := k.Stat()
		if err != nil {
			return err
		}
		if info.ValueCount == 0 && info.SubKeyCount == 0 {
			code, _, _ := advapi.NewProc("RegDeleteKeyTransactedW").Call(uintptr(tx.root),
				uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(item.path))), 0, 0, tx.handle, 0)
			if code != 0 {
				return syscall.Errno(code)
			}
		}
	}
	return nil
}

func (tx shellTransaction) enable(item handlerKey) (savedHandler, error) {
	k, created, err := tx.key(item.path)
	if err != nil {
		return savedHandler{}, err
	}
	defer k.Close()
	saved := savedHandler{created, make(map[string]registryValue)}
	for name, text := range item.values {
		if saved.Original[name], err = readRegistryValue(k, name); err != nil {
			return saved, err
		}
		if err = k.SetStringValue(name, text); err != nil {
			return saved, err
		}
	}
	return saved, nil
}

func applyShell(root registry.Key, dir string, on bool, formats []string, uninstall bool) error {
	for _, f := range formats {
		if !slices.Contains(Formats, f) {
			return fmt.Errorf("unsupported format %q", f)
		}
	}
	h, _, err := ktm.NewProc("CreateTransaction").Call(0, 0, 0, 0, 0, 0, 0)
	if windows.Handle(h) == windows.InvalidHandle {
		return err
	}
	defer windows.CloseHandle(windows.Handle(h))
	tx := shellTransaction{root, h}
	store, _, err := tx.key(shellKey)
	if err != nil {
		return err
	}
	defer store.Close()
	old, err := loadShellRecord(store)
	if err != nil {
		return err
	}
	if uninstall && old.Directory != "" && !strings.EqualFold(old.Directory, dir) {
		return nil
	}

	next := shellRecord{Formats: formats, Backup: map[string]savedHandler{}}
	if on {
		next.Directory = dir
	}
	// Always derive registry paths from the fixed list, never from saved keys.
	previous := old.keys()
	desired := next.keys()
	for _, item := range desired {
		if saved, ok := old.Backup[item.path]; ok && strings.EqualFold(old.Directory, dir) {
			next.Backup[item.path] = saved
		}
	}
	for _, item := range slices.Backward(previous) {
		if _, keep := next.Backup[item.path]; keep {
			continue
		}
		if err = tx.restore(item, old.Backup[item.path]); err != nil {
			return err
		}
	}
	for _, item := range desired {
		if _, keep := next.Backup[item.path]; keep {
			continue
		}
		if next.Backup[item.path], err = tx.enable(item); err != nil {
			return err
		}
	}
	if uninstall {
		err = store.DeleteValue(shellValue)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
	} else {
		var data []byte
		data, err = json.Marshal(next)
		if err == nil {
			err = store.SetStringValue(shellValue, string(data))
		}
	}
	if err != nil {
		return err
	}
	if ok, _, err := ktm.NewProc("CommitTransaction").Call(h); ok == 0 {
		return err
	}
	if root == registry.CURRENT_USER && (old.Directory != "" || on) {
		notifyShell()
	}
	return nil
}
