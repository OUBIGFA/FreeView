package catalog

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func names(c *Catalog) []string {
	var out []string
	for _, it := range c.Items {
		out = append(out, it.Name)
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestFolderSortsLikeExplorerAndStartsAtTheOpenedImage(t *testing.T) {
	dir := t.TempDir()
	data := pngBytes(t)
	for _, n := range []string{"img10.png", "img2.png", "IMG1.PNG", "notes.txt", "photo.JPG"} {
		if err := os.WriteFile(filepath.Join(dir, n), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub.png"), 0o755); err != nil {
		t.Fatal(err)
	}
	c, i, err := Open(context.Background(), filepath.Join(dir, "img2.png"), Order{By: "name"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"IMG1.PNG", "img2.png", "img10.png", "photo.JPG"}; !equal(names(c), want) {
		t.Fatalf("order = %v, want %v", names(c), want)
	}
	if i != 1 {
		t.Errorf("index = %d, want 1", i)
	}
	got, err := c.Read(c.Items[i])
	if err != nil || !bytes.Equal(got, data) {
		t.Errorf("Read = %d bytes, %v", len(got), err)
	}
}

func TestOrderByModifiedAndDescending(t *testing.T) {
	dir := t.TempDir()
	data := pngBytes(t)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, n := range []string{"c.png", "a.png", "b.png"} {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		at := base.Add(time.Duration(i) * time.Hour)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	c, _, err := Open(context.Background(), dir, Order{By: "modified", Descending: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"b.png", "a.png", "c.png"}; !equal(names(c), want) {
		t.Fatalf("order = %v, want %v", names(c), want)
	}
}

func TestReopeningImageUsesTheCurrentFolderOrder(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	write := func(name string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("image"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	write("图2.png")
	write("图10.png")
	target := filepath.Join(dir, "图2.png")
	check := func(order Order, next string) {
		t.Helper()
		cat, index, err := Open(context.Background(), target, order)
		if err != nil {
			t.Fatal(err)
		}
		step := 1
		if order.Descending {
			step = -1
		}
		if len(cat.Items) != 2 || cat.Items[index].Path != target || cat.Items[cat.Step(index, step, false)].Name != next {
			t.Fatalf("%+v: opened index %d in %v, want 图2.png next to %s", order, index, names(cat), next)
		}
	}
	check(Order{}, "图10.png")
	if err := os.Rename(filepath.Join(dir, "图10.png"), filepath.Join(dir, "notes.txt")); err != nil {
		t.Fatal(err)
	}
	write("图3.png")
	for _, by := range []string{"name", "size", "modified"} {
		check(Order{By: by}, "图3.png")
		check(Order{By: by, Descending: true}, "图3.png")
	}
}

func TestArchiveListsItsImagesInOrder(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "comic.cbz")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	data := pngBytes(t)
	for _, n := range []string{"ch2/p1.png", "ch1/p10.png", "ch1/p2.png", "readme.txt"} {
		w, err := z.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(data)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	c, i, err := Open(context.Background(), file, Order{By: "name"})
	if err != nil {
		t.Fatal(err)
	}
	if i != 0 || c.Archive != file {
		t.Errorf("index %d, archive %q", i, c.Archive)
	}
	var paths []string
	for _, it := range c.Items {
		paths = append(paths, it.Path)
	}
	if want := []string{"ch1/p2.png", "ch1/p10.png", "ch2/p1.png"}; !equal(paths, want) {
		t.Fatalf("entries = %v, want %v", paths, want)
	}
	got, err := c.Read(c.Items[1])
	if err != nil || !bytes.Equal(got, data) {
		t.Errorf("Read = %d bytes, %v", len(got), err)
	}
}

func TestUnsupportedFileIsAnError(t *testing.T) {
	p := filepath.Join(t.TempDir(), "notes.txt")
	os.WriteFile(p, []byte("x"), 0o644)
	if _, _, err := Open(context.Background(), p, Order{}); err == nil {
		t.Fatal("opened a text file")
	}
}

// APNG is commonly saved with its own extension, including inside comics.
func TestAPNGCanBeOpenedAndListed(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "animation.apng")
	if err := os.WriteFile(file, pngBytes(t), 0o600); err != nil {
		t.Fatal(err)
	}
	c, i, err := Open(context.Background(), file, Order{})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Items) != 1 || c.Items[i].Path != file {
		t.Fatalf("APNG omitted from folder: %+v", c.Items)
	}
}

func TestStepWrapsOnlyWhenLooping(t *testing.T) {
	c := &Catalog{Items: make([]Item, 3)}
	cases := []struct {
		i, d int
		loop bool
		want int
	}{{2, 1, true, 0}, {0, -1, true, 2}, {2, 1, false, 2}, {0, -1, false, 0}, {1, 1, false, 2}}
	for _, tc := range cases {
		if got := c.Step(tc.i, tc.d, tc.loop); got != tc.want {
			t.Errorf("Step(%d, %d, %v) = %d, want %d", tc.i, tc.d, tc.loop, got, tc.want)
		}
	}
	if got := (&Catalog{}).Step(0, 1, true); got != -1 {
		t.Errorf("empty Step = %d", got)
	}
}

func TestRemoveReturnsTheNextItem(t *testing.T) {
	c := &Catalog{Items: []Item{{Name: "a"}, {Name: "b"}, {Name: "c"}}}
	if got := c.Remove(1); got != 1 || c.Items[got].Name != "c" {
		t.Errorf("Remove middle = %d", got)
	}
	if got := c.Remove(1); got != 0 {
		t.Errorf("Remove last = %d", got)
	}
	if got := c.Remove(0); got != -1 {
		t.Errorf("Remove only = %d", got)
	}
}

func TestArchivePathsKeepTheirCase(t *testing.T) {
	c := &Catalog{Archive: "book.zip", Items: []Item{{Path: "A.png"}, {Path: "a.png"}}}
	if i := c.Index("a.png"); i != 1 {
		t.Fatalf("archive index = %d, want 1", i)
	}
	c.Archive = ""
	if i := c.Index("a.png"); i != 0 {
		t.Fatalf("Windows folder index = %d, want 0", i)
	}
}

func TestBeginSelectsTheNamedFileBeforeItsSiblings(t *testing.T) {
	dir := t.TempDir()
	data := pngBytes(t)
	for _, name := range []string{"img1.png", "img10.png", "img2.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(dir, "img2.png")
	c, single, err := Begin(t.Context(), target, Order{})
	if err != nil || !single || len(c.Items) != 1 || c.Items[0].Path != target ||
		c.Items[0].Size != int64(len(data)) || c.Items[0].ModTime.IsZero() {
		t.Fatalf("initial catalog: %+v, single=%v, error=%v", c, single, err)
	}
	if got, err := c.Read(c.Items[0]); err != nil || !bytes.Equal(got, data) {
		t.Fatal("target is not readable", err)
	}
	full, single, err := Begin(t.Context(), dir, Order{Descending: true})
	if err != nil || single || !equal(names(full), []string{"img10.png", "img2.png", "img1.png"}) {
		t.Fatalf("directory order: %+v, single=%v, error=%v", full, single, err)
	}
}
