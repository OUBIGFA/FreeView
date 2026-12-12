package imageconversion

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

// writePackage writes a minimal MSIX: a ZIP holding only the manifest, which
// is all that packageVersion reads.
func writePackage(t *testing.T, manifest string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "FreeView.ImageConversion.msix")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	entry, err := archive.Create("AppxManifest.xml")
	if err == nil {
		_, err = entry.Write([]byte(manifest))
	}
	if err == nil {
		err = archive.Close()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	return path
}

const manifestTemplate = `<?xml version="1.0" encoding="utf-8"?>
<Package xmlns="http://schemas.microsoft.com/appx/manifest/foundation/windows10">
  <Identity Name="FreeView.ImageConversion" ProcessorArchitecture="x64" Version="1.0.4660.22136" />
  <Dependencies><TargetDeviceFamily Name="Windows.Desktop" MinVersion="10.0.22000.0" /></Dependencies>
</Package>`

// The registration that predates the bundled build (the stale 1.0.2.0
// component that silently ignored the compression switch) must be reported,
// and only an installed, different version counts.
func TestMarkOutdatedComparesWithBundledPackage(t *testing.T) {
	bundle := writePackage(t, manifestTemplate)
	cases := []struct {
		name   string
		status Status
		want   bool
	}{
		{"stale registration", Status{Installed: true, Ready: true, Version: "1.0.2.0"}, true},
		{"current registration", Status{Installed: true, Ready: true, Version: "1.0.4660.22136"}, false},
		{"not installed", Status{}, false},
	}
	for _, c := range cases {
		got, err := markOutdated(c.status, bundle)
		if err != nil || got.Outdated != c.want {
			t.Errorf("%s: outdated=%v err=%v, want %v", c.name, got.Outdated, err, c.want)
		}
	}
}

// Development runs have no bundled package; a damaged one is an error rather
// than a silent "up to date".
func TestMarkOutdatedWithoutOrWithBadBundle(t *testing.T) {
	installed := Status{Installed: true, Ready: true, Version: "1.0.2.0"}
	if got, err := markOutdated(installed, filepath.Join(t.TempDir(), "missing.msix")); err != nil || got.Outdated {
		t.Fatalf("missing bundle: %+v %v", got, err)
	}
	if _, err := markOutdated(installed, writePackage(t, `<Package><Identity Name="x" /></Package>`)); err == nil {
		t.Fatal("a bundle without a version was accepted")
	}
	bad := filepath.Join(t.TempDir(), "bad.msix")
	if err := os.WriteFile(bad, []byte("not a zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := markOutdated(installed, bad); err == nil {
		t.Fatal("a damaged bundle was accepted")
	}
}
