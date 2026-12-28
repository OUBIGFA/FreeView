package main

import (
	"context"
	"image"
	"path/filepath"
	"testing"
	"time"

	"github.com/OUBIGFA/FreeView/internal/catalog"
	"github.com/OUBIGFA/FreeView/internal/picture"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

func TestLaunchReusesPreparedPixelsAndOriginal(t *testing.T) {
	dir := folder(t, map[string][2]int{"b.png": {1200, 600}, "a.png": {30, 20}})
	target := filepath.Join(dir, "b.png")
	l := prepareLaunch(target, settings.Default(), 800, 600)
	<-l.ready
	if l.err != nil || l.pixels == nil || l.pixels.Rect.Dx() != 800 || l.pic.Pixels != nil {
		t.Fatalf("launch: %v, %v", l.request, l.err)
	}
	app, v := inspectViewer(t)
	app.Post(func() { v.launch = l; v.rasterSlots = l.slots; v.open(target) })
	app.WaitUntil(2*time.Second, func() bool { return v.img.Get().item.Path == target && v.count.Get() == 2 })
	app.Post(func() {
		if v.launch != nil || v.index.Get() != 1 || v.img.Get().cat != v.cat || v.slots[v.front.Get()].Get().Pixels != l.pixels {
			t.Error("directory merge did not preserve prepared selection")
		}
		p := v.cache[target]
		if p.Pixels != nil || len(p.Data) == 0 || &p.Data[0] != &l.pic.Data[0] {
			t.Error("original bytes were reread or replaced")
		}
		v.zoomTo(1, v.center())
	})
	app.WaitUntil(2*time.Second, func() bool { return v.slots[v.front.Get()].Get().Pixels.Rect.Dx() == 1200 })
}

func TestFolderMergeReplaysStepsAndDoesNotRedirectMissingTarget(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {20, 30}, "b.png": {22, 32}, "c.png": {24, 34}})
	path := filepath.Join(dir, "b.png")
	cat, _, err := catalog.Begin(t.Context(), path, catalog.Order{})
	if err != nil {
		t.Fatal(err)
	}
	full, _, err := catalog.Open(t.Context(), dir, catalog.Order{})
	if err != nil {
		t.Fatal(err)
	}
	app, v := inspectViewer(t)
	app.Post(func() {
		v.setCatalog(cat, 0)
		_, cancel := context.WithCancel(t.Context())
		v.scan = &directoryScan{cancel: cancel}
		v.step(1)
		v.step(1)
		scan := v.scan
		v.stopScan()
		v.completeFolder(cat, path, &catalog.Catalog{Items: full.Items[:1]}, scan)
		if len(cat.Items) != 1 || cat.Items[0].Path != path {
			t.Error("missing target changed selection")
		}
		v.completeFolder(cat, path, full, scan)
	})
	app.WaitUntil(time.Second, func() bool { return v.img.Get().item.Name == "a.png" && v.count.Get() == 3 && v.index.Get() == 0 })
}

func TestFolderMergeRespectsEndpointsAndRemovals(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {20, 30}, "b.png": {22, 32}, "c.png": {24, 34}})
	path := filepath.Join(dir, "a.png")
	for _, removed := range []bool{false, true} {
		cat, _, err := catalog.Begin(t.Context(), path, catalog.Order{})
		if err != nil {
			t.Fatal(err)
		}
		full, _, err := catalog.Open(t.Context(), dir, catalog.Order{})
		if err != nil {
			t.Fatal(err)
		}
		app, v := inspectViewer(t)
		app.Post(func() {
			cfg := v.cfg.Get()
			cfg.Loop = false
			v.cfg.Set(cfg)
			v.setCatalog(cat, 0)
			if removed {
				v.dropItem(path)
				v.completeFolder(cat, path, full, &directoryScan{})
				return
			}
			v.scan = &directoryScan{cancel: func() {}}
			v.step(1)
			v.run(settings.Last, nil)
			v.step(1)
			v.step(-1)
			scan := v.scan
			v.stopScan()
			v.completeFolder(cat, path, full, scan)
		})
		app.WaitUntil(2*time.Second, func() bool { return v.img.Get().item.Name == "b.png" })
		app.Post(func() {
			if removed && (v.count.Get() != 2 || v.cat.Index(path) >= 0 || v.openErr.Get() != "") {
				t.Error("scan resurrected the removed file or left the folder empty")
			}
		})
		app.Settle()
	}
}

func TestRapidNavigationUsesThumbnailOnlyUntilFinalDecode(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {450, 240}, "b.png": {460, 240}, "c.png": {470, 240}, "d.png": {480, 240}})
	cat, _, err := catalog.Open(t.Context(), dir, catalog.Order{})
	if err != nil {
		t.Fatal(err)
	}
	pics := make([]picture.Picture, len(cat.Items))
	for i, item := range cat.Items {
		pics[i], err = readPicture(cat, item)
		if err != nil {
			t.Fatal(err)
		}
	}
	app, v := inspectViewer(t)
	first := image.NewRGBA(image.Rect(0, 0, 64, 32))
	last := image.NewRGBA(image.Rect(0, 0, 72, 36))
	app.Post(func() {
		v.cat = cat
		v.count.Set(len(cat.Items))
		v.index.Set(0)
		for i, item := range cat.Items {
			v.remember(item.Path, pics[i])
		}
		v.extras.thumbs[thumbKey(cat, cat.Items[2])] = first
		v.extras.thumbs[thumbKey(cat, cat.Items[3])] = last
		v.show(1)
		v.show(2)
		a := v.front.Get()
		if v.ready[a] || !v.rasters[a].preview || v.slots[a].Get().Pixels != first || v.img.Get().item.Name != "c.png" {
			t.Error("did not borrow the selected thumbnail")
		}
		v.show(3)
		if !v.slots[a].Get().Empty() || v.rasters[a].cancel != nil {
			t.Error("old preview or pending work survived")
		}
		if p := v.slots[v.front.Get()].Get().Pixels; p != last || v.img.Get().item.Name != "d.png" || len(v.img.Get().pic.Data) == 0 {
			t.Error("thumbnail replaced original identity")
		}
	})
	app.WaitUntil(2*time.Second, func() bool {
		k := v.front.Get()
		p := v.slots[k].Get().Pixels
		return v.img.Get().item.Name == "d.png" && v.ready[k] && !v.rasters[k].preview && p != nil && p.Rect.Dx() == 480
	})
	app.Post(func() {
		if v.extras.thumbs[thumbKey(cat, cat.Items[2])] != first {
			t.Error("navigation consumed the strip cache")
		}
	})
	app.Settle()
}
