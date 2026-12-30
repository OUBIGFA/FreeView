package main

// Metadata is read only while the information overlay is open.
import (
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/livephoto"
	"github.com/OUBIGFA/FreeView/internal/meta"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

// wantDetails reads the shown image's details once the information
// overlay shows it.
func (v *viewer) wantDetails() {
	e := &v.extras
	if !v.info.Get() || v.img.Get().src.Empty() || v.img.Get().pic.Scene3D != nil || e.metaSeq == e.seq {
		return
	}
	e.metaSeq = e.seq
	seq, s := e.seq, v.img.Get()
	cat := s.cat
	v.background(func() {
		data := s.pic.Data
		if data == nil || s.pic.Format == "svg" {
			var err error
			if data, err = cat.Read(s.item); err != nil {
				return
			}
		}
		d := details{info: meta.Read(data), seq: seq}
		if livephoto.IsLIVP(s.item.Name) {
			d.live = true
		} else {
			_, d.live = livephoto.FindVideo(data)
		}
		v.cx.Post(func() {
			if seq == e.seq {
				e.meta.Set(d)
			}
		})
	})
}

func (v *viewer) infoPanel(cx *core.Scope) core.Node {
	cx.SetSubtreeAppearance(core.AppearanceDark)
	heading := func(id, title string) core.Text {
		label := labelText(title, textTitle, ui.Semibold, core.ColorText)
		label.TestID, label.Role, label.Style.LineHeight = id, core.RoleHeader, 24
		return label
	}
	filename := heading("info-filename", "")
	filename.ContentFunc = func() string {
		if name := v.img.Get().item.Name; name != "" {
			return name
		}
		return v.loadingName.Get()
	}
	facts := dynamicText(func() string {
		v.view3d.threeMetaRev.Get()
		pic := v.img.Get().pic
		if sc := pic.Scene3D; sc != nil {
			return v.positionText() + "   " + locales.Panel3DStats(cx, strconv.Itoa(sc.Stats.MeshCount), strconv.Itoa(sc.Stats.VertexCount), strconv.Itoa(sc.Stats.TriangleCount))
		}
		return v.positionText() + "   " + strconv.Itoa(pic.Width) + " × " + strconv.Itoa(pic.Height) + "   " + v.zoomText()
	}, textBody, ui.Regular, core.ColorText)
	facts.TestID = "info-facts"
	format := dynamicText(func() string {
		v.view3d.threeMetaRev.Get()
		shown := v.img.Get()
		label := strings.ToUpper(shown.pic.Format) + "  ·  " + formatBytes(shown.item.Size)
		if sc := shown.pic.Scene3D; sc != nil && sc.Version != "" {
			label = sc.Version + "  ·  " + formatBytes(shown.item.Size)
		} else if shown.pic.Preview {
			label += "  ·  " + locales.DesignPreviewLabel(cx)
		}
		return label
	}, textSmall, ui.Regular, core.ColorTextMuted)
	fileFacts := core.Show{
		When: func() bool { return v.loadingName.Get() == "" && v.img.Get().err == nil },
		Then: func(*core.Scope) core.Node { return core.Group{facts, format} },
	}
	height := core.NewSignal(cx, core.Points(0))
	drag := core.NewSignal(cx, settings.InfoPosition{})
	panel := &core.Ref{}
	var start core.Point
	handle := core.View{TestID: "info-handle", Style: core.Style{Cursor: core.CursorGrab, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
		Children: []core.Node{core.Dynamic(func(*core.Scope) core.Node {
			title := filename
			if v.compactPanels() {
				title.MaxLines = 1 // Leave room for the cache row even when the bottom controls are open.
			}
			return title
		})},
		OnPan: func(e core.PanEvent) {
			switch e.Phase {
			case core.GestureCancelled:
				drag.Set(settings.InfoPosition{})
				return
			case core.GestureBegan:
				b, _ := panel.Bounds()
				start = b.Origin
			}
			left := start.X + e.Translation.X
			_, dx := v.infoPanelWidth()
			top, dy, _ := v.infoPanelVertical(left, height.Get())
			current := v.cfg.Get().InfoPosition
			current.Anchor = settings.InfoCustom
			if dx > 0 {
				current.X = float32(min(1, max(0, (left-16)/dx)))
			}
			if dy > 0 {
				current.Y = float32(min(1, max(0, (start.Y+e.Translation.Y-top)/dy)))
			}
			if e.Phase == core.GestureEnded {
				v.update(func(c *settings.Config) { c.InfoPosition = current })
				drag.Set(settings.InfoPosition{})
			} else {
				drag.Set(current)
			}
		}}
	return core.View{TestID: "info-panel", Ref: panel, OnLayout: func(b core.Bounds) { height.Set(b.Size.Height) }, StyleFunc: func() core.Style {
		pos := drag.Get()
		if pos.Anchor == "" {
			pos = v.cfg.Get().InfoPosition
		}
		x, y := core.Points(pos.X), core.Points(pos.Y)
		if pos.Anchor != settings.InfoCustom {
			x = pick[core.Points](pos.Anchor == settings.InfoTopRight || pos.Anchor == settings.InfoBottomRight, 1, 0)
			y = pick[core.Points](pos.Anchor == settings.InfoBottomLeft || pos.Anchor == settings.InfoBottomRight, 1, 0)
		}
		width, dx := v.infoPanelWidth()
		left := 16 + x*dx
		top, dy, maxHeight := v.infoPanelVertical(left, height.Get())
		// The scroll height is measured after pixel rounding. A fractional
		// origin can make it alternate by one pixel and keep relaying out.
		ratio := v.ratio()
		panelY := core.Points(math.Round(float64(top+y*dy)*ratio) / ratio)
		return panelStyle().Merge(core.Style{Position: core.Absolute, Left: core.Pt(left), Top: core.Pt(panelY),
			Width: core.Pt(width), MaxHeight: core.Pt(maxHeight), Padding: core.Symmetric(4, 0)})
	}, Children: []core.Node{core.Scroll{Style: core.Style{FlexShrink: core.Shrink(1)}, Children: []core.Node{core.View{TestID: "info", StyleFunc: func() core.Style {
		space := pick[core.Points](v.compactPanels(), 8, 16)
		return core.Style{Padding: core.Symmetric(space-4, space), Gap: space}
	}, Children: []core.Node{
		core.Dynamic(func(cx *core.Scope) core.Node {
			compact := v.compactPanels()
			state := dynamicText(func() string { return v.imageLoadState(cx) }, textBody, ui.Semibold, core.ColorText)
			state.Style.FlexShrink = core.NoShrink
			row := core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter, Gap: 8}
			title := heading("info-current", locales.InfoCurrentImage(cx))
			imageRows := []core.Node{core.View{Style: row, Children: []core.Node{title, state}}, handle, fileFacts}
			if compact {
				imageRows = []core.Node{core.View{Style: row, Children: []core.Node{handle, state}}}
			}
			imageRows = append(imageRows, core.Show{
				When: func() bool { return v.loadingName.Get() != "" && v.img.Get().item.Name != "" },
				Then: func(cx *core.Scope) core.Node {
					return dynamicText(func() string { return locales.InfoLoadingFile(cx, v.loadingName.Get()) }, textSmall, ui.Regular, core.ColorTextMuted)
				},
			})
			sections := core.Group{core.View{Style: core.Style{Gap: 4}, Children: imageRows}}
			count := tabular(dynamicText(func() string { return locales.CacheCount(cx, strconv.Itoa(v.cacheCount.Get())) }, textBody, ui.Semibold, core.ColorText))
			cacheTitle := heading("info-live-cache", locales.InfoLiveCache(cx))
			cacheHeader := core.View{TestID: "info-diagnostics", Style: row, Children: []core.Node{cacheTitle,
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
					labelText(locales.CacheCountLabel(cx), textSmall, ui.Regular, core.ColorTextMuted), count,
				}},
			}}
			if !compact {
				sections = append(sections, hairline(cx))
			}
			sections = append(sections, core.View{Style: core.Style{Gap: 4}, Children: []core.Node{cacheHeader, v.cacheActivity(cx)}})
			// In short windows the filename, status and cache count must stay
			// above the scroll boundary even with the bottom controls open.
			if compact {
				sections = append(sections, core.Show{When: fileFacts.When, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{heading("info-file-details", locales.InfoImageDetails(cx)), facts, format}}
				}})
			}
			return sections
		}),
		core.Dynamic(func(cx *core.Scope) core.Node {
			if v.loadingName.Get() != "" || v.img.Get().err != nil {
				return core.Group{}
			}
			detail := v.extras.meta.Get()
			if detail.seq != v.extras.seq {
				return core.Group{}
			}
			var sections core.Group
			if len(detail.info.Fields) > 0 || detail.live {
				rows := []core.Node{heading("info-capture", locales.InfoCapture(cx))}
				for _, field := range detail.info.Fields {
					value := field.Value
					if field.Key == meta.GPS {
						if link, err := meta.GPSMapURL(value); err == nil {
							coords := labelText(detailLabel(cx, field.Key)+"  "+value, textBody, ui.Regular, core.ColorText)
							coords.Style.FlexShrink = core.Shrink(1)
							coords.Style.MinWidth = core.Pt(0)
							rows = append(rows, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
								coords,
								ui.Button{TestID: "open-map", Text: locales.OpenMap(cx), Variant: ui.ButtonGhost, Style: buttonStyle(), OnPress: func() { v.openWebURL(cx, link) }},
							}})
							continue
						}
					}
					rows = append(rows, labelText(detailLabel(cx, field.Key)+"  "+value, textBody, ui.Regular, core.ColorText))
				}
				if detail.live {
					rows = append(rows, labelText(locales.InfoLive(cx), textBody, ui.Regular, core.ColorText))
				}
				sections = append(sections, core.View{Style: core.Style{Gap: 4}, Children: rows})
			}
			if prompt := detail.info.Prompt; prompt != "" {
				if runes := []rune(prompt); len(runes) > promptShown {
					prompt = string(runes[:promptShown]) + "…"
				}
				sections = append(sections, core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
					heading("info-prompt", locales.InfoPrompt(cx)),
					ui.Button{TestID: "copy-prompt", Text: locales.CopyPrompt(cx), Variant: ui.ButtonGhost, Style: buttonStyle(),
						OnPress: func() { cx.SetClipboard(detail.info.Prompt); v.flash(locales.PromptCopied(cx)) }},
					labelText(prompt, textBody, ui.Regular, core.ColorText)}})
			}
			return sections
		}),
		core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
			hairline(cx),
			core.Text{Content: locales.InfoWindowTotals(cx), Role: core.RoleHeader,
				Style: core.Style{FontSize: textSmall, FontWeight: ui.Semibold, Margin: core.Edges{Top: 4}, Color: core.ColorTextMuted}},
			tabular(dynamicText(func() string {
				s := v.cacheStats.Get()
				return locales.CacheTotals(cx, strconv.Itoa(s.hits), strconv.Itoa(s.reads), strconv.Itoa(s.evictions))
			}, textSmall, ui.Regular, core.ColorTextMuted)),
		}},
	}}}}}}
}

