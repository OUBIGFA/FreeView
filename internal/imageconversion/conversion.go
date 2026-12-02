// Package imageconversion manages the optional Explorer conversion package.
// The package is independent of the viewer and is never installed at startup.
package imageconversion

import (
	"encoding/json"
	"errors"
	"fmt"
)

const PackageName = "FreeView.ImageConversion"
const Publisher = "CN=FreeView, OID.2.25.311729368913984317654407730594956997722=1"

var ErrCanceled = errors.New("component operation canceled")

type Status struct {
	Installed bool
	Ready     bool
	Version   string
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
