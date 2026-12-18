package main

import (
	"embed"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

// defaultUIFontFamily matches characters by Unicode range across FreeView's
// process-private static font families:
//   - FreeView Digits (Google Sans Code, U+0030-U+0039)
//   - FreeView Sans (Google Sans, Latin & UI symbols excluding digits)
//   - FreeView CJK (Noto Sans SC, GB2312 & CJK punctuation)
// Missing glyphs automatically fall back to Windows system fonts via DirectWrite.
const defaultUIFontFamily = "FreeView Digits, FreeView Sans, FreeView CJK"

//go:embed fonts/*.ttf
var embeddedUIFonts embed.FS

var bundledFontNames = []struct {
	resource string
	devRel   string
	embedded string
}{
	{resource: "fonts/GoogleSansCode-Digits-Regular.ttf", devRel: "cmd/freeview/fonts/GoogleSansCode-Digits-Regular.ttf", embedded: "fonts/GoogleSansCode-Digits-Regular.ttf"},
	{resource: "fonts/GoogleSansCode-Digits-Medium.ttf", devRel: "cmd/freeview/fonts/GoogleSansCode-Digits-Medium.ttf", embedded: "fonts/GoogleSansCode-Digits-Medium.ttf"},
	{resource: "fonts/GoogleSansCode-Digits-SemiBold.ttf", devRel: "cmd/freeview/fonts/GoogleSansCode-Digits-SemiBold.ttf", embedded: "fonts/GoogleSansCode-Digits-SemiBold.ttf"},
	{resource: "fonts/GoogleSansCode-Digits-Bold.ttf", devRel: "cmd/freeview/fonts/GoogleSansCode-Digits-Bold.ttf", embedded: "fonts/GoogleSansCode-Digits-Bold.ttf"},
	{resource: "fonts/GoogleSans-Latin-Regular.ttf", devRel: "cmd/freeview/fonts/GoogleSans-Latin-Regular.ttf", embedded: "fonts/GoogleSans-Latin-Regular.ttf"},
	{resource: "fonts/GoogleSans-Latin-Medium.ttf", devRel: "cmd/freeview/fonts/GoogleSans-Latin-Medium.ttf", embedded: "fonts/GoogleSans-Latin-Medium.ttf"},
	{resource: "fonts/GoogleSans-Latin-SemiBold.ttf", devRel: "cmd/freeview/fonts/GoogleSans-Latin-SemiBold.ttf", embedded: "fonts/GoogleSans-Latin-SemiBold.ttf"},
	{resource: "fonts/GoogleSans-Latin-Bold.ttf", devRel: "cmd/freeview/fonts/GoogleSans-Latin-Bold.ttf", embedded: "fonts/GoogleSans-Latin-Bold.ttf"},
	{resource: "fonts/noto-sans-sc/NotoSansSC-GB2312-Regular.ttf", devRel: ".local/fonts/noto-sans-sc/NotoSansSC-GB2312-Regular.ttf"},
	{resource: "fonts/noto-sans-sc/NotoSansSC-GB2312-Medium.ttf", devRel: ".local/fonts/noto-sans-sc/NotoSansSC-GB2312-Medium.ttf"},
	{resource: "fonts/noto-sans-sc/NotoSansSC-GB2312-SemiBold.ttf", devRel: ".local/fonts/noto-sans-sc/NotoSansSC-GB2312-SemiBold.ttf"},
	{resource: "fonts/noto-sans-sc/NotoSansSC-GB2312-Bold.ttf", devRel: ".local/fonts/noto-sans-sc/NotoSansSC-GB2312-Bold.ttf"},
}

var (
	preloadedEmbeddedFonts bool
	embeddedFallbackOnce   sync.Once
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

// bundledFontPaths returns slash-separated paths under the executable directory
// for nsgo.Fonts so all 12 static weights load in one DirectWrite batch before
// the first view is created. In development runs it locates the repo's font
// directories relative to the executable.
func bundledFontPaths() []string {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	exeDir := filepath.Dir(exe)
	repoRoot := findRepoRoot(exeDir)
	var paths []string
	embeddedCount := 0
	for _, f := range bundledFontNames {
		installed := filepath.Join(exeDir, filepath.FromSlash(f.resource))
		if info, err := os.Stat(installed); err == nil && !info.IsDir() {
			paths = append(paths, f.resource)
			if f.embedded != "" {
				embeddedCount++
			}
			continue
		}
		if repoRoot != "" {
			devPath := filepath.Join(repoRoot, filepath.FromSlash(f.devRel))
			if info, err := os.Stat(devPath); err == nil && !info.IsDir() {
				if rel, err := filepath.Rel(exeDir, devPath); err == nil {
					paths = append(paths, filepath.ToSlash(rel))
					if f.embedded != "" {
						embeddedCount++
					}
				}
			}
		}
	}
	preloadedEmbeddedFonts = embeddedCount == 8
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

// ensureEmbeddedFonts registers the embedded Digits and Latin faces if a
// standalone binary was launched without its sibling fonts/ directory.
func ensureEmbeddedFonts(cx *core.Scope) {
	if preloadedEmbeddedFonts {
		return
	}
	embeddedFallbackOnce.Do(func() {
		for _, f := range bundledFontNames {
			if f.embedded == "" {
				continue
			}
			data, err := embeddedUIFonts.ReadFile(f.embedded)
			if err != nil {
				log.Printf("fonts: read embedded %s: %v", f.embedded, err)
				continue
			}
			if _, err := cx.RegisterFont(data); err != nil {
				log.Printf("fonts: register %s: %v", f.embedded, err)
			}
		}
	})
}
