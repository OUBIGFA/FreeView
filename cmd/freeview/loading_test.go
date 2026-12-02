package main

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/OUBIGFA/FreeView/internal/catalog"
	"github.com/OUBIGFA/FreeView/internal/picture"
)

func TestInfoReportsLiveFileCache(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {40, 30}, "b.png": {50, 40}, "c.png": {60, 50}})
	cat, _, err := catalog.Open(context.Background(), dir, catalog.Order{})
	if err != nil {
		t.Fatal(err)
	}
	app, v := inspectViewer(t)
	// Hold both readers so the first selection and a superseding selection
	// can be inspected before any file reaches the cache.
	v.readSlots <- struct{}{}
	v.readSlots <- struct{}{}
	app.Post(func() {
		v.info.Set(true)
		v.setCatalog(cat, 0)
		v.show(1)
	})
	app.Settle()
	if !app.Exists("id:info-diagnostics") {
		t.Error("no file cache status while the first image is loading")
	} else if got := infoContents(app); !strings.Contains(got, "Current image\nLoading\nb.png") || !strings.Contains(got, "Live cache\nImages cached\n0") {
		t.Errorf("pending selection = %q", got)
	}
	if got := infoContents(app); !strings.Contains(got, "Previous: Queued") || !strings.Contains(got, "Next: Not cached") ||
		!strings.HasSuffix(got, "Window totals\nHits 0 · Reads 0 · Evictions 0") {
		t.Errorf("queued reads cannot count as started: %q", got)
	}
	<-v.readSlots
	<-v.readSlots
	waitInfo(t, app, "Current image\nLoaded")
	waitInfo(t, app, "Live cache\nImages cached\n3")
	waitInfo(t, app, "Previous: Ready")
	waitInfo(t, app, "Next: Ready")
	app.Key("right")
	waitInfo(t, app, "Current image\nCache hit")
	waitInfo(t, app, "Live cache\nImages cached\n3")
	// Removing a neighbor changes the total without changing the shown image.
	app.Post(func() { v.dropItem(cat.Items[0].Path) })
	app.Settle()
	if got := infoContents(app); !strings.Contains(got, "c.png") || !strings.Contains(got, "Current image\nCache hit") || !strings.Contains(got, "Live cache\nImages cached\n2") {
		t.Errorf("after removal = %q", got)
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "broken.png"), []byte("invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.DropFiles("id:viewport", fileURI(other))
	waitInfo(t, app, "Current image\nLoad failed")
	waitInfo(t, app, "Live cache\nImages cached\n0")
	if got := infoContents(app); !strings.HasSuffix(got, "Window totals\nHits 1 · Reads 4 · Evictions 0") ||
		strings.Contains(got, "Previous:") || strings.Contains(got, "Next:") {
		t.Errorf("changing folder or removing a file changed the window totals: %q", got)
	}
}

func TestCacheEvictionsFollowCapacityWhilePanelIsClosed(t *testing.T) {
	files := map[string][2]int{}
	for i := range 8 {
		files[fmt.Sprintf("%d.png", i)] = [2]int{40 + i, 30}
	}
	dir := folder(t, files)
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "0.png")))
	for i := range 8 {
		if i > 0 {
			app.Key("right")
		}
		name := fmt.Sprintf("%d.png", i)
		app.WaitUntil(time.Second, func() bool { return v.img.Get().item.Name == name && len(v.reads) == 0 })
	}
	app.Key("i")
	waitInfo(t, app, "Current image\nCache hit")
	waitInfo(t, app, "Live cache\nImages cached\n6")
	// With successful reads, no invalidations and a single folder, every
	// file read is either still resident or was evicted exactly once per stay.
	var hits, reads, evictions int
	footer := infoContents(app)
	i := strings.LastIndex(footer, "Window totals")
	if i < 0 {
		t.Fatal("missing window totals")
	}
	n, err := fmt.Sscanf(footer[i:], "Window totals\nHits %d · Reads %d · Evictions %d", &hits, &reads, &evictions)
	if err != nil || n != 3 || reads < 8 || evictions != reads-6 || hits != 7 {
		t.Fatalf("unexpected totals after eight sequential selections: %q", footer[i:])
	}
}

// File bytes remaining in the cache must not disguise a second decode when
// returning to a recently shown picture beyond the two adjacent pictures.
func TestCachedPicturesKeepTheirDecodedViews(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {40, 30}, "b.png": {40, 30}, "c.png": {40, 30}, "d.png": {40, 30}})
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "a.png")))
	app.Key("i")
	waitInfo(t, app, "a.png")
	for _, name := range []string{"b.png", "c.png", "d.png"} {
		app.Key("right")
		waitInfo(t, app, name)
	}
	// Finish read-ahead, then return two positions without delivering a load
	// event: a retained decoded view must present the picture immediately.
	app.WaitUntil(time.Second, func() bool { return len(v.reads) == 0 })
	loadImages(app)
	app.Post(func() {
		item := v.cat.Items[1]
		if _, ok := v.cache[item.Path]; !ok {
			t.Error("test image must still be in the file cache")
			return
		}
		v.show(1)
		if v.img.Get().item.Path != item.Path || !v.next.src.Empty() {
			t.Error("cached, previously shown image waits for another decode")
		}
	})
	app.Settle()
}

