//go:build windows

package designpreview

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var shellDLL = windows.NewLazySystemDLL("shell32.dll")
var shlwapi = windows.NewLazySystemDLL("shlwapi.dll")

const thumbnailIID = "{e357fccd-a995-4576-b01f-234630154e96}"
const previewIID = "{8895b1c6-b41f-4c1c-a562-0d564250836f}"

// InspectShell asks Windows for the effective handlers, including UserChoice,
// direct extension and SystemFileAssociations precedence. No COM provider is
// loaded and no file is decoded just to inspect a registration.
func InspectShell() (ShellState, error) {
	// Keep COM alive for the entire query. AssocQueryString also uses COM,
	// and other windows can finish inspecting their overlays concurrently.
	done, err := initShellThread()
	if err != nil {
		return ShellState{}, err
	}
	defer done()
	state := ShellState{ShowIcons: showTypeIcons()}
	store := overlayStore{registry.CURRENT_USER}
	for _, name := range Formats {
		ext := "." + strings.ToLower(name)
		item := ShellFormat{Extension: ext}
		var problems []error
		for _, dest := range []struct {
			iid      string
			provider *ShellProvider
		}{{thumbnailIID, &item.Thumbnail}, {previewIID, &item.Preview}} {
			id, err := associationString(ext, 16, dest.iid)
			if err != nil {
				problems = append(problems, err)
				continue
			}
			if id != "" {
				*dest.provider = describeProvider(id)
			}
		}
		if overlayFormat(ext) {
			value, err := effectiveOverlay(ext)
			if err != nil {
				problems = append(problems, err)
			} else {
				item.OverlayVisible = state.ShowIcons && value != ""
			}
			managed, err := store.managed(ext)
			if err != nil {
				problems = append(problems, err)
			}
			item.OverlayManaged = managed
		}
		if err := errors.Join(problems...); err != nil {
			item.Error = err.Error()
		}
		state.Formats = append(state.Formats, item)
	}
	return state, nil
}

func associationString(ext string, what uint32, extra string) (string, error) {
	name, err := windows.UTF16PtrFromString(ext)
	if err != nil {
		return "", err
	}
	var key *uint16
	if extra != "" {
		key, err = windows.UTF16PtrFromString(extra)
		if err != nil {
			return "", err
		}
	}
	buffer := make([]uint16, 32768)
	n := uint32(len(buffer))
	hr, _, _ := shlwapi.NewProc("AssocQueryStringW").Call(0x100, uintptr(what), uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&n)))
	if missingAssociation(hr) {
		return "", nil
	}
	if hr != 0 {
		return "", shellHRESULT(hr)
	}
	return windows.UTF16ToString(buffer), nil
}

func missingAssociation(hr uintptr) bool {
	switch uint32(hr) {
	case 0x80070483, 0x80070002, 0x80004005:
		return true
	}
	return false
}

func registryText(root registry.Key, path, name string) string {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, kind, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	if kind == registry.EXPAND_SZ {
		if expanded, err := registry.ExpandString(v); err == nil {
			v = expanded
		}
	}
	return v
}

