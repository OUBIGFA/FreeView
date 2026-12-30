package main

// Loading, read-ahead and decoded display slots share one lifecycle here.
// Only the engine goroutine mutates this state; workers return through Post.
import (
	"context"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/catalog"
	"github.com/OUBIGFA/FreeView/internal/designpreview"
	"github.com/OUBIGFA/FreeView/internal/picture"
	"github.com/OUBIGFA/FreeView/internal/scene3d"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

// open shows target: an image in its folder, a folder or an archive.
func (v *viewer) open(target string) {
	v.openSeq++
	seq := v.openSeq
	cfg := v.cfg.Get()
	if !cfg.DesignPreviews && designpreview.Supports(target) && !catalog.IsImage(target) {
		v.pendingDesign = target
		v.openErr.Set(locales.DesignDisabled(v.cx))
		v.reveal()
		return
	}
	v.pendingDesign = ""
	order := catalog.Order{By: string(cfg.Sort), Descending: cfg.SortDescending, DesignPreviews: cfg.DesignPreviews}
	go func() {
		cat, single, err := catalog.Begin(context.Background(), target, order)
		v.cx.Post(func() {
			if seq != v.openSeq {
				return
			}
			if err != nil {
				v.launch = nil
				v.openErr.Set(locales.OpenFailed(v.cx, filepath.Base(target), err.Error()))
				v.reveal()
				return
			}
			v.setCatalog(cat, 0)
			if single {
				v.scanFolder(cat, order)
			}
		})
	}()
}

// The single-item catalog stays the owner of the read, slots and thumbnails.
// Only replace its item list. Reopening it would discard the first decode.
type directoryScan struct {
	cancel context.CancelFunc
	steps  []int
	edge   settings.Action
}

func (v *viewer) stopScan() {
	if v.scan != nil {
		v.scan.cancel()
		v.scan = nil
	}
}

func (v *viewer) scanFolder(cat *catalog.Catalog, order catalog.Order) {
	ctx, cancel := context.WithCancel(context.Background())
	scan := &directoryScan{cancel: cancel}
	v.scan = scan
	path := cat.Items[0].Path
	go func() {
		defer cancel()
		full, _, err := catalog.Open(ctx, cat.Dir, order)
		if ctx.Err() != nil {
			return
		}
		v.cx.Post(func() {
			if v.scan != scan || v.cat != cat {
				return
			}
			v.scan = nil
			if err != nil {
				// A readable file may live in a directory we cannot list.
				v.flash(locales.OpenFailed(v.cx, cat.Title(), err.Error()))
				return
			}
			if len(cat.Items) == 1 && cat.Items[0].Path != path {
				// A rename can straddle the directory read. Re-enumerate
				// using the new name without discarding the displayed image.
				v.scanFolder(cat, order)
				v.scan.edge, v.scan.steps = scan.edge, scan.steps
				return
			}
			v.completeFolder(cat, path, full, scan)
		})
	}()
}

func (v *viewer) completeFolder(cat *catalog.Catalog, path string, full *catalog.Catalog, scan *directoryScan) {
	i := full.Index(path)
	if len(cat.Items) == 0 {
		// A move or deletion during enumeration must not resurrect the file
		// or leave the viewer reporting an empty folder with siblings.
		if i >= 0 {
			i = full.Remove(i)
		}
		v.setCatalog(full, max(0, i))
		return
	}
	if i < 0 {
		return // never substitute the first file for a missing target
	}
	full.Items[i].Path = path // preserve the exact cache key, including case
	cat.Items = full.Items
	v.cx.Batch(func() {
		v.count.Set(len(cat.Items))
		v.index.Set(i)
	})
	start := i
	switch scan.edge {
	case settings.First:
		start = 0
	case settings.Last:
		start = len(cat.Items) - 1
	}
	// Apply in order. Opposite steps do not cancel at a non-looping edge.
	for _, delta := range scan.steps {
		start = cat.Step(start, delta, v.cfg.Get().Loop)
	}
	if start != i {
		v.show(start)
		return
	}
	if _, ready := v.cache[path]; ready {
		v.prefetch(i)
		v.warm()
		if v.img.Get().cat == cat {
			v.prefetchStrip()
		}
	}
}

func (v *viewer) setCatalog(cat *catalog.Catalog, i int) {
	v.stopScan()
	v.openSeq++
	v.loadSeq++
	v.cancelReads()
	v.extras.thumbCancel()
	v.extras.thumbWork, v.extras.thumbCancel = context.WithCancel(context.Background())
	v.extras.thumbAsked = map[string]bool{}
	v.next = shown{}
	v.direction = 1
	v.lastStep, v.settleStep = time.Time{}, time.Time{}
	for k := range v.slots {
		if k != v.front.Get() {
			v.clearSlot(k)
		}
	}
	v.cat = cat
	v.cx.Batch(func() {
		v.resetFileCache()
		v.index.Set(-1)
		v.count.Set(len(cat.Items))
		v.openErr.Set("")
		if len(cat.Items) == 0 {
			v.openErr.Set(locales.FolderEmpty(v.cx, cat.Title()))
			v.commit(shown{}, v.front.Get())
			return
		}
		if cat.Archive != "" {
			desktop.AddRecentFile(v.cx, cat.Archive)
		}
		v.show(i)
	})
}

// show loads the item at i and shows it once it is ready; a later show
// supersedes a load still running.
func (v *viewer) show(i int) {
	if v.cat == nil || i < 0 || i >= len(v.cat.Items) {
		return
	}
	defer v.cacheChanged() // a jump can cancel neighbors while the new selection reuses an existing job
	old := v.index.Get()
	item := v.cat.Items[i]
	if old >= 0 && old != i {
		now := time.Now()
		// Delay only if the previous selection is still pending or the
		// strip can show the target now. Keep up with ordinary steps.
		const repeatInterval = 40 * time.Millisecond
		pending := v.img.Get().seq != v.loadSeq || v.rasters[v.front.Get()].preview
		if now.Sub(v.lastStep) < repeatInterval && (pending || v.extras.thumbs[thumbKey(v.cat, item)] != nil) {
			v.settleStep = now.Add(repeatInterval)
		} else {
			v.settleStep = time.Time{}
		}
		v.lastStep = now
		if v.cat.Step(old, 1, v.cfg.Get().Loop) == i {
			v.direction = 1
		} else if v.cat.Step(old, -1, v.cfg.Get().Loop) == i || i < old {
			v.direction = -1
		} else {
			v.direction = 1
		}
	}
	v.index.Set(i)
	v.loadSeq++
	v.next = shown{}
	if delay := time.Until(v.settleStep); delay > 0 {
		seq := v.loadSeq
		v.cx.AfterFunc(delay, func() {
			if v.loadSeq == seq {
				v.settleStep = time.Time{}
				v.warm()
			}
		})
	}
	// Cancel queued work outside the current image and its neighbors.
	// An already running codec finishes, but cannot change this selection.
	wanted := map[string]bool{item.Path: true}
	for _, j := range v.ahead(i) {
		wanted[v.cat.Items[j].Path] = true
	}
	for path, job := range v.reads {
		if !wanted[path] {
			job.cancel()
			delete(v.reads, path)
		}
	}
	for k := range v.slots {
		if v.rasters[k].waiting {
			if k != v.front.Get() {
				v.clearSlot(k)
				continue
			}
			// Keep the last visible thumbnail until the next commit but
			// prevent its delayed decode from occupying a worker.
			if v.rasters[k].preview {
				v.rasters[k].cancel()
				v.rasters[k].seq++
			}
		}
		if k == v.front.Get() || v.ready[k] {
			continue
		}
		keep := false
		for path := range wanted {
			if p, ok := v.cache[path]; ok && v.slotMatches(k, core.ImageSource{Data: p.Data, Pixels: p.Pixels}) {
				keep = true
				break
			}
		}
		if !keep {
			v.clearSlot(k)
		}
	}
	if pic, ok := v.cache[item.Path]; ok {
		stats := v.cacheStats.GetUntracked()
		stats.hits++
		v.cacheStats.Set(stats)
		v.cacheOrder = append(slices.DeleteFunc(v.cacheOrder, func(p string) bool { return p == item.Path }), item.Path)
		v.present(item, pic, nil, true)
		v.prefetch(i)
		return
	}
	v.loadingName.Set(item.Name)
	v.read(item, v.loadSeq)
}

// pictureRead unifies foreground and speculative reads. Navigation can
// promote an in-flight prefetch without reading or decoding the file twice.
type pictureRead struct {
	cancel    context.CancelFunc
	selection uint64 // 0 for a speculative read
	started   bool   // published on the engine after the worker acquires a reader
}

// Totals follow the window across catalogs. A foreground selection can reuse
// a background job, so count reads at worker start, once for that actual job.
type cacheStats struct {
	hits, reads, evictions, active int
}

func (v *viewer) cacheChanged() {
	if v.info.GetUntracked() {
		v.cacheRevision.Update(func(n int) int { return n + 1 })
	}
}

func (v *viewer) cancelReads() {
	for path, job := range v.reads {
		job.cancel()
		delete(v.reads, path)
	}
}

func (v *viewer) read(item catalog.Item, selection uint64) {
	if job := v.reads[item.Path]; job != nil {
		if selection != 0 {
			job.selection = selection
		}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &pictureRead{cancel: cancel, selection: selection}
	v.reads[item.Path] = job
	v.cacheChanged()
	cat := v.cat
	design := v.cfg.Get().DesignPreviews
	var launch *launchPicture
	if selection != 0 && v.launch != nil {
		if cat.Archive == "" && strings.EqualFold(v.launch.path, item.Path) && !(design && designpreview.Supports(item.Name)) {
			launch = v.launch
		}
		v.launch = nil
	}
	load := func() {
		defer cancel()
		select {
		case v.readSlots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-v.readSlots }()
		if ctx.Err() != nil {
			return
		}
		v.cx.Post(func() {
			job.started = true
			stats := v.cacheStats.GetUntracked()
			stats.reads++
			stats.active++
			v.cacheStats.Set(stats)
			v.cacheChanged()
		})
		var pic picture.Picture
		var err error
		if launch != nil {
			<-launch.ready
			pic, err = launch.pic, launch.err
		} else {
			pic, err = readPictureWithDesign(ctx, cat, item, design)
		}
		v.cx.Post(func() {
			stats := v.cacheStats.GetUntracked()
			stats.active--
			v.cacheStats.Set(stats)
			if cat != v.cat || v.reads[item.Path] != job {
				return
			}
			defer v.cacheChanged()
			delete(v.reads, item.Path)
			if err == nil {
				v.remember(item.Path, pic)
			}
			if job.selection != 0 && job.selection == v.loadSeq {
				if launch != nil && err == nil {
					v.adoptLaunch(launch)
				}
				v.present(item, pic, err, false)
				v.prefetch(v.index.Get())
			}
			v.warm()
		})
	}
	if (design && designpreview.Supports(item.Name)) || catalog.IsModel3D(item.Name) {
		// New document and 3D renders share the two low-priority enhancement workers;
		// existing ordinary-image reads never wait for their parsing.
		background(ctx, load)
	} else {
		go load()
	}
}

func readPicture(cat *catalog.Catalog, item catalog.Item) (picture.Picture, error) {
	return readPictureWithDesign(context.Background(), cat, item, false)
}

func readPictureWithDesign(ctx context.Context, cat *catalog.Catalog, item catalog.Item, enabled bool) (picture.Picture, error) {
	if catalog.IsModel3D(item.Name) {
		if err := ctx.Err(); err != nil {
			return picture.Picture{}, err
		}
		if scene3d.IsThree(item.Name) {
			var archiveData []byte
			pathHint := item.Name
			if cat != nil && cat.Archive == "" && item.Path != "" {
				pathHint = item.Path
			} else {
				var err error
				archiveData, err = cat.Read(item)
				if err != nil {
					return picture.Picture{}, err
				}
			}
			sc := scene3d.NewThreeScene(pathHint, archiveData)
			placeholder := image.NewRGBA(image.Rect(0, 0, 1, 1))
			placeholder.SetRGBA(0, 0, color.RGBA{R: 24, G: 24, B: 24, A: 255})
			return picture.Picture{
				Pixels:      placeholder,
				Scene3D:     sc,
				Width:       1,
				Height:      1,
				Format:      strings.ToLower(sc.Format),
				Orientation: 1,
			}, nil
		}
		data, err := cat.Read(item)
		if err != nil {
			return picture.Picture{}, err
		}
		pathHint := item.Name
		if cat != nil && cat.Archive == "" && item.Path != "" {
			pathHint = item.Path
		}
		sc, err := scene3d.Parse(data, pathHint)
		if err != nil {
			return picture.Picture{}, err
		}
		if sc.Thumbnail == nil && len(sc.Gallery) > 0 {
			sc.Thumbnail = sc.Gallery[0].Image
		}
		thumb := sc.Thumbnail
		if thumb == nil {
			return picture.Picture{}, scene3d.ErrNoPreview
		}
		return picture.Picture{
			Pixels:      thumb,
			Scene3D:     sc,
			Width:       thumb.Bounds().Dx(),
			Height:      thumb.Bounds().Dy(),
			Format:      strings.ToLower(sc.Format),
			Orientation: 1,
		}, nil
	}
	data, err := cat.Read(item)
	if err != nil {
		return picture.Picture{}, err
	}
	// PSD/PSB retain full-image decoding; the upstream preview is a
	// fallback, so opting in cannot replace a good original with a thumbnail.
	if !enabled || !designpreview.Supports(item.Name) {
		return picture.Prepare(data, item.Name)
	}
	// SVG uses resvg when enabled, including text that the native viewer omits.
	if catalog.IsImage(item.Name) && !strings.EqualFold(filepath.Ext(item.Name), ".svg") {
		if pic, err := picture.Prepare(data, item.Name); err == nil {
			return pic, nil
		}
	}
	img, err := renderDesign(ctx, data, 2048)
	if err != nil {
		return picture.Picture{}, err
	}
	return picture.Picture{Pixels: img, Width: img.Bounds().Dx(), Height: img.Bounds().Dy(), Format: filepath.Ext(item.Name)[1:], Orientation: 1, Preview: true}, nil
}

// ahead puts the next two pictures in browsing order before the opposite
// neighbor. Deduplicate wraparound in small folders; never read the whole
// folder without a bound. Decoded retention follows the same ordered window.
func (v *viewer) ahead(i int) []int {
	if v.cat == nil || i < 0 || i >= len(v.cat.Items) {
		return nil
	}
	direction := v.direction
	if direction == 0 {
		direction = 1
	}
	var out []int
	for _, d := range []int{direction, 2 * direction, -direction} {
		j := v.cat.Step(i, d, v.cfg.Get().Loop)
		if j >= 0 && j != i && !slices.Contains(out, j) {
			out = append(out, j)
		}
	}
	return out
}

// prefetch reads ahead in browsing order, so moving to them skips the
// disk or archive. An image taking over half the cache
// is not read ahead of: its neighbors would push it out.
func (v *viewer) prefetch(i int) {
	cat := v.cat
	if cat == nil || i < 0 || i >= len(cat.Items) {
		return
	}
	if pic, ok := v.cache[cat.Items[i].Path]; ok && pictureBytes(pic) > cacheBytes/2 {
		return
	}
	for _, j := range v.ahead(i) {
		item := cat.Items[j]
		if _, ok := v.cache[item.Path]; ok {
			continue
		}
		// A neighboring PSB may be larger than the entire cache. Its strip
		// thumbnail has an independent, seekable reader.
		if designpreview.IsPhotoshop(item.Name) && item.Size > int64(cacheBytes/2) {
			continue
		}
		// Avoid speculative background parsing of huge 3D scenes (> 32 MiB) so
		// opening or orbiting one large 3D file never saturates RAM/CPU with neighbors.
		if cat.Archive == "" && catalog.IsModel3D(item.Name) {
			if fi, err := os.Stat(item.Path); err == nil && fi.Size() > 32<<20 {
				continue
			}
		}
		v.read(item, 0)
	}
}

// remember keeps pic in the read-ahead cache, dropping the oldest entries
// past its bounds. The shown image and the one the back view decodes
// stay: the views hold them anyway, so dropping them frees nothing.
func (v *viewer) remember(path string, pic picture.Picture) {
	if _, ok := v.cache[path]; ok {
		return
	}
	v.cache[path] = pic
	// Speculative reads do not make an image more recent than one the user
	// actually viewed. Keep unused look-ahead at the eviction end of the LRU.
	if v.cat != nil && v.index.Get() >= 0 && v.cat.Items[v.index.Get()].Path == path {
		v.cacheOrder = append(v.cacheOrder, path)
	} else {
		v.cacheOrder = append([]string{path}, v.cacheOrder...)
	}
	total := 0
	for _, p := range v.cache {
		total += pictureBytes(p)
	}
	keep := func(p string) bool {
		if p == path || p == v.img.Get().item.Path || p == v.next.item.Path {
			return true
		}
		if total <= cacheBytes {
			for _, j := range v.ahead(v.index.Get()) {
				if p == v.cat.Items[j].Path {
					return true
				}
			}
		}
		return false
	}
	evicted := 0
	for i := 0; i < len(v.cacheOrder) && (len(v.cacheOrder) > cacheEntries || total > cacheBytes); {
		old := v.cacheOrder[i]
		if keep(old) {
			i++
			continue
		}
		v.cacheOrder = slices.Delete(v.cacheOrder, i, i+1)
		total -= pictureBytes(v.cache[old])
		delete(v.cache, old)
		evicted++
	}
	if evicted != 0 {
		stats := v.cacheStats.GetUntracked()
		stats.evictions += evicted
		v.cacheStats.Set(stats)
	}
	v.cacheCount.Set(len(v.cache))
	v.cacheChanged()
}

func (v *viewer) resetFileCache() {
	clear(v.cache)
	v.cacheOrder = nil
	v.cacheCount.Set(0)
	v.cacheChanged()
	v.loadingName.Set("")
}

func pictureBytes(p picture.Picture) int {
	if p.Scene3D != nil {
		return p.Scene3D.RetainedBytes()
	}
	if p.Pixels != nil {
		return len(p.Pixels.Pix)
	}
	return len(p.Data)
}

// forget invalidates every cached form of a changed file and its pending
// read, so a late completion cannot bring a deleted or renamed path back.
func (v *viewer) forget(path string) {
	if pic, ok := v.cache[path]; ok {
		src := core.ImageSource{Data: pic.Data, Pixels: pic.Pixels}
		for k := range v.slots {
			if k != v.front.Get() && v.slotMatches(k, src) {
				v.clearSlot(k)
			}
		}
	}
	delete(v.cache, path)
	v.cacheCount.Set(len(v.cache))
	v.cacheOrder = slices.DeleteFunc(v.cacheOrder, func(p string) bool { return p == path })
	if job := v.reads[path]; job != nil {
		job.cancel()
		delete(v.reads, path)
	}
	key := thumbKey(v.cat, catalog.Item{Path: path})
	delete(v.extras.thumbs, key)
	delete(v.extras.thumbAsked, key)
	v.extras.thumbOrder = slices.DeleteFunc(v.extras.thumbOrder, func(p string) bool { return p == key })
	v.cacheChanged()
}

// present puts a read image on screen: at once when there is nothing to
// decode or a view holds it decoded, else once a hidden view decoded it
// (loaded), the current image staying until then.
func (v *viewer) present(item catalog.Item, pic picture.Picture, err error, fileCacheHit bool) {
	s := shown{cat: v.cat, seq: v.loadSeq, item: item, pic: pic, err: err, fileCacheHit: fileCacheHit, src: core.ImageSource{Data: pic.Data, Pixels: pic.Pixels}}
	if err == nil {
		for k := range v.slots {
			if v.ready[k] && v.slotMatches(k, s.src) {
				v.commit(s, k)
				return
			}
		}
	}
	k := v.spareSlot(s.src)
	v.slotBytes[k] = v.initialBytes(pic)
	if err != nil {
		// Errors commit without starting a display decoder.
		v.commit(s, k)
		return
	}
	v.next, v.nextSlot = s, k
	v.loadingName.Set(item.Name)
	// A view still decoding this image ahead keeps going; loaded follows.
	if !v.slotMatches(k, s.src) || rasterPicture(pic) && v.rasters[k].cancel == nil {
		v.startSlot(k, pic, s.src)
	}
	v.trimDecoded()
}

// spareSlot reuses the source, then an empty view, then the least recently
// shown view. Do not overwrite a decoded picture just because it is no
// longer adjacent: its file-cache hit should remain a decoded-cache hit.
func (v *viewer) spareSlot(src core.ImageSource) int {
	front, spare := v.front.Get(), -1
	for k := range v.slots {
		if k != front && v.slotMatches(k, src) {
			return k
		}
	}
	for k := range v.slots {
		if k == front {
			continue
		}
		if v.slots[k].Get().Empty() && v.slotSource[k].Empty() {
			return k
		}
		if spare < 0 || v.holdsAhead(spare) && !v.holdsAhead(k) ||
			v.holdsAhead(spare) == v.holdsAhead(k) && v.slotUsed[k] < v.slotUsed[spare] {
			spare = k
		}
	}
	return spare
}

func (v *viewer) holdsAhead(k int) bool {
	return slices.ContainsFunc(v.neighbors(), func(p picture.Picture) bool {
		return v.slotMatches(k, core.ImageSource{Data: p.Data, Pixels: p.Pixels})
	})
}

// neighbors returns cached pictures in the ordered read-ahead window.
func (v *viewer) neighbors() []picture.Picture {
	i := v.index.Get()
	if v.cat == nil || i < 0 || i >= len(v.cat.Items) {
		return nil
	}
	var pics []picture.Picture
	for _, j := range v.ahead(i) {
		if pic, ok := v.cache[v.cat.Items[j].Path]; ok {
			pics = append(pics, pic)
		}
	}
	return pics
}

func decodedBytes(pic picture.Picture) int64 {
	return int64(pic.Width) * int64(pic.Height) * 4
}

func (v *viewer) clearSlot(k int) {
	occupied := !v.slotSource[k].Empty()
	v.slotFrames[k] = nil
	if v.rasters[k].cancel != nil {
		v.rasters[k].cancel()
	}
	v.rasters[k] = rasterState{seq: v.rasters[k].seq + 1}
	v.slotSource[k] = core.ImageSource{}
	v.slots[k].Set(core.ImageSource{})
	v.ready[k], v.slotBytes[k], v.slotUsed[k] = false, 0, 0
	if occupied {
		v.cacheChanged()
	}
}

// trimDecoded counts retained pixels rather than compressed bytes, including
// decodes in flight, raster RGBA/BGRA copies and animation frames. The displayed and selected images may exceed the budget by
// themselves; speculative work may not. Direct2D also owns GPU copies, so
// this limit is deliberately smaller than the maximum file-byte budget.
func (v *viewer) trimDecoded() {
	limit := min(int64(cacheBytes), int64(768<<20))
	for {
		var total int64
		oldest := -1
		for k, size := range v.slotBytes {
			total += size
			if size == 0 || k == v.front.Get() || !v.next.src.Empty() && k == v.nextSlot {
				continue
			}
			if oldest < 0 || v.slotUsed[k] < v.slotUsed[oldest] {
				oldest = k
			}
		}
		if total <= limit {
			return
		}
		if oldest < 0 {
			return
		}
		v.clearSlot(oldest)
	}
}

// warm has the hidden views decode the shown image's cached neighbors,
// after the shown image is on screen, so a step to one shows at once.
// It waits while a selection decodes, which needs the cores more. An
// animation is left out so speculative work cannot populate playback frames.
func (v *viewer) warm() {
	v.trimDecoded()
	if time.Now().Before(v.settleStep) || v.rasters[v.front.Get()].preview {
		return
	}
	if !v.next.src.Empty() || v.img.Get().seq != v.loadSeq {
		return
	}
	// One speculative decode leaves the second worker for a new selection.
	busy := 0
	for k := range v.slots {
		if !v.ready[k] && (!v.slots[k].Get().Empty() || !v.slotSource[k].Empty()) {
			busy++
		}
	}
	for _, pic := range v.neighbors() {
		if busy >= 1 {
			break
		}
		src := core.ImageSource{Data: pic.Data, Pixels: pic.Pixels}
		found := false
		for k := range v.slots {
			if v.slotMatches(k, src) {
				found = true
				break
			}
		}
		if pic.Data == nil && pic.Pixels == nil || animatedPicture(pic) ||
			v.initialBytes(pic) > int64(cacheBytes/4) || found {
			continue
		}
		k := v.spareSlot(src)
		if v.holdsAhead(k) {
			continue // a tight budget must not make wanted pictures evict each other
		}
		// Do not churn through a working set larger than its pixel budget.
		// A new speculative decode can only consume unoccupied space; foreground
		// navigation evicts an old view and makes room for the next window.
		total := v.initialBytes(pic)
		for _, size := range v.slotBytes {
			total += size
		}
		total -= v.slotBytes[k]
		if total > min(int64(cacheBytes), int64(768<<20)) {
			// Release only pictures outside this ordered read-ahead window.
			// Evicting another wanted picture here would make completed loads
			// repeatedly restart each other under a tight budget.
			for old := range v.slots {
				if old == v.front.Get() || old == k || v.slots[old].Get().Empty() {
					continue
				}
				if !v.holdsAhead(old) {
					total -= v.slotBytes[old]
					v.clearSlot(old)
					if total <= min(int64(cacheBytes), int64(768<<20)) {
						break
					}
				}
			}
		}
		if total > min(int64(cacheBytes), int64(768<<20)) {
			continue
		}
		v.startSlot(k, pic, src)
		busy++
	}
}

// sameData matches an immutable source, either encoded bytes or pixels.
// Keeping its native view avoids both decoding and repeated pixel uploads.
func sameData(a, b core.ImageSource) bool {
	return a.Pixels != nil && a.Pixels == b.Pixels ||
		len(a.Data) > 0 && len(a.Data) == len(b.Data) && &a.Data[0] == &b.Data[0]
}

// loaded follows image view k decoding its source, or failing to: when
// it is the view decoding next, that image replaces the shown one. A
// view that failed decoding ahead is cleared, so a later step decodes
// again and reports the error.
func (v *viewer) loaded(k int, err error) {
	if v.rasters[k].cancel != nil {
		return
	} // native events cannot complete a WIC request
	defer v.cacheChanged()
	v.ready[k] = err == nil
	if k == v.front.Get() {
		return
	}
	if k != v.nextSlot || v.next.src.Empty() || v.next.seq != v.loadSeq {
		if err != nil {
			v.clearSlot(k)
		} else {
			v.warm()
		}
		return
	}
	s := v.next
	if s.err == nil {
		s.err = err
	}
	v.commit(s, k)
}

// commit shows s in image view k with a fresh view: upright as its EXIF
// says and fitted as the preferences say.
func (v *viewer) commit(s shown, k int) {
	old := v.front.Get()
	v.next = shown{}
	if !v.slotMatches(k, s.src) || s.err != nil {
		// Pixel-only formats and read errors commit directly. They must also
		// invalidate any WIC job belonging to the slot's previous source.
		v.clearSlot(k)
		v.slotBytes[k] = v.initialBytes(s.pic)
	} else if !v.ready[k] {
		v.slotBytes[k] = v.initialBytes(s.pic)
	}
	v.slotClock++
	v.slotUsed[k] = v.slotClock
	v.ready[k] = s.err == nil && !s.src.Empty() && !v.rasters[k].preview
	rot, mir := picture.OrientationTransform(s.pic.Orientation)
	v.cx.Batch(func() {
		if s.err != nil {
			v.slots[k].Set(core.ImageSource{})
		} else if !v.slotMatches(k, s.src) || v.slots[k].Get().Empty() {
			v.slots[k].Set(s.src)
		}
		v.slotSource[k] = s.src
		v.front.Set(k)
		v.loadingName.Set("")
		v.img.Set(s)
		v.rotate.Set(rot)
		v.mirror.Set(mir)
		v.offset.Set(core.Point{})
		v.fit.Set(v.cfg.Get().Fit)
		v.scale.Set(1)
		v.commitExtras(s)
		if s.err == nil {
			v.commit3D(s.pic.Scene3D)
		} else {
			v.commit3D(nil)
		}
	})
	// Animations hand pixels to nsgo, never encoded playback sources. Leaving
	// cancels the sole application timer while cached frames remain reusable.
	if old != k && v.rasters[old].preview {
		// A strip thumbnail must never become a decoded-cache hit.
		v.clearSlot(old)
	} else if old != k && v.rasters[old].cancel != nil {
		// A zoom refinement belongs to the displayed image; do not finish a
		// full-resolution decode after the user has already moved away.
		v.rasters[old].cancel()
		v.rasters[old] = rasterState{seq: v.rasters[old].seq + 1}
		if p := v.slots[old].Get().Pixels; p != nil {
			v.slotBytes[old] = int64(len(p.Pix)) * 2
		}
	}
	v.reveal()
	v.trimMemory()
	v.warm()
	v.prefetchStrip()
}

// trimMemory hands the memory decoding left behind back to Windows once
// browsing pauses for a second. Decoding a photo leaves garbage several
// times its pixels, which the Go runtime would otherwise keep reserved
// for the next decode: measured with 24 MP JPEGs, after browsing ten of
// them the process kept about 1 GB.
func (v *viewer) trimMemory() {
	v.trimSeq++
	seq := v.trimSeq
	time.AfterFunc(time.Second, func() {
		v.cx.Post(func() {
			if seq == v.trimSeq {
				go debug.FreeOSMemory()
			}
		})
	})
}