// Unvisited look-ahead must not evict a just-viewed image in a larger folder.
// The old three-view implementation and speculative-as-recent LRU both fail.
func TestReadAheadKeepsRecentlyViewedPictures(t *testing.T) {
	files := map[string][2]int{}
	for i := range 10 {
		files[fmt.Sprintf("%02d.png", i)] = [2]int{40, 30}
	}
	dir := folder(t, files)
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "00.png")))
	app.Key("i")
	waitInfo(t, app, "00.png")
	for i := range 4 {
		if i > 0 {
			app.Key("right")
			waitInfo(t, app, fmt.Sprintf("%02d.png", i))
		}
		app.WaitUntil(time.Second, func() bool { return len(v.reads) == 0 })
		// Each completion can start the next bounded speculative decode.
		for range imageViews {
			loadImages(app)
		}
	}
	app.Post(func() {
		for _, i := range []int{0, 1, 2} {
			v.show(i)
			if v.img.Get().item.Path != v.cat.Items[i].Path || !v.next.src.Empty() {
				t.Errorf("recent image %d was displaced by speculative reads", i)
			}
		}
	})
	app.Settle()
}

func TestPixelCacheReusesNativeView(t *testing.T) {
	app, v := inspectViewer(t)
	app.Post(func() {
		v.cat = &catalog.Catalog{Items: []catalog.Item{{Path: "a.bmp", Name: "a.bmp"}, {Path: "b.bmp", Name: "b.bmp"}}}
		v.count.Set(2)
		for _, item := range v.cat.Items {
			v.remember(item.Path, picture.Picture{Pixels: image.NewRGBA(image.Rect(0, 0, 40, 30)), Width: 40, Height: 30, Format: "bmp", Orientation: 1})
		}
	})
	app.Settle()
	first := -1
	for _, i := range []int{0, 1, 0} {
		app.Post(func() { v.show(i) })
		app.Settle()
		app.WaitUntil(time.Second, func() bool { return v.img.Get().item.Path == v.cat.Items[i].Path })
		if i == 0 {
			app.Post(func() {
				if first >= 0 && v.front.Get() != first {
					t.Error("pixel cache repeated upload")
				}
				first = v.front.Get()
			})
			app.Settle()
		}
	}

}

func TestLeavingAnimationReleasesHiddenPlayback(t *testing.T) {
	dir := folder(t, map[string][2]int{"b.png": {40, 30}})
	path := filepath.Join(dir, "a.gif")
	if err := os.WriteFile(path, animationBytes(t, "gif"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, v := inspectViewer(t)
	app.DropFiles("id:viewport", fileURI(path))
	app.Key("i")
	waitInfo(t, app, "a.gif")
	old := 0
	app.Post(func() { old = v.front.Get() })
	app.Settle()
	app.Key("right")
	waitInfo(t, app, "b.png")
	app.Post(func() {
		if len(v.slots[old].Get().Data) != 0 || v.extras.player != nil {
			t.Error("hidden animated source still owns its native playback timer")
		}
	})
	app.Settle()
}

// The front image and selection remain usable when decoded retention reaches
// its byte budget; only unselected hidden views can be released.
func TestDecodedViewsRespectByteBudget(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {40, 30}, "b.png": {40, 30}, "c.png": {40, 30}, "d.png": {40, 30}})
	cat, _, err := catalog.Open(context.Background(), dir, catalog.Order{})
	if err != nil {
		t.Fatal(err)
	}
	app, v := inspectViewer(t)
	app.Post(func() {
		v.cat = cat
		v.count.Set(len(cat.Items))
		for _, item := range cat.Items {
			pic, err := readPicture(cat, item)
			if err != nil {
				t.Error(err)
				return
			}
			v.remember(item.Path, pic)
		}
	})
	app.Settle()
	for i := range cat.Items {
		app.Post(func() { v.show(i) })
		app.Settle()
		app.WaitUntil(time.Second, func() bool { return v.img.Get().item.Path == cat.Items[i].Path })
	}
	app.Post(func() {
		old := cacheBytes
		cacheBytes = 40 * 30 * 4 * 2
		defer func() { cacheBytes = old }()
		v.warm()
		if v.slots[v.front.Get()].Get().Empty() {
			t.Error("retention evicted the displayed image")
		}
		count := 0
		for _, s := range v.slots {
			if !s.Get().Empty() {
				count++
			}
		}
		if count > 2 {
			t.Errorf("retained %d decoded views under a two-image budget", count)
		}
	})
	app.Settle()
}