func describeProvider(id string) ShellProvider {
	p := ShellProvider{CLSID: id}
	path := `CLSID\` + id
	p.Name = registryText(registry.CLASSES_ROOT, path, "")
	p.Server = strings.Trim(registryText(registry.CLASSES_ROOT, path+`\InprocServer32`, ""), `"`)
	if p.Server == "" {
		command := registryText(registry.CLASSES_ROOT, path+`\LocalServer32`, "")
		if args, err := windows.DecomposeCommandLine(command); err == nil && len(args) > 0 {
			p.Server = args[0]
		}
	}
	// Packaged COM registrations need not expose an InprocServer32 path. Report
	// a missing file only when the registration actually names one.
	p.Missing = p.Server != "" && !regular(p.Server)
	base := strings.ToLower(filepath.Base(p.Server))
	// Product names for common handlers whose COM registration is blank or uses
	// an internal class name. Unknown providers retain their registered identity.
	switch {
	case base == "ardfrypsdcodec.dll":
		p.Name = "Ardfry PSD Codec"
	case base == "thumb_viewer.dll":
		p.Name = "ai-psd-thumbnails"
	case strings.HasPrefix(base, "powertoys."):
		p.Name = "PowerToys"
	case base == "aipreviewhandler.dll":
		p.Name = "Adobe Illustrator"
	case base == "pdfpreviewhandler.dll" && strings.Contains(strings.ToLower(p.Server), `\microsoft\edge\`):
		p.Name = "Microsoft Edge"
	}
	if p.Name == "" {
		p.Name = filepath.Base(p.Server)
	}
	if p.Name == "" || p.Name == "." {
		p.Name = id
	}
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		k, err := registry.OpenKey(root, `Software\Microsoft\Windows\CurrentVersion\Shell Extensions\Blocked`, registry.QUERY_VALUE)
		if err == nil {
			_, _, err = k.GetValue(id, nil)
			k.Close()
			if err == nil {
				p.Blocked = true
			}
		}
	}
	return p
}

func showTypeIcons() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\Advanced`, registry.QUERY_VALUE)
	if err != nil {
		return true
	}
	defer k.Close()
	value, _, err := k.GetIntegerValue("ShowTypeOverlay")
	return err != nil || value != 0
}

func initShellThread() (func(), error) {
	runtime.LockOSThread()
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	if err == syscall.Errno(0x80010106) { // RPC_E_CHANGED_MODE: caller already initialized COM.
		return runtime.UnlockOSThread, nil
	}
	if err != nil && err != syscall.Errno(windows.S_FALSE) {
		runtime.UnlockOSThread()
		return nil, err
	}
	return func() {
		windows.CoUninitialize()
		runtime.UnlockOSThread()
	}, nil
}

// IQueryAssociations.GetData(ASSOCDATA_VALUE) resolves the inherited TypeOverlay
// rather than mistaking the global checkbox for an extension's visible state.
func effectiveOverlay(ext string) (string, error) {
	done, err := initShellThread()
	if err != nil {
		return "", err
	}
	defer done()
	id := windows.GUID{Data1: 0xc46ca590, Data2: 0x3c3f, Data3: 0x11d2, Data4: [8]byte{0xbe, 0xe6, 0, 0, 0xf8, 5, 0xca, 0x57}}
	var object *struct{ vtable *[8]uintptr }
	hr, _, _ := shlwapi.NewProc("AssocCreate").Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&object)))
	if hr != 0 {
		return "", shellHRESULT(hr)
	}
	defer syscall.SyscallN(object.vtable[2], uintptr(unsafe.Pointer(object)))
	name, err := windows.UTF16PtrFromString(ext)
	if err != nil {
		return "", err
	}
	hr, _, _ = syscall.SyscallN(object.vtable[3], uintptr(unsafe.Pointer(object)), 0x100, uintptr(unsafe.Pointer(name)), 0, 0)
	if hr != 0 {
		return "", shellHRESULT(hr)
	}
	key := windows.StringToUTF16Ptr("TypeOverlay")
	buffer := make([]uint16, 32768)
	size := uint32(len(buffer) * 2)
	hr, _, _ = syscall.SyscallN(object.vtable[6], uintptr(unsafe.Pointer(object)), 0x100, 6, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&size)))
	if missingAssociation(hr) {
		return "*", nil
	} // unspecified means use the type icon
	if hr != 0 {
		return "", shellHRESULT(hr)
	}
	return windows.UTF16ToString(buffer), nil
}

func typeIconReference(ext string) (string, error) {
	done, err := initShellThread()
	if err != nil {
		return "", err
	}
	defer done()
	icon, err := associationString(ext, 15, "")
	if err != nil {
		return "", err
	}
	effectiveClass, err := associationString(ext, 20, "")
	if err != nil {
		return "", err
	}
	if icon == "" || icon == "%1" || effectiveClass == "Unknown" {
		// An old or unassigned ProgID can still carry a usable DefaultIcon (PSB
		// is a real example). Reading it does not change the default application.
		progID := registryText(registry.CLASSES_ROOT, ext, "")
		if progID != "" {
			icon = registryText(registry.CLASSES_ROOT, progID+`\DefaultIcon`, "")
		}
	}
	path, index := icon, 0
	if at := strings.LastIndex(icon, ","); at >= 0 {
		path = icon[:at]
		index, err = strconv.Atoi(strings.TrimSpace(icon[at+1:]))
		if err != nil {
			return "", err
		}
	}
	path = strings.Trim(strings.TrimSpace(path), `"`)
	if expanded, err := registry.ExpandString(path); err == nil {
		path = expanded
	}
	if path != "" && filepath.Base(path) == path {
		if system, err := windows.GetSystemDirectory(); err == nil {
			path = filepath.Join(system, path)
		}
	}
	if !filepath.IsAbs(path) || !regular(path) || !validIcon(path, index) {
		return "", fmt.Errorf("no usable associated icon for %s", ext)
	}
	return fmt.Sprintf("%s,%d", path, index), nil
}
