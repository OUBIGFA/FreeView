//go:build windows

package associations

import (
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var assocQueryString = windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocQueryStringW")

const (
	assocIgnoreUnknown   = 0x400 // ASSOCF_INIT_IGNOREUNKNOWN excludes the generic Open With dialog
	assocFriendlyAppName = 4     // ASSOCSTR_FRIENDLYAPPNAME
	assocSOk             = 0
	assocSFalse          = 1
)

// Snapshot returns the current per-user association for each requested
// extension. Registry reads are best effort because a missing UserChoice is a
// normal state and applications can be uninstalled while Settings is open.
func Snapshot(extensions []string) []Entry {
	return snapshot(extensions, friendlyApplication)
}

func friendlyApplication(ext string) string {
	if name := queryFriendlyName(ext); name != "" {
		return name
	}
	return registryApplication(ext)
}

// queryFriendlyName asks the shell for the same application name Explorer
// shows. It resolves indirect resource strings from registered shell verbs,
// which raw registry values usually do not expose in displayable form.
func queryFriendlyName(ext string) string {
	p, err := windows.UTF16PtrFromString(ext)
	if err != nil {
		return ""
	}
	var size uint32
	result, _, _ := assocQueryString.Call(assocIgnoreUnknown, assocFriendlyAppName, uintptr(unsafe.Pointer(p)), 0, 0, uintptr(unsafe.Pointer(&size)))
	if uint32(result) != assocSFalse || size == 0 || size > 32768 {
		return ""
	}
	buf := make([]uint16, size)
	result, _, _ = assocQueryString.Call(assocIgnoreUnknown, assocFriendlyAppName, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if uint32(result) != assocSOk {
		return ""
	}
	return strings.TrimSpace(windows.UTF16ToString(buf))
}

func registryApplication(ext string) string {
	progID := readDefault(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\`+ext+`\UserChoice`, "ProgId")
	if progID == "" {
		progID = readDefault(registry.CURRENT_USER, `Software\Classes\`+ext, "")
	}
	if progID == "" {
		return ""
	}
	// FriendlyAppName is an application label when a writer registers one.
	// Do not use FriendlyTypeName here: it normally names the file type
	// ("PNG image") rather than the application that opens it.
	if name := readDefault(registry.CLASSES_ROOT, progID, "FriendlyAppName"); name != "" && !strings.HasPrefix(name, "@") {
		return name
	}
	if name := readDefault(registry.CLASSES_ROOT, progID+`\Application`, "ApplicationName"); name != "" && !strings.HasPrefix(name, "@") {
		return name
	}
	if strings.HasPrefix(strings.ToLower(progID), `applications\`) {
		if name := executableLabel(progID[len(`applications\`):]); name != "" {
			return name
		}
	}
	command := readDefault(registry.CLASSES_ROOT, progID+`\shell\open\command`, "")
	if name := applicationFromCommand(command); name != "" {
		return name
	}
	return progID
}

func applicationFromCommand(command string) string {
	command = strings.TrimSpace(command)
	if command == "" {
		return ""
	}
	var executable string
	if command[0] == '"' {
		if end := strings.IndexByte(command[1:], '"'); end >= 0 {
			executable = command[1 : end+1]
		}
	} else if end := strings.IndexAny(command, " \t"); end >= 0 {
		executable = command[:end]
	} else {
		executable = command
	}
	if strings.ContainsAny(executable, `%$`) {
		return ""
	}
	return executableLabel(executable)
}

func executableLabel(path string) string {
	name := filepath.Base(strings.TrimSpace(path))
	if name == "." || name == string(filepath.Separator) || name == "" {
		return ""
	}
	if strings.EqualFold(filepath.Ext(name), ".exe") {
		name = strings.TrimSuffix(name, filepath.Ext(name))
	}
	return name
}

func readDefault(root registry.Key, path, value string) string {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, _, err := k.GetStringValue(value)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

func registered() bool {
	return strings.EqualFold(readDefault(registry.CURRENT_USER, `Software\RegisteredApplications`, "FreeView"), `Software\io.github.oubigfa.freeview\Capabilities`)
}