func (v *viewer) imageLoadState(cx *core.Scope) string {
	switch {
	case v.loadingName.Get() != "":
		return locales.CacheLoading(cx)
	case v.img.Get().err != nil:
		return locales.CacheFailed(cx)
	case v.img.Get().fileCacheHit:
		return locales.CacheHit(cx)
	default:
		return locales.CacheLoaded(cx)
	}
}

// Resolve neighbors using the same navigation, file identity and decoded-slot
// checks as show/present. Looking at the panel must never schedule a preload.
func (v *viewer) neighborCacheState(cx *core.Scope, path string) string {
	if job := v.reads[path]; job != nil {
		if job.started {
			return locales.CacheReading(cx)
		}
		return locales.CacheQueued(cx)
	}
	pic, ok := v.cache[path]
	if !ok {
		return locales.CacheAbsent(cx)
	}
	src := core.ImageSource{Data: pic.Data, Pixels: pic.Pixels}
	preparing := false
	for k := range v.slots {
		if v.slotMatches(k, src) {
			if v.ready[k] {
				return locales.CacheReady(cx)
			}
			preparing = preparing || v.rasters[k].cancel != nil || !v.slots[k].Get().Empty()
		}
	}
	if preparing {
		return locales.CachePreparing(cx)
	}
	return locales.CacheFileReady(cx)
}

