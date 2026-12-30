//go:build windows

package designpreview

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

// Real registry operations use a private test subtree, never file associations.
func overlayFixture(t *testing.T) overlayStore {
	t.Helper()
	path := fmt.Sprintf(`Software\FreeView\Tests\overlays-%d-%d`, os.Getpid(), time.Now().UnixNano())
	root, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close(); eraseRegistryTree(registry.CURRENT_USER, path) })
	return overlayStore{root: root}
}

func eraseRegistryTree(root registry.Key, path string) {
	key, err := registry.OpenKey(root, path, registry.ALL_ACCESS)
	if err != nil {
		return
	}
	names, _ := key.ReadSubKeyNames(-1)
	for _, name := range names {
		eraseRegistryTree(key, name)
	}
	key.Close()
	registry.DeleteKey(root, path)
}

func TestOverlayRestoresOriginalAndDoesNotTouchOtherFormats(t *testing.T) {
	s := overlayFixture(t)
	k, _, err := registry.CreateKey(s.root, `Software\Classes\.psd`, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	k.SetExpandStringValue("TypeOverlay", `%ProgramFiles%\Original\icons.dll,2`)
	k.SetStringValue("", "Existing.Photo")
	for _, value := range []string{"new.dll,1", "", "new.dll,3"} {
		if err := s.set(".psd", value); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := registry.OpenKey(s.root, `Software\Classes\SystemFileAssociations\image`, registry.READ); !errors.Is(err, registry.ErrNotExist) {
		t.Fatal("touched generic image rules")
	}
	if _, err := registry.OpenKey(s.root, `Software\Classes\.png`, registry.READ); !errors.Is(err, registry.ErrNotExist) {
		t.Fatal("touched PNG")
	}
	if err := s.restore(".psd"); err != nil {
		t.Fatal(err)
	}
	value, kind, err := k.GetStringValue("TypeOverlay")
	if err != nil || value != `%ProgramFiles%\Original\icons.dll,2` || kind != registry.EXPAND_SZ {
		t.Fatalf("original lost: %q %d %v", value, kind, err)
	}
	if value, _, _ := k.GetStringValue(""); value != "Existing.Photo" {
		t.Fatal("changed default program")
	}
}

func TestOverlayRestoresAbsentValueAndPreservesExternalChanges(t *testing.T) {
	s := overlayFixture(t)
	if err := s.set(".psb", "first.dll,0"); err != nil {
		t.Fatal(err)
	}
	if err := s.restore(".psb"); err != nil {
		t.Fatal(err)
	}
	k, err := registry.OpenKey(s.root, `Software\Classes\.psb`, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if _, _, err := k.GetStringValue("TypeOverlay"); !errors.Is(err, registry.ErrNotExist) {
		t.Fatal("restoring absence left an override")
	}
	if err := s.set(".psb", "first.dll,0"); err != nil {
		t.Fatal(err)
	}
	k.SetStringValue("TypeOverlay", "external.dll,4")
	if err := s.restore(".psb"); !errors.Is(err, ErrOverlayChanged) {
		t.Fatalf("external change not detected: %v", err)
	}
	if value, _, _ := k.GetStringValue("TypeOverlay"); value != "external.dll,4" {
		t.Fatal("overwrote external setting")
	}
	if err := s.set(".psb", "next.dll,0"); !errors.Is(err, ErrOverlayChanged) {
		t.Fatal("silently replaced external setting on toggle")
	}
}

func TestOverlayRejectsOtherFormatsAndUnsupportedOriginalValue(t *testing.T) {
	s := overlayFixture(t)
	for _, ext := range []string{".png", `.psd\shell`, ".pdf", "PSD"} {
		if err := s.set(ext, "x.dll,1"); err == nil {
			t.Fatalf("accepted %q", ext)
		}
	}
	k, _, _ := registry.CreateKey(s.root, `Software\Classes\.svg`, registry.ALL_ACCESS)
	defer k.Close()
	k.SetDWordValue("TypeOverlay", 42)
	if err := s.set(".svg", "x.dll,1"); err == nil {
		t.Fatal("overwrote unsupported value")
	}
	if v, _, _ := k.GetIntegerValue("TypeOverlay"); v != 42 {
		t.Fatal("lost unsupported original")
	}
}

func TestWindowsResolvesSpecificOverlayAndEffectiveProvider(t *testing.T) {
	// Unique, temporary file types exercise the real Windows query path without
	// changing any installed format or instantiating a third-party COM server.
	ext := fmt.Sprintf(".freeview-test-%d-%d", os.Getpid(), time.Now().UnixNano())
	path := `Software\Classes\` + ext
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { k.Close(); eraseRegistryTree(registry.CURRENT_USER, path) })
	k.SetStringValue("PerceivedType", "image")
	k.SetStringValue("TypeOverlay", "fixture.dll,7")
	value, err := effectiveOverlay(ext)
	if err != nil || value != "fixture.dll,7" {
		t.Fatalf("extension overlay not resolved: %q %v", value, err)
	}
	if target, err := overlayTarget(ext); err != nil || target != ext {
		t.Fatalf("unassigned format target: %q %v", target, err)
	}
	provider, _, err := registry.CreateKey(k, `shellex\`+thumbnailIID, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	const id = "{90E3822E-5F70-40BF-884E-77544797AD41}"
	provider.SetStringValue("", id)
	got, err := associationString(ext, 16, thumbnailIID)
	if err != nil || !strings.EqualFold(got, id) {
		t.Fatalf("effective handler: %q %v", got, err)
	}
}

func TestWindowsOverlayWithRegisteredProgID(t *testing.T) {
	id := fmt.Sprintf("FreeViewTest%d.File", time.Now().UnixNano())
	ext := "." + id
	create := func(key string) registry.Key {
		path := `Software\Classes\` + key
		k, existing, err := registry.CreateKey(registry.CURRENT_USER, path, registry.ALL_ACCESS)
		if err != nil || existing {
			t.Fatalf("creating temporary association %s: %v", key, err)
		}
		t.Cleanup(func() { k.Close(); eraseRegistryTree(registry.CURRENT_USER, path) })
		return k
	}
	class, file := create(id), create(ext)
	class.SetStringValue("", "FreeView test image")
	file.SetStringValue("", id)
	file.SetStringValue("PerceivedType", "image")
	file.SetStringValue("TypeOverlay", "ignored.dll,1")
	if v, err := effectiveOverlay(ext); err != nil || v == "ignored.dll,1" {
		t.Fatalf("expected the ProgID lookup chain, got %q %v", v, err)
	}
	target, err := overlayTarget(ext)
	if err != nil || target != overlayAssociations+ext {
		t.Fatalf("registered format target: %q %v", target, err)
	}
	specific := create(target)
	for _, want := range []string{"type.dll,81", "", "type.dll,7"} {
		if err := specific.SetStringValue("TypeOverlay", want); err != nil {
			t.Fatal(err)
		}
		if got, err := effectiveOverlay(ext); err != nil || got != want {
			t.Fatalf("effective overlay %q, want %q: %v", got, want, err)
		}
	}
}

func TestOverlayRestoresLegacyAndAssociatedOverrides(t *testing.T) {
	s := overlayFixture(t)
	const ext = ".psb"
	const target = overlayAssociations + ext
	original := registryValue{true, registry.EXPAND_SZ, `%ProgramFiles%\original.dll,2`}
	if err := s.write(target, original); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{target, ext, target} {
		if err := s.set(key, "test.dll,81"); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.managed(ext); !ok || err != nil {
			t.Fatalf("managed=%v err=%v", ok, err)
		}
	}
	if err := s.restore(ext); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]registryValue{ext: {}, target: original} {
		if got, err := s.current(key); err != nil || got != want {
			t.Errorf("%s restored to %+v, want %+v: %v", key, got, want, err)
		}
	}
	if ok, err := s.managed(ext); ok || err != nil {
		t.Fatalf("managed after restore=%v err=%v", ok, err)
	}
}

func TestConcurrentShellInspections(t *testing.T) {
	// Reopening Settings can start another inspection before the previous
	// window's asynchronous Windows association queries have finished.
	var queries sync.WaitGroup
	for range 6 {
		queries.Go(func() {
			state, err := InspectShell()
			if err != nil || len(state.Formats) != len(Formats) {
				t.Errorf("shell inspection returned %d formats, err=%v", len(state.Formats), err)
			}
		})
	}
	queries.Wait()
}

func TestInspectShellReadOnly(t *testing.T) {
	if os.Getenv("FREEVIEW_INSPECT_SHELL") != "1" {
		t.Skip("explicit read-only inspection of the current Windows profile")
	}
	state, err := InspectShell()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Formats) != len(Formats) {
		t.Fatalf("missing formats: %+v", state)
	}
	for _, item := range state.Formats {
		t.Logf("%s: thumbnail=%s preview=%s overlay=%v managed=%v error=%s", item.Extension, item.Thumbnail.Name, item.Preview.Name, item.OverlayVisible, item.OverlayManaged, item.Error)
		if overlayFormat(item.Extension) {
			icon, err := typeIconReference(item.Extension)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s: icon=%s", item.Extension, icon)
			target, err := overlayTarget(item.Extension)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s: overlay target=%s", item.Extension, target)
		}
	}
}

func TestOverlayLockSerializesActions(t *testing.T) {
	var active atomic.Int32
	var work sync.WaitGroup
	for range 6 {
		work.Go(func() {
			if err := withOverlayLock(func() error {
				if active.Add(1) != 1 {
					t.Error("overlapping Windows registry actions")
				}
				time.Sleep(10 * time.Millisecond)
				active.Add(-1)
				return nil
			}); err != nil {
				t.Error(err)
			}
		})
	}
	work.Wait()
}
