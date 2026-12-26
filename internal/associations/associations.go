// Package associations reads the Windows default application for each file
// extension. It intentionally does not write UserChoice, which Windows
// protects with a per-user hash and may reject or undo programmatic changes.
package associations

import "strings"

// Entry is the default application currently associated with one extension.
// The value is suitable for display and may be empty when Windows has no
// association or the platform does not expose one.
type Entry struct {
	Extension   string
	Application string
}

// SettingsURL is the supported Windows surface for changing default apps.
func SettingsURL() string { return settingsURL(registered()) }

func settingsURL(installed bool) string {
	if installed {
		return "ms-settings:defaultapps?registeredAppUser=FreeView"
	}
	return "ms-settings:defaultapps"
}

func snapshot(extensions []string, lookup func(string) string) []Entry {
	entries := make([]Entry, 0, len(extensions))
	seen := make(map[string]struct{}, len(extensions))
	for _, ext := range extensions {
		ext = normalize(ext)
		if ext == "" {
			continue
		}
		if _, ok := seen[ext]; ok {
			continue
		}
		seen[ext] = struct{}{}
		app := ""
		if lookup != nil {
			app = strings.TrimSpace(lookup(ext))
		}
		entries = append(entries, Entry{Extension: ext, Application: app})
	}
	return entries
}

func normalize(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" {
		return ""
	}
	if ext[0] != '.' {
		ext = "." + ext
	}
	return ext
}