func (v *viewer) cacheActivity(cx *core.Scope) core.Node {
	return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
		core.Show{When: func() bool { return v.count.Get() > 1 }, Then: func(cx *core.Scope) core.Node {
			return dynamicText(func() string {
				v.cacheRevision.Get()
				v.count.Get()
				i := v.index.Get()
				if v.cat == nil || i < 0 || i >= len(v.cat.Items) {
					return ""
				}
				loop := v.cfg.Get().Loop
				prev, next := v.cat.Step(i, -1, loop), v.cat.Step(i, 1, loop)
				if prev == next {
					return locales.CacheBoth(cx, v.neighborCacheState(cx, v.cat.Items[next].Path))
				}
				var sides []string
				if prev != i {
					sides = append(sides, locales.CachePrevious(cx, v.neighborCacheState(cx, v.cat.Items[prev].Path)))
				}
				if next != i {
					sides = append(sides, locales.CacheNext(cx, v.neighborCacheState(cx, v.cat.Items[next].Path)))
				}
				return strings.Join(sides, "   ·   ")
			}, textBody, ui.Regular, core.ColorText)
		}},
		tabular(dynamicText(func() string {
			v.cacheRevision.Get()
			var bytes int64
			for _, pic := range v.cache {
				bytes += int64(pictureBytes(pic))
			}
			usage := locales.CacheSize(cx, formatBytes(bytes))
			if active := v.cacheStats.Get().active; active > 0 {
				usage += "   ·   " + locales.CacheActive(cx, strconv.Itoa(active))
			}
			return usage
		}, textSmall, ui.Regular, core.ColorTextMuted)),
	}}
}

