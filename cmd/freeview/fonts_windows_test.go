//go:build windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"
)

type dwGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

type dwCOM struct {
	vtbl *[64]uintptr
}

//go:uintptrescapes
func (o *dwCOM) call(index int, args ...uintptr) uintptr {
	all := make([]uintptr, 0, len(args)+1)
	all = append(all, uintptr(unsafe.Pointer(o)))
	all = append(all, args...)
	r, _, _ := syscall.SyscallN(o.vtbl[index], all...)
	return r
}

func (o *dwCOM) release() {
	if o != nil {
		o.call(2)
	}
}

func utf16Ptr(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func TestDirectWriteStaticWeightsAndRangeFallback(t *testing.T) {
	dwrite := syscall.NewLazyDLL("dwrite.dll")
	createFactory := dwrite.NewProc("DWriteCreateFactory")
	iidFactory5 := dwGUID{0x958db99a, 0xbe2a, 0x4f09, [8]byte{0xaf, 0x7d, 0x65, 0x18, 0x98, 0x03, 0xd1, 0xd3}}
	var f5 *dwCOM
	hr, _, _ := createFactory.Call(0, uintptr(unsafe.Pointer(&iidFactory5)), uintptr(unsafe.Pointer(&f5)))
	if int32(hr) < 0 || f5 == nil {
		t.Skip("IDWriteFactory5 unavailable")
	}
	defer f5.release()

	var loader, builder, set, col *dwCOM
	if int32(f5.call(44, uintptr(unsafe.Pointer(&loader)))) < 0 {
		t.Fatal("CreateInMemoryFontFileLoader failed")
	}
	defer loader.release()
	f5.call(13, uintptr(unsafe.Pointer(loader)))
	defer f5.call(14, uintptr(unsafe.Pointer(loader)))

	if int32(f5.call(43, uintptr(unsafe.Pointer(&builder)))) < 0 {
		t.Fatal("CreateFontSetBuilder failed")
	}
	defer builder.release()
	repoRoot := findRepoRoot(".")
	if repoRoot == "" {
		t.Fatal("cannot locate repo root")
	}
	hasCJK := true
	for _, f := range bundledFontNames {
		var data []byte
		var err error
		if f.embedded {
			data, err = embeddedUIFonts.ReadFile(f.resource)
		} else {
			data, err = os.ReadFile(filepath.Join(repoRoot, ".local", filepath.FromSlash(f.resource)))
			if err != nil {
				hasCJK = false
				continue
			}
		}
		if err != nil || len(data) == 0 {
			t.Fatalf("read font %s: %v", f.resource, err)
		}
		var file *dwCOM
		if int32(loader.call(4, uintptr(unsafe.Pointer(f5)), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 0, uintptr(unsafe.Pointer(&file)))) < 0 {
			t.Fatalf("CreateInMemoryFontFileReference failed for %s", f.resource)
		}
		if int32(builder.call(7, uintptr(unsafe.Pointer(file)))) < 0 {
			file.release()
			t.Fatalf("AddFontFile failed for %s", f.resource)
		}
		file.release()
	}
	if int32(builder.call(6, uintptr(unsafe.Pointer(&set)))) < 0 {
		t.Fatal("CreateFontSet failed")
	}
	defer set.release()
	if int32(f5.call(37, uintptr(unsafe.Pointer(set)), uintptr(unsafe.Pointer(&col)))) < 0 {
		t.Fatal("CreateFontCollectionFromSet failed")
	}
	defer col.release()

	families := []string{"FreeView Digits", "FreeView Sans"}
	if hasCJK {
		families = append(families, "FreeView CJK")
	}
	weights := []uint32{400, 500, 600, 700}
	for _, famName := range families {
		var idx uint32
		var exists int32
		if int32(col.call(5, uintptr(unsafe.Pointer(utf16Ptr(famName))), uintptr(unsafe.Pointer(&idx)), uintptr(unsafe.Pointer(&exists)))) < 0 || exists == 0 {
			t.Fatalf("private font family %q missing from DirectWrite collection", famName)
		}
		var fam *dwCOM
		if int32(col.call(4, uintptr(idx), uintptr(unsafe.Pointer(&fam)))) < 0 {
			t.Fatalf("GetFontFamily(%q) failed", famName)
		}
		for _, wantWeight := range weights {
			var font *dwCOM
			// IDWriteFontFamily::GetFirstMatchingFont(weight, stretch=5 normal, style=0 normal)
			if int32(fam.call(7, uintptr(wantWeight), 5, 0, uintptr(unsafe.Pointer(&font)))) < 0 {
				fam.release()
				t.Fatalf("%s weight %d: GetFirstMatchingFont failed", famName, wantWeight)
			}
			gotWeight := uint32(font.call(4)) // IDWriteFont::GetWeight
			gotSim := uint32(font.call(10))   // IDWriteFont::GetSimulations
			font.release()
			if gotWeight != wantWeight {
				fam.release()
				t.Fatalf("%s weight %d resolved to %d", famName, wantWeight, gotWeight)
			}
			if gotSim != 0 {
				fam.release()
				t.Fatalf("%s weight %d triggered synthetic simulation flags 0x%x (expected 0)", famName, wantWeight, gotSim)
			}
		}
		// Verify codepoint coverage matches intended Unicode role.
		var font *dwCOM
		if int32(fam.call(7, 400, 5, 0, uintptr(unsafe.Pointer(&font)))) == 0 {
			hasChar := func(r rune) bool {
				var ok int32
				// IDWriteFont::HasCharacter is vtbl index 12.
				font.call(12, uintptr(r), uintptr(unsafe.Pointer(&ok)))
				return ok != 0
			}
			switch famName {
			case "FreeView Digits":
				for _, r := range "0123456789" {
					if !hasChar(r) {
						t.Errorf("FreeView Digits missing %q", r)
					}
				}
				for _, r := range "TFy设" {
					if hasChar(r) {
						t.Errorf("FreeView Digits unexpectedly contains %q", r)
					}
				}
			case "FreeView Sans":
				for _, r := range "TFyAz" {
					if !hasChar(r) {
						t.Errorf("FreeView Sans missing %q", r)
					}
				}
				for _, r := range "059设" {
					if hasChar(r) {
						t.Errorf("FreeView Sans unexpectedly contains %q", r)
					}
				}
			case "FreeView CJK":
				for _, r := range "设置图片更新" {
					if !hasChar(r) {
						t.Errorf("FreeView CJK missing %q", r)
					}
				}
				for _, r := range "09TFy" {
					if hasChar(r) {
						t.Errorf("FreeView CJK unexpectedly contains %q", r)
					}
				}
			}
			font.release()
		}
		fam.release()
	}

	// Confirm the families are NOT installed in Windows system font collection.
	var sysCol *dwCOM
	if int32(f5.call(3, uintptr(unsafe.Pointer(&sysCol)), 0)) >= 0 && sysCol != nil {
		defer sysCol.release()
		for _, famName := range families {
			var idx uint32
			var exists int32
			sysCol.call(5, uintptr(unsafe.Pointer(utf16Ptr(famName))), uintptr(unsafe.Pointer(&idx)), uintptr(unsafe.Pointer(&exists)))
			if exists != 0 {
				t.Fatalf("private font %q must not be installed in Windows system fonts", famName)
			}
		}
	}
}

func TestFontResourcesStayInsideExecutableDirectory(t *testing.T) {
	dir := t.TempDir()
	// A development executable is often built outside the resource tree.
	// Even with the repository as cwd, nsgo must never receive ../ paths.
	if got := fontResources(dir); len(got) != 0 {
		t.Fatalf("unexpected resources outside the executable directory: %v", got)
	}
	for _, f := range bundledFontNames {
		path := filepath.Join(dir, filepath.FromSlash(f.resource))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	paths := fontResources(dir)
	if len(paths) != 12 {
		t.Fatalf("got %d packaged font paths, want 12", len(paths))
	}
	for _, path := range paths {
		if !filepath.IsLocal(path) || filepath.ToSlash(path) != path {
			t.Fatalf("invalid nsgo resource: %q", path)
		}
	}
}
