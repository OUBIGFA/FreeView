package catalog

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDesignFormatsAreOptInInFoldersAndArchives(t *testing.T) {
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "designs.zip"))
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for _, name := range []string{"a.AI", "b.eps", "c.pdf", "d.psd", "e.svg"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte("fixture"))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	for _, target := range []string{dir, filepath.Join(dir, "designs.zip")} {
		for _, enabled := range []bool{false, true} {
			c, _, err := Open(context.Background(), target, Order{DesignPreviews: enabled})
			if err != nil {
				t.Fatal(err)
			}
			want := 2
			if enabled {
				want = 5
			}
			if len(c.Items) != want {
				t.Fatalf("%s enabled=%v: %v", target, enabled, names(c))
			}
		}
	}
	if _, _, err := Open(context.Background(), filepath.Join(dir, "a.AI"), Order{}); err == nil {
		t.Fatal("disabled AI opened")
	}
	c, index, err := Open(context.Background(), filepath.Join(dir, "c.pdf"), Order{DesignPreviews: true})
	if err != nil || c.Items[index].Name != "c.pdf" {
		t.Fatalf("selected PDF: %v", err)
	}
}