func (v *viewer) infoPanelWidth() (width, travel core.Points) {
	available := max(0, v.viewport.Get().Width-32)
	width = min(344, available)
	return width, available - width
}

// Leave room for the bottom controls, and for the navigator only when the
// panel crosses its horizontal range. Recompute after metadata or window changes.
func (v *viewer) infoPanelVertical(left, height core.Points) (top, travel, maxHeight core.Points) {
	size := v.viewport.Get()
	top = pick[core.Points](v.compactPanels(), 36, 48)
	bottom := v.bottomOverlayInset() + 8
	if v.navShown() {
		width, _ := v.infoPanelWidth()
		nw, nh, _, _, _, _, _ := v.navGeometry()
		// On a short window both panels may not fit. Keep the filename
		// reachable so the user can still drag the information panel away.
		if left+width+8 > size.Width-16-core.Points(nw) && size.Height-top-bottom-core.Points(nh) >= 72 {
			bottom += core.Points(nh)
		}
	}
	available := max(0, size.Height-top-bottom)
	maxHeight = min(size.Height*0.68, available)
	return top, available - min(height, maxHeight), maxHeight
}

func detailLabel(cx *core.Scope, key string) string {
	switch key {
	case meta.Camera:
		return locales.InfoCamera(cx)
	case meta.Lens:
		return locales.InfoLens(cx)
	case meta.Exposure:
		return locales.InfoExposure(cx)
	case meta.Taken:
		return locales.InfoTaken(cx)
	case meta.GPS:
		return locales.InfoGPS(cx)
	case meta.Software:
		return locales.InfoSoftware(cx)
	case meta.Comment:
		return locales.InfoComment(cx)
	}
	return key
}
