package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDesignPreviewsDefaultOffAndPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	for _, data := range []string{"", "fit: window\n", "design_previews: false\n"} {
		os.WriteFile(path, []byte(data), 0600)
		c, err := Load(path)
		if err != nil || c.DesignPreviews {
			t.Fatalf("must default off: %v", err)
		}
	}
	c := Default()
	c.DesignPreviews = true
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil || !c.DesignPreviews {
		t.Fatalf("not persisted: %v", err)
	}
}
