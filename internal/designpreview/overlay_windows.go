//go:build windows

package designpreview

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Keep the original value in HKCU across runs. No application preference can
// describe the current Windows state, and restoring must not erase later edits.
type overlayStore struct{ root registry.Key }
type registryValue struct {
	Exists bool
	Kind   uint32
	Text   string
}
type overlayRecord struct{ Original, Written registryValue }

const overlayBackupKey = `Software\FreeView\ThumbnailOverlays`
const overlayAssociations = `SystemFileAssociations\`

// When Windows resolves a ProgID, .ext itself is no longer in the overlay
// lookup chain. Use the format-specific association, never a shared ProgID.
func overlayTarget(ext string) (string, error) {
	done, err := initShellThread()
	if err != nil {
		return "", err
	}
	defer done()
	id, err := associationString(ext, 20, "") // ASSOCSTR_PROGID
	if err != nil {
		return "", err
	}
	if id == "" || strings.EqualFold(id, "Unknown") || strings.EqualFold(id, ext) {
		return ext, nil
	}
	return overlayAssociations + ext, nil
}

// Old versions only saved .ext. Each location keeps its own original, even
// when the default application changes between two clicks.
func (s overlayStore) managed(ext string) (bool, error) {
	for _, key := range []string{ext, overlayAssociations + ext} {
		r, err := s.record(key)
		if err != nil || r != nil {
			return r != nil, err
		}
	}
	return false, nil
}

func (s overlayStore) current(ext string) (registryValue, error) {
	k, err := registry.OpenKey(s.root, `Software\Classes\`+ext, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return registryValue{}, nil
	}
	if err != nil {
		return registryValue{}, err
	}
	defer k.Close()
	return readRegistryValue(k, "TypeOverlay")
}

func readRegistryValue(k registry.Key, name string) (registryValue, error) {
	v, kind, err := k.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return registryValue{}, nil
	}
	if err != nil {
		return registryValue{}, err
	}
	return registryValue{true, kind, v}, nil
}

func (s overlayStore) record(ext string) (*overlayRecord, error) {
	k, err := registry.OpenKey(s.root, overlayBackupKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer k.Close()
	v, _, err := k.GetStringValue(ext)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r overlayRecord
	if err := json.Unmarshal([]byte(v), &r); err != nil {
		return nil, err
	}
	for _, value := range []registryValue{r.Original, r.Written} {
		if value.Exists && value.Kind != registry.SZ && value.Kind != registry.EXPAND_SZ {
			return nil, errors.New("invalid saved overlay type")
		}
	}
	return &r, nil
}

func (s overlayStore) save(ext string, record *overlayRecord) error {
	k, _, err := registry.CreateKey(s.root, overlayBackupKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if record == nil {
		err := k.DeleteValue(ext)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return k.SetStringValue(ext, string(data))
}

func (s overlayStore) write(ext string, value registryValue) error {
	k, _, err := registry.CreateKey(s.root, `Software\Classes\`+ext, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return writeRegistryValue(k, "TypeOverlay", value)
}

func writeRegistryValue(k registry.Key, name string, value registryValue) error {
	if !value.Exists {
		err := k.DeleteValue(name)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	if value.Kind == registry.EXPAND_SZ {
		return k.SetExpandStringValue(name, value.Text)
	}
	if value.Kind != registry.SZ {
		return registry.ErrUnexpectedType
	}
	return k.SetStringValue(name, value.Text)
}

func (s overlayStore) set(ext, text string) error {
	if !overlayFormat(strings.TrimPrefix(ext, overlayAssociations)) {
		return fmt.Errorf("unsupported overlay format %q", ext)
	}
	current, err := s.current(ext)
	if err != nil {
		return err
	}
	prior, err := s.record(ext)
	if err != nil {
		return err
	}
	r := overlayRecord{Original: current}
	if prior != nil {
		if current != prior.Written && current != prior.Original {
			return ErrOverlayChanged
		}
		r = *prior
	}
	r.Written = registryValue{true, registry.SZ, text}
	// Save before changing Windows so interruption cannot lose the original.
	if err := s.save(ext, &r); err != nil {
		return err
	}
	if err := s.write(ext, r.Written); err != nil {
		return errors.Join(err, s.save(ext, prior))
	}
	return nil
}

func (s overlayStore) restore(ext string) error {
	if !overlayFormat(ext) {
		return fmt.Errorf("unsupported overlay format %q", ext)
	}
	return errors.Join(s.restoreValue(ext), s.restoreValue(overlayAssociations+ext))
}

func (s overlayStore) restoreValue(ext string) error {
	r, err := s.record(ext)
	if err != nil || r == nil {
		return err
	}
	current, err := s.current(ext)
	if err != nil {
		return err
	}
	if current != r.Written && current != r.Original {
		return ErrOverlayChanged
	}
	if err := s.write(ext, r.Original); err != nil {
		return err
	}
	return s.save(ext, nil)
}

// SetOverlay changes only this user's extension override. Generic image and
// Unknown rules, open commands and ShellEx registrations are never written.
func SetOverlay(ext string, show bool) error {
	if !overlayFormat(ext) {
		return fmt.Errorf("unsupported overlay format %q", ext)
	}
	return withOverlayLock(func() error {
		value := ""
		if show {
			if !showTypeIcons() {
				return errors.New("enable Display file icon on thumbnails in Windows Folder Options first")
			}
			var err error
			value, err = typeIconReference(ext)
			if err != nil {
				return err
			}
		}
		target, err := overlayTarget(ext)
		if err != nil {
			return err
		}
		if err := (overlayStore{registry.CURRENT_USER}).set(target, value); err != nil {
			return err
		}
		notifyShell()
		actual, err := effectiveOverlay(ext)
		if err != nil || actual != value {
			return errors.Join(errors.New("Windows did not apply the requested overlay; the original setting is available to restore"), err)
		}
		return nil
	})
}

// RestoreOverlay leaves third-party changes intact instead of blindly importing
// a stale registry export. Each format keeps its own first-change backup.
func RestoreOverlay(ext string) error {
	return withOverlayLock(func() error {
		err := (overlayStore{registry.CURRENT_USER}).restore(ext)
		// One location may have been restored even if the other conflicted.
		if overlayFormat(ext) {
			notifyShell()
		}
		return err
	})
}

func withOverlayLock(action func() error) error {
	// Windows mutex ownership belongs to the OS thread, not the goroutine.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name, _ := windows.UTF16PtrFromString(`Local\FreeViewThumbnailOverlays`)
	h, err := windows.CreateMutex(nil, false, name)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	defer windows.CloseHandle(h)
	state, err := windows.WaitForSingleObject(h, 5000)
	if err != nil {
		return err
	}
	if state != windows.WAIT_OBJECT_0 && state != windows.WAIT_ABANDONED {
		return errors.New("another FreeView window is changing thumbnail overlays")
	}
	defer windows.ReleaseMutex(h)
	return action()
}

func notifyShell() { shellDLL.NewProc("SHChangeNotify").Call(0x08000000, 0x1000, 0, 0) }

func validIcon(path string, index int) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	var large, small uintptr
	r, _, _ := shellDLL.NewProc("ExtractIconExW").Call(uintptr(unsafe.Pointer(p)), uintptr(int32(index)), uintptr(unsafe.Pointer(&large)), uintptr(unsafe.Pointer(&small)), 1)
	destroy := windows.NewLazySystemDLL("user32.dll").NewProc("DestroyIcon")
	if large != 0 {
		destroy.Call(large)
	}
	if small != 0 {
		destroy.Call(small)
	}
	return r != 0 && r != uintptr(^uint32(0)) && small != 0
}

func shellHRESULT(code uintptr) error { return syscall.Errno(uint32(code)) }
