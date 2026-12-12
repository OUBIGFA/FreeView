// Package imageconversion manages the optional Explorer conversion package.
// The package is independent of the viewer and is never installed at startup.
package imageconversion

import (
	"archive/zip"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
)

const PackageName = "FreeView.ImageConversion"
const Publisher = "CN=FreeView, OID.2.25.311729368913984317654407730594956997722=1"

var ErrCanceled = errors.New("component operation canceled")

type Status struct {
	Installed bool
	Ready     bool
	Version   string
	// Outdated: Windows has another build registered than the one shipped
	// with this FreeView. Updating FreeView never re-registers the component
	// (that needs administrator approval), so the old menu and converter
	// stay active until the user updates them in settings.
	Outdated bool
}

func parseStatus(data []byte) (Status, error) {
	var status Status
	if err := json.Unmarshal(data, &status); err != nil {
		return Status{}, fmt.Errorf("read image conversion registration: %w", err)
	}
	if status.Ready && !status.Installed {
		return Status{}, errors.New("invalid image conversion registration")
	}
	return status, nil
}

// markOutdated compares the registered package with the bundled one. A build
// without a bundled package (a development run) has nothing to update to.
func markOutdated(status Status, bundle string) (Status, error) {
	if !status.Installed {
		return status, nil
	}
	version, err := packageVersion(bundle)
	if errors.Is(err, fs.ErrNotExist) {
		return status, nil
	}
	if err != nil {
		return Status{}, fmt.Errorf("read bundled image conversion: %w", err)
	}
	status.Outdated = status.Version != version
	return status, nil
}

// packageVersion reads the identity version of an MSIX, which is a ZIP
// archive. tools/prepare_image_conversion.py derives that version from the
// component sources, so every changed component gets a different one.
func packageVersion(path string) (string, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return "", err
	}
	defer archive.Close()
	file, err := archive.Open("AppxManifest.xml")
	if err != nil {
		return "", err
	}
	defer file.Close()
	var manifest struct {
		Identity struct {
			Version string `xml:"Version,attr"`
		}
	}
	if err := xml.NewDecoder(file).Decode(&manifest); err != nil {
		return "", err
	}
	if manifest.Identity.Version == "" {
		return "", errors.New("package manifest has no version")
	}
	return manifest.Identity.Version, nil
}
