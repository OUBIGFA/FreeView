package main

import (
	"embed"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

// defaultUIFontFamily matches characters by Unicode range across FreeView's
// process-private static font families:
//   - FreeView Digits (Google Sans Code, U+0030-U+0039)
//   - FreeView Sans (Google Sans, Latin & UI symbols excluding digits)
//   - FreeView CJK (Noto Sans SC, GB2312 & CJK punctuation)
//
// Missing glyphs automatically fall back to Windows system fonts via DirectWrite.
const defaultUIFontFamily = "FreeView Digits, FreeView Sans, FreeView CJK"

//go:embed fonts/*.ttf
var embeddedUIFonts embed.FS

var bundledFontNames = [...]struct {
	resource string
	embedded bool
}{
	{resource: "fonts/GoogleSansCode-Digits-Regular.ttf", embedded: true},
	{resource: "fonts/GoogleSansCode-Digits-Medium.ttf", embedded: true},
	{resource: "fonts/GoogleSansCode-Digits-SemiBold.ttf", embedded: true},
	{resource: "fonts/GoogleSansCode-Digits-Bold.ttf", embedded: true},
	{resource: "fonts/GoogleSans-Latin-Regular.ttf", embedded: true},
	{resource: "fonts/GoogleSans-Latin-Medium.ttf", embedded: true},
	{resource: "fonts/GoogleSans-Latin-SemiBold.ttf", embedded: true},
	{resource: "fonts/GoogleSans-Latin-Bold.ttf", embedded: true},
	{resource: "fonts/noto-sans-sc/NotoSansSC-GB2312-Regular.ttf"},
	{resource: "fonts/noto-sans-sc/NotoSansSC-GB2312-Medium.ttf"},
	{resource: "fonts/noto-sans-sc/NotoSansSC-GB2312-SemiBold.ttf"},
	{resource: "fonts/noto-sans-sc/NotoSansSC-GB2312-Bold.ttf"},
}

var (
	preloadedFonts       []string
	embeddedFallbackOnce sync.Once
)

// uiFontFamily puts any user-specified font first, followed by FreeView's
// character-ranged default stack (and DirectWrite's system fallback after it).
func uiFontFamily(userFont string) string {
	custom := strings.TrimSpace(userFont)
	if custom == "" {
		return defaultUIFontFamily
	}
	return custom + ", " + defaultUIFontFamily
}

// nsgo.Fonts accepts resources under the executable directory only. Load
// packaged fonts in one DirectWrite batch before creating the first view.
func bundledFontPaths() []string {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	preloadedFonts = fontResources(filepath.Dir(exe))
	return preloadedFonts
}

func fontResources(dir string) []string {
	var paths []string
	for _, f := range bundledFontNames {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f.resource)))
		if err == nil && info.Mode().IsRegular() {
			paths = append(paths, f.resource)
		}
	}
	return paths
}

func findRepoRoot(start string) string {
	dir := start
	for range 8 {
		if _, err := os.Stat(filepath.Join(dir, "third_party", "fonts", "manifest.json")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	if wd, err := os.Getwd(); err == nil {
		dir = wd
		for range 8 {
			if _, err := os.Stat(filepath.Join(dir, "third_party", "fonts", "manifest.json")); err == nil {
				return dir
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return ""
}

// Development builds outside the resource tree register the embedded faces
// and any locally prepared CJK faces from bytes, without using parent paths
// as nsgo asset names.
func ensureEmbeddedFonts(cx *core.Scope) {
	embeddedFallbackOnce.Do(func() {
		var root string
		for _, f := range bundledFontNames {
			if slices.Contains(preloadedFonts, f.resource) {
				continue
			}
			var data []byte
			var err error
			if f.embedded {
				data, err = embeddedUIFonts.ReadFile(f.resource)
			} else {
				if root == "" {
					exe, _ := os.Executable()
					root = findRepoRoot(filepath.Dir(exe))
					if root == "" {
						break
					}
				}
				data, err = os.ReadFile(filepath.Join(root, ".local", filepath.FromSlash(f.resource)))
				if os.IsNotExist(err) {
					continue
				}
			}
			if err != nil {
				log.Printf("fonts: read %s: %v", f.resource, err)
				continue
			}
			if _, err := cx.RegisterFont(data); err != nil {
				log.Printf("fonts: register %s: %v", f.resource, err)
			}
		}
	})
}
