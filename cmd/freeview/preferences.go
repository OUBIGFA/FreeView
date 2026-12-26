package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/OUBIGFA/FreeView/assets/icons/solar"
	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/associations"
	"github.com/OUBIGFA/FreeView/internal/catalog"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

// setConfig applies new preferences at once and saves them in the
// background. A change of order lists the catalog again at the same image.
func (v *viewer) setConfig(next settings.Config) {
	prev := v.cfg.Get()
	v.cfg.Set(next)
	updateAutoEnabled.Store(next.AutoUpdate)
	if prev.AutoUpdate && !next.AutoUpdate {
		cancelAutoUpdateDownload()
	}
	if prev.DesignPreviews != next.DesignPreviews {
		v.reloadDesignCatalog()
	}
	if !next.BottomToolbar {
		v.dockHover.Set(false)
	}
	if path := v.cfgPath; path != "" {
		snapshot := next.Clone()
		// Chain writes in event order. A mutex inside the goroutine alone
		// would serialize them in scheduler order and could save an old value last.
		previous := v.configSaved
		done := make(chan struct{})
		v.configSaved = done
		go func() {
			defer close(done)
			if previous != nil {
				<-previous
			}
			if err := settings.Save(path, snapshot); err != nil {
				v.cx.Post(func() { v.flash(locales.PrefsSaveFailed(v.cx, err.Error())) })
			}
		}()
	}
	if next.ShowInfo != prev.ShowInfo {
		v.info.Set(next.ShowInfo)
	}
	if next.Fit != prev.Fit && v.fit.Get() != "" {
		v.fit.Set(next.Fit)
	}

	if next.ColorManagement != prev.ColorManagement {
		// Hidden still images also need invalidation when the current image
		// happens to be animated while the color policy changes.
		for k := range v.slots {
			if k == v.front.Get() {
				continue
			}
			if k == v.nextSlot && !v.next.src.Empty() {
				v.startSlot(k, v.next.pic, v.next.src)
			} else {
				v.clearSlot(k)
			}
		}
	}
	if next.ColorManagement != prev.ColorManagement && !v.extras.animated {
		// Discard pixels converted under the previous color policy.
		s := v.img.Get()
		if !rasterPicture(s.pic) {
			v.slots[v.front.Get()].Set(s.src)
		}
		v.commitExtras(s)
	}
	if next.AnimationSpeed != prev.AnimationSpeed && v.extras.animated {
		v.withAnimation(v.tick)
	}
	if (next.Sort != prev.Sort || next.SortDescending != prev.SortDescending) && v.cat != nil && v.index.Get() >= 0 {
		target := v.cat.Archive
		if target == "" {
			target = v.img.Get().item.Path
		}
		v.open(target)
	}
}

// update changes one part of the preferences.
func (v *viewer) update(fn func(c *settings.Config)) {
	c := v.cfg.Get().Clone()
	fn(&c)
	v.setConfig(c)
}

// Post makes the viewer's root own this window, rather than a key binding
// or menu item's short-lived scope. Changing a setting must not close it.
func openPreferences(v *viewer) {
	v.cx.Post(func() {
		opts := desktop.WindowOptions{Title: locales.PrefsTitle(v.cx), Width: 1040, Height: 700,
			Constraints: core.WindowConstraints{MinWidth: 820, MinHeight: 560}, Key: "preferences"}
		if f, ok := frames.frame("preferences"); ok {
			opts.Frame = f
		}
		desktop.OpenWindow(v.cx, opts, func(cx *core.Scope) core.Node {
			frames.remember(cx, "preferences", func(err error) { v.flash(locales.PrefsSaveFailed(v.cx, err.Error())) })
			return preferences{v: v}.Render(cx)
		})
	})
}

// Settings layout, see docs/ui-design.md "设置窗口".
const (
	prefsSidebarWidth             = 200
	prefsPageMargin               = 40
	prefsPageWidth                = 704
	prefsPanelPadding core.Points = 20
	prefsRowHeight    core.Points = 60
	prefsGroupGap     core.Points = 40
	defaultAppsID                 = "default-apps"
)

type preferences struct {
	v           *viewer
	defaultApps *core.Signal[[]associations.Entry]
	appsBusy    *core.Signal[bool]
	refreshApps func()
}

var readDefaultApps = associations.Snapshot

// Render uses one scroll view for the page, spanning the entire right
// pane. Rows use nsgo's form controls; ui.Settings would add a second
// scroll view and its own page padding here.
func (p preferences) Render(cx *core.Scope) core.Node {
	p.defaultApps = core.NewSignalFunc(cx, []associations.Entry(nil), func(a, b []associations.Entry) bool {
		// nil means not loaded, distinct from a completed empty snapshot.
		return (a == nil) == (b == nil) && slices.Equal(a, b)
	})
	p.appsBusy = core.NewSignal(cx, false)
	p.refreshApps = func() {
		if p.appsBusy.GetUntracked() {
			return
		}
		p.appsBusy.Set(true)
		query := readDefaultApps
		go func() {
			rows := query(defaultAppExtensions())
			cx.Post(func() {
				p.defaultApps.Set(rows)
				p.appsBusy.Set(false)
			})
		}()
	}
	v, colors := p.v, ui.ColorsOf(cx)
	v.preferencesCX = cx
	cx.Cleanup(func() { v.preferencesCX = nil })
	v.refreshDesignComponents()
	v.refreshShellState()
	v.refreshConversion()
	onTop := core.NewMemo(cx, func() bool { return v.cfg.Get().AlwaysOnTop })
	cx.Effect(func() {
		desktop.SetWindowLevel(cx, pick(onTop.Get(), desktop.WindowLevelFloating, desktop.WindowLevelNormal))
	})
	category, query := core.NewSignal(cx, "general"), core.NewSignal(cx, "")
	resets := core.NewSignal(cx, 0)
	cx.Effect(func() {
		if (category.Get() == defaultAppsID || strings.TrimSpace(query.Get()) != "") && p.defaultApps.GetUntracked() == nil {
			p.refreshApps()
		}
	})
	// Match the sidebar's 20-point icon, 12-point gap and left content edge.
	// ui.Button centers its inner face even when its outer style is left-aligned.
	reset := base.Button{Label: locales.PrefsReset(cx), TestID: "reset",
		Style: buttonStyle().Merge(core.Style{Width: core.Pct(100), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Padding: core.Symmetric(0, 6)}),
		StyleFunc: func() core.Style {
			return core.Style{Hover: &core.Style{Background: colors.Hover()}, Active: &core.Style{Background: colors.Pressed()}, FocusVisible: ui.FocusRing(cx, 2)}
		},
		Children: []core.Node{ui.Icon(solar.Restart, 20, colors.Muted), ui.Text(locales.PrefsReset(cx), textBody, ui.Regular, colors.Text)},
		OnPress: func(core.PressEvent) {
			v.showAlert(core.AlertConfig{Title: locales.PrefsResetTitle(cx), Message: locales.PrefsResetHint(cx), Cancelable: true,
				Actions: []core.AlertAction{{Label: locales.PrefsReset(cx), Role: core.AlertDestructive}, {Label: locales.Cancel(cx), Role: core.AlertCancel}}}, func(i int) {
				if i == 0 {
					v.setConfig(settings.Default())
					resets.Update(func(n int) int { return n + 1 })
				}
			})
		}}
	// Metadata is stable while a setting changes. Build fresh row models
	// only for navigation, search or reset, so inputs keep focus and scroll.
	catalog := core.Untracked(cx, func() []ui.SettingsCategory { return tipSearch(p.categories(cx)) })
	var nav []ui.SidebarItem
	for _, c := range catalog {
		label := ui.Text(c.Title, textBody, ui.Regular, colors.Text)
		label.StyleFunc = func() core.Style {
			if category.Get() == c.ID && strings.TrimSpace(query.Get()) == "" {
				return core.Style{Color: colors.Text(), FontWeight: ui.Semibold}
			}
			return core.Style{Color: colors.Text()}
		}
		nav = append(nav, ui.SidebarItem{ID: c.ID, Text: c.Title, TestID: "settings-nav-" + c.ID,
			Content: core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(40)},
				Children: []core.Node{ui.Icon(c.Icon, 20, colors.Muted), label}}})
	}
	page := core.Dynamic(func(cx *core.Scope) core.Node {
		resets.Get()
		id, q := category.Get(), strings.TrimSpace(query.Get())
		if id == defaultAppsID || q != "" {
			p.defaultApps.Get()
		}
		all := core.Untracked(cx, func() []ui.SettingsCategory { return tipSearch(p.categories(cx)) })
		shown := all[:1]
		for i, c := range all {
			if c.ID == id {
				shown = all[i : i+1]
				break
			}
		}
		if q != "" {
			shown = matchingSettings(all, q)
		}
		return prefsRows(cx, shown, q != "")
	})
	scroll := &core.Ref{}
	cx.Effect(func() {
		category.Get()
		query.Get()
		scroll.ScrollTo(core.Point{}, false)
	})
	return core.View{StyleFunc: func() core.Style {
		return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Direction: core.Row, Background: cx.Palette().Background, Color: colors.Text(),
			FontFamily: uiFontFamily(v.cfg.Get().UIFont)}
	}, Children: []core.Node{
		core.View{TestID: "settings-sidebar", Style: core.Style{Width: core.Pt(prefsSidebarWidth), FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{Background: cx.Palette().Colors["sidebar"]} }, Children: []core.Node{
				core.View{Style: core.Style{Padding: core.Edges{Top: 24, Right: 12, Bottom: 24, Left: 12}}, Children: []core.Node{searchField(cx, query)}},
				core.View{Style: ui.FillRest, Children: []core.Node{ui.Sidebar{Sections: []ui.SidebarSection{{Items: nav}}, Selected: category.Get,
					OnSelect: func(id string) { category.Set(id); query.Set("") }}}},
				core.View{Style: core.Style{Padding: core.Edges{Top: 12, Right: 12, Bottom: 16, Left: 12}}, Children: []core.Node{reset}},
			}},
		core.Scroll{Ref: scroll, TestID: "settings-page", Style: ui.FillRest, Children: []core.Node{prefsColumn(page)}},
	}}
}

func prefsColumn(child core.Node) core.View {
	return core.View{Style: core.Style{AlignItems: core.AlignCenter, Padding: core.Symmetric(0, prefsPageMargin)},
		Children: []core.Node{core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(prefsPageWidth)}, Children: []core.Node{child}}}}
}

// rowExtras rides in a SettingsItem's Control to give prefsRows what
// ui.SettingsItem has no field for: a hover explanation behind an info
// button, and a live second line such as a path or a component's state.
// Description stays for fixed values only (a version, a URL, a license).
type rowExtras struct {
	tip     string
	value   func() string
	control core.Node
}

func (x rowExtras) Render(*core.Scope) core.Node { return x.control }

// withTip moves an explanation off the row into a tooltip.
func withTip(tip string, control core.Node) core.Node { return rowExtras{tip: tip, control: control} }

func withValue(tip string, value func() string, control core.Node) core.Node {
	return rowExtras{tip: tip, value: value, control: control}
}

// tipSearch adds each row's tooltip to its keywords, as search reads only
// the item's own text fields.
func tipSearch(categories []ui.SettingsCategory) []ui.SettingsCategory {
	for ci := range categories {
		for gi := range categories[ci].Groups {
			items := categories[ci].Groups[gi].Items
			for ii := range items {
				if x, ok := items[ii].Control.(rowExtras); ok && x.tip != "" {
					items[ii].Keywords = append(items[ii].Keywords, x.tip)
				}
			}
		}
	}
	return categories
}

// infoTip is the focusable info button that carries a row's explanation.
func infoTip(cx *core.Scope, id, tip string) core.Node {
	return ui.IconButton{TestID: id, Icon: solar.InfoCircle, Variant: ui.IconButtonGhost, Size: 24, IconSize: 16, Tint: ui.ColorsOf(cx).Muted,
		Label: tip, Tooltip: func() string { return tip }, OnPress: func() {}}
}

// headingTip marks a group action as the heading's info button, which
// sits right after the title instead of at the far end with the actions.
type headingTip struct{ core.Node }

// groupHeading is a group's title, its info button and, at the right end,
// its other actions.
func groupHeading(cx *core.Scope, title string, actions ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	children := []core.Node{core.Text{Content: title, Role: core.RoleHeader,
		Style: core.Style{FontSize: textTitle, LineHeight: 24, FontWeight: ui.Semibold, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: ui.Colored(colors.Text)}}
	var end []core.Node
	for _, action := range actions {
		if tip, ok := action.(headingTip); ok {
			children = append(children, tip.Node)
		} else {
			end = append(end, action)
		}
	}
	children = append(children, core.View{Style: core.Style{FlexGrow: 1}})
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinHeight: core.Pt(controlHeight), Margin: core.Edges{Bottom: 8}},
		Children: append(children, end...)}
}

// hairline separates rows inside a panel.
func hairline(cx *core.Scope) core.Node {
	return core.View{StyleFunc: func() core.Style { return core.Style{Height: core.Pt(1), Background: cx.Palette().Colors["line"]} }}
}

// prefsPanel is one group's filled surface on the page background. It is
// the only container level: rows inside are separated by hairlines, never
// by nested boxes.
func prefsPanel(cx *core.Scope, rows []core.Node) core.Node {
	var children []core.Node
	for i, row := range rows {
		if i > 0 {
			children = append(children, hairline(cx))
		}
		children = append(children, row)
	}
	return core.View{StyleFunc: func() core.Style {
		return core.Style{Background: cx.Palette().Surface, CornerRadius: radiusPanel, BorderCurve: core.BorderCurveContinuous, Padding: core.Symmetric(0, prefsPanelPadding)}
	}, Children: children}
}

// settingRow is the one row layout: the title, an optional info button and
// one muted value line on the left, and the control at the panel's right
// edge; Stacked controls go below.
func settingRow(cx *core.Scope, id string, item ui.SettingsItem) core.Node {
	colors := ui.ColorsOf(cx)
	extras, _ := item.Control.(rowExtras)
	if extras.control != nil {
		item.Control = extras.control
	}
	item.Control = namedSettingControl(item.Control, item.Title)
	title := ui.Text(item.Title, textBody, ui.Regular, colors.Text)
	title.Style.LineHeight, title.Style.FlexShrink, title.Style.MinWidth = 20, core.Shrink(1), core.Pt(0)
	if item.Leading != nil {
		title.Style.FontSize, title.Style.FontWeight, title.Style.LineHeight = textHeading, ui.Semibold, 36
	}
	heading := []core.Node{title}
	if extras.tip != "" {
		heading = append(heading, infoTip(cx, "tip-"+item.ID, extras.tip))
	}
	labels := []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinHeight: core.Pt(24)}, Children: heading}}
	if item.Description != "" {
		labels = append(labels, core.Text{Content: item.Description, Style: core.Style{FontSize: textSmall, LineHeight: 20}, StyleFunc: ui.Colored(colors.Muted)})
	}
	if value := extras.value; value != nil {
		labels = append(labels, core.Show{When: func() bool { return value() != "" }, Then: func(*core.Scope) core.Node {
			return core.Text{TestID: id + "-value", ContentFunc: value, MaxLines: 2,
				Style: core.Style{FontSize: textSmall, LineHeight: 20, MinWidth: core.Pt(0)}, StyleFunc: ui.Colored(colors.Muted)}
		}})
	}
	var children []core.Node
	if item.Leading != nil {
		children = append(children, item.Leading)
	}
	children = append(children, core.View{Style: core.Style{MinWidth: core.Pt(0), FlexGrow: 1, FlexShrink: core.Shrink(1)}, Children: labels})
	if item.Control != nil && !item.Stacked {
		children = append(children, core.View{Style: core.Style{FlexShrink: core.NoShrink, MaxWidth: core.Pct(70)}, Children: []core.Node{item.Control}})
	}
	row := core.View{TestID: id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter,
		Gap: 24, MinHeight: core.Pt(prefsRowHeight), Padding: core.Symmetric(12, 0)}, Children: children}
	if item.Stacked {
		row.Style.Direction, row.Style.AlignItems, row.Style.Gap = core.Column, core.AlignStretch, 12
		row.Children = append(row.Children, item.Control)
	}
	return row
}

// prefsRows renders each group as a heading over one panel. Content items
// own their padding, so a table or a live list can line up with the rows.
func prefsRows(cx *core.Scope, categories []ui.SettingsCategory, searching bool) core.Node {
	var sections []core.Node
	for _, c := range categories {
		var groups []core.Node
		for _, g := range c.Groups {
			var rows []core.Node
			if c.ID == defaultAppsID {
				g.Items = defaultAppRows(cx, g.Items)
			}
			for _, item := range g.Items {
				id := "settings-" + c.ID + "-" + item.ID
				if item.Content != nil {
					rows = append(rows, core.View{TestID: id, Children: []core.Node{item.Content}})
					continue
				}
				rows = append(rows, settingRow(cx, id, item))
			}
			var group []core.Node
			headingTitle := g.Title
			if searching {
				if headingTitle != "" {
					headingTitle = c.Title + " · " + headingTitle
				} else {
					headingTitle = c.Title
				}
			}
			if headingTitle != "" || len(g.Actions) > 0 {
				group = append(group, groupHeading(cx, headingTitle, g.Actions...))
			}
			groups = append(groups, core.View{Children: append(group, prefsPanel(cx, rows))})
		}
		sections = append(sections, core.View{Style: core.Style{Gap: prefsGroupGap}, Children: groups})
	}
	if len(sections) == 0 {
		sections = append(sections, ui.Text(locales.PrefsEmpty(cx), textBody, ui.Regular, ui.ColorsOf(cx).Muted))
	}
	return core.View{Style: core.Style{Gap: prefsGroupGap, Padding: core.Edges{Top: 24, Bottom: 48}}, Children: sections}
}

// The visible row label must also name its independent input for screen
// readers; layout containers alone do not label native form controls.
func namedSettingControl(node core.Node, label string) core.Node {
	switch n := node.(type) {
	case ui.Switch:
		n.Label = label
		return n
	case ui.Select[settings.Fit]:
		n.Label = label
		return n
	case ui.Select[settings.Sort]:
		n.Label = label
		return n
	case ui.Select[settings.TitlePlace]:
		n.Label = label
		return n
	case ui.Select[settings.Action]:
		n.Label = label
		return n
	case ui.Select[float64]:
		n.Label = label
		return n
	}
	return node
}

func searchField(cx *core.Scope, query *core.Signal[string]) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{StyleFunc: func() core.Style {
		return ui.FinOf(cx).Field().Over(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Height: core.Pt(controlHeight),
			Padding: core.Symmetric(0, 12), CornerRadius: 8, BorderWidth: 1, BorderColor: colors.FieldBorder(), Background: colors.Field()})
	}, Children: []core.Node{
		ui.Icon(solar.Magnifier, 16, colors.Muted),
		base.Input{Value: query.Get, OnChange: query.Set, Placeholder: locales.PrefsSearch(cx), Label: locales.PrefsSearch(cx), TestID: "settings-search",
			Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: textBody},
			StyleFunc: func() core.Style {
				return core.Style{Color: colors.Text(), PlaceholderColor: colors.Muted(), SelectionColor: cx.Palette().Selection}
			}},
	}}
}

// matchingSettings preserves category and group context for global search.
func matchingSettings(categories []ui.SettingsCategory, query string) []ui.SettingsCategory {
	var out []ui.SettingsCategory
	for _, r := range ui.SearchSettings(categories, query) {
		c, g := categories[r.Category], categories[r.Category].Groups[r.Group]
		if n := len(out); n == 0 || out[n-1].ID != c.ID {
			c.Groups = nil
			out = append(out, c)
		}
		last := &out[len(out)-1]
		if n := len(last.Groups); n == 0 || last.Groups[n-1].ID != g.ID {
			g.Items = nil
			last.Groups = append(last.Groups, g)
		}
		group := &last.Groups[len(last.Groups)-1]
		group.Items = append(group.Items, categories[r.Category].Groups[r.Group].Items[r.Item])
	}
	return out
}

func choice[T comparable](options []ui.Option[T], get func(settings.Config) T, set func(*settings.Config, T), v *viewer, id string) core.Node {
	return ui.Select[T]{Options: options, TestID: id, Style: fieldStyle(200), Value: func() T { return get(v.cfg.Get()) },
		OnChange: func(x T) { v.update(func(c *settings.Config) { set(c, x) }) }}
}

// bottomTrigger sets how far above the bottom edge the pointer opens the
// thumbnail strip and the bottom toolbar, its value in points beside it.
func bottomTrigger(cx *core.Scope, v *viewer) core.Node {
	value := func() float64 { return float64(v.cfg.Get().BottomTrigger) }
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12}, Children: []core.Node{
		ui.Slider{TestID: "bottom-trigger", Label: locales.PrefsBottomTrigger(cx), Min: settings.MinBottomTrigger, Max: settings.MaxBottomTrigger, Step: 4,
			Value: value, OnChange: func(x float64) { v.update(func(c *settings.Config) { c.BottomTrigger = int(x) }) },
			Style: core.Style{Width: core.Pt(180), FlexShrink: core.Shrink(1)}},
		ui.Tabular(core.Text{ContentFunc: func() string { return strconv.Itoa(int(value())) + " px" },
			Style: core.Style{FontSize: textBody, LineHeight: 20, MinWidth: core.Pt(48), TextAlign: core.TextAlignRight}, StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted)}),
	}}
}

func toggle(get func(settings.Config) bool, set func(*settings.Config, bool), v *viewer, id string) core.Node {
	return ui.Switch{TestID: id, Checked: func() bool { return get(v.cfg.Get()) },
		OnChange: func(on bool) { v.update(func(c *settings.Config) { set(c, on) }) }}
}

// categories is the single model for sidebar, search and page content.
// Config field bindings stay the same when controls move between pages.
func (p preferences) categories(cx *core.Scope) []ui.SettingsCategory {
	v := p.v
	fits := []ui.Option[settings.Fit]{{Value: settings.FitShrink, Label: locales.PrefsFitShrink(cx)},
		{Value: settings.FitWindow, Label: locales.PrefsFitWindow(cx)}, {Value: settings.FitOriginal, Label: locales.PrefsFitOriginal(cx)}}
	var steps, intervals, speeds []ui.Option[float64]
	for _, s := range []float64{1.1, 1.25, 1.5, 2} {
		steps = append(steps, ui.Option[float64]{Value: s, Label: "× " + strconv.FormatFloat(s, 'f', -1, 64)})
	}
	for _, s := range []float64{1, 2, 3, 5, 10, 20} {
		intervals = append(intervals, ui.Option[float64]{Value: s, Label: strconv.FormatFloat(s, 'f', -1, 64)})
	}
	for _, s := range settings.AnimationSpeeds {
		speeds = append(speeds, ui.Option[float64]{Value: s, Label: "× " + strconv.FormatFloat(s, 'f', -1, 64)})
	}
	places := []ui.Option[settings.TitlePlace]{{Value: settings.TitleLeft, Label: locales.PrefsTitlePlaceLeft(cx)},
		{Value: settings.TitleCenter, Label: locales.PrefsTitlePlaceCenter(cx)}, {Value: settings.TitleRight, Label: locales.PrefsTitlePlaceRight(cx)}}
	sorts := []ui.Option[settings.Sort]{{Value: settings.SortName, Label: locales.PrefsSortName(cx)},
		{Value: settings.SortModified, Label: locales.PrefsSortModified(cx)}, {Value: settings.SortSize, Label: locales.PrefsSortSize(cx)}}
	infoPlaces := []ui.Option[string]{
		{Value: settings.InfoTopLeft, Label: locales.InfoTopLeft(cx)}, {Value: settings.InfoTopRight, Label: locales.InfoTopRight(cx)},
		{Value: settings.InfoBottomLeft, Label: locales.InfoBottomLeft(cx)}, {Value: settings.InfoBottomRight, Label: locales.InfoBottomRight(cx)},
		{Value: settings.InfoCustom, Label: locales.InfoCustom(cx)},
	}
	return []ui.SettingsCategory{
		{ID: "general", Title: locales.PrefsGeneral(cx), Description: locales.PrefsGeneralHint(cx), Icon: solar.Settings, Groups: []ui.SettingsGroup{
			{ID: "window", Title: locales.PrefsGeneralGroup(cx), Items: []ui.SettingsItem{
				{ID: "always-on-top", Title: locales.PrefsAlwaysOnTop(cx), Control: toggle(func(c settings.Config) bool { return c.AlwaysOnTop }, func(c *settings.Config, on bool) { c.AlwaysOnTop = on }, v, "always-on-top")},
				{ID: "title-bar", Title: locales.PrefsShowTitleBar(cx), Control: toggle(func(c settings.Config) bool { return c.ShowTitleBar }, func(c *settings.Config, on bool) { c.ShowTitleBar = on }, v, "title-bar")},
				{ID: "hover-title", Title: locales.PrefsHoverTitle(cx), Control: withTip(locales.PrefsHoverTitleHint(cx), toggle(func(c settings.Config) bool { return c.HoverTitle }, func(c *settings.Config, on bool) { c.HoverTitle = on }, v, "hover-title"))},
				{ID: "hover-title-place", Title: locales.PrefsHoverTitlePlace(cx), Control: choice(places, func(c settings.Config) settings.TitlePlace { return c.HoverTitlePlace }, func(c *settings.Config, x settings.TitlePlace) { c.HoverTitlePlace = x }, v, "hover-title-place")},
			}},
			{ID: "startup", Title: locales.PrefsStartup(cx), Items: []ui.SettingsItem{
				{ID: "remember-window", Title: locales.PrefsRememberWindow(cx), Control: toggle(func(c settings.Config) bool { return c.RememberWindow }, func(c *settings.Config, on bool) { c.RememberWindow = on }, v, "remember-window")},
				{ID: "open-maximized", Title: locales.PrefsOpenMaximized(cx), Control: toggle(func(c settings.Config) bool { return c.OpenMaximized }, func(c *settings.Config, on bool) { c.OpenMaximized = on }, v, "open-maximized")},
				{ID: "multiple-windows", Title: locales.PrefsMultipleWindows(cx), Control: withTip(locales.PrefsMultipleWindowsHint(cx), toggle(func(c settings.Config) bool { return c.MultipleWindows }, func(c *settings.Config, on bool) { c.MultipleWindows = on }, v, "multiple-windows"))},
			}},
		}},
		{ID: "display", Title: locales.PrefsDisplay(cx), Description: locales.PrefsDisplayHint(cx), Icon: solar.Gallery, Groups: []ui.SettingsGroup{
			{ID: "image", Title: locales.PrefsDisplayGroup(cx), Items: []ui.SettingsItem{
				{ID: "fit", Title: locales.PrefsFit(cx), Control: choice(fits, func(c settings.Config) settings.Fit { return c.Fit }, func(c *settings.Config, x settings.Fit) { c.Fit = x }, v, "fit")},
				{ID: "zoom-step", Title: locales.PrefsZoomStep(cx), Control: choice(steps, func(c settings.Config) float64 { return c.ZoomStep }, func(c *settings.Config, x float64) { c.ZoomStep = x }, v, "zoom-step")},
				{ID: "smooth-zoom", Title: locales.PrefsSmoothZoom(cx), Control: toggle(func(c settings.Config) bool { return c.SmoothZoom }, func(c *settings.Config, on bool) { c.SmoothZoom = on }, v, "smooth-zoom")},
				{ID: "color-management", Title: locales.PrefsColorManagement(cx), Control: toggle(func(c settings.Config) bool { return c.ColorManagement }, func(c *settings.Config, on bool) { c.ColorManagement = on }, v, "color-management")},
			}},
			{ID: "overlays", Title: locales.PrefsOverlays(cx), Items: []ui.SettingsItem{
				{ID: "show-info", Title: locales.PrefsShowInfo(cx), Control: toggle(func(c settings.Config) bool { return c.ShowInfo }, func(c *settings.Config, on bool) { c.ShowInfo = on }, v, "show-info")},
				{ID: "info-place", Title: locales.PrefsInfoPlace(cx), Control: withTip(locales.PrefsInfoPlaceHint(cx),
					choice(infoPlaces, func(c settings.Config) string { return c.InfoPosition.Anchor }, func(c *settings.Config, x string) { c.InfoPosition.Anchor = x }, v, "info-place"))},
				{ID: "navigator", Title: locales.PrefsNavigator(cx), Control: withTip(locales.PrefsNavigatorHint(cx), toggle(func(c settings.Config) bool { return c.Navigator }, func(c *settings.Config, on bool) { c.Navigator = on }, v, "navigator"))},
			}},
		}},
		{ID: "browse", Title: locales.PrefsBrowse(cx), Description: locales.PrefsBrowseHint(cx), Icon: solar.PostsCarouselHorizontal, Groups: []ui.SettingsGroup{
			{ID: "navigation", Title: locales.PrefsBrowseGroup(cx), Items: []ui.SettingsItem{
				{ID: "sort", Title: locales.PrefsSort(cx), Control: choice(sorts, func(c settings.Config) settings.Sort { return c.Sort }, func(c *settings.Config, x settings.Sort) { c.Sort = x }, v, "sort")},
				{ID: "descending", Title: locales.PrefsSortDescending(cx), Control: toggle(func(c settings.Config) bool { return c.SortDescending }, func(c *settings.Config, on bool) { c.SortDescending = on }, v, "descending")},
				{ID: "loop", Title: locales.PrefsLoop(cx), Control: toggle(func(c settings.Config) bool { return c.Loop }, func(c *settings.Config, on bool) { c.Loop = on }, v, "loop")},
				{ID: "filmstrip", Title: locales.PrefsFilmstrip(cx), Control: withTip(locales.PrefsFilmstripHint(cx), toggle(func(c settings.Config) bool { return c.Filmstrip }, func(c *settings.Config, on bool) { c.Filmstrip = on }, v, "filmstrip"))},
				{ID: "bottom-trigger", Title: locales.PrefsBottomTrigger(cx), Control: withTip(locales.PrefsBottomTriggerHint(cx), bottomTrigger(cx, v))},
				{ID: "bottom-toolbar", Title: locales.PrefsBottomToolbar(cx), Control: withTip(locales.PrefsBottomToolbarHint(cx), toggle(func(c settings.Config) bool { return c.BottomToolbar }, func(c *settings.Config, on bool) { c.BottomToolbar = on }, v, "bottom-toolbar"))},
				{ID: "edge-clicks", Title: locales.PrefsEdgeClicks(cx), Control: withTip(locales.PrefsEdgeClicksHint(cx), toggle(func(c settings.Config) bool { return c.EdgeClicks }, func(c *settings.Config, on bool) { c.EdgeClicks = on }, v, "edge-clicks"))},
			}},
			{ID: "playback", Title: locales.PrefsKeyboardAnimation(cx), Items: []ui.SettingsItem{
				{ID: "slideshow", Title: locales.PrefsSlideshow(cx), Control: choice(intervals, func(c settings.Config) float64 { return c.SlideshowSeconds }, func(c *settings.Config, x float64) { c.SlideshowSeconds = x }, v, "slideshow")},
				{ID: "animation-speed", Title: locales.PrefsAnimationSpeed(cx), Control: choice(speeds, func(c settings.Config) float64 { return c.AnimationSpeed }, func(c *settings.Config, x float64) { c.AnimationSpeed = x }, v, "animation-speed")},
			}},
		}},
		// Everyday file commands come first; design-file components are
		// optional and default off, so they follow the common options.
		{ID: "files", Title: locales.PrefsFiles(cx), Description: locales.PrefsFilesHint(cx), Icon: solar.FolderWithFiles, Groups: append([]ui.SettingsGroup{
			{ID: "delete", Title: locales.PrefsFilesGroup(cx), Items: []ui.SettingsItem{
				{ID: "confirm-delete", Title: locales.PrefsConfirmDelete(cx), Control: toggle(func(c settings.Config) bool { return c.ConfirmDelete }, func(c *settings.Config, on bool) { c.ConfirmDelete = on }, v, "confirm-delete")},
				{ID: "external-editor", Title: locales.PrefsExternalEditor(cx),
					Control: pathSetting(cx, v, "external-editor", locales.PrefsExternalEditorHint(cx), func(c settings.Config) string { return c.ExternalEditor }, func(c *settings.Config, path string) { c.ExternalEditor = path }, v.pickEditor)},
				{ID: "target-folder", Title: locales.PrefsTargetFolder(cx),
					Control: pathSetting(cx, v, "target-folder", locales.PrefsTargetFolderHint(cx), func(c settings.Config) string { return c.TargetFolder }, func(c *settings.Config, path string) { c.TargetFolder = path }, func(done func(string)) {
						v.cx.PickDirectories(core.PickDirectoriesOptions{Title: locales.PickFolder(v.cx)}, func(dirs []core.Directory, err error) {
							if err == nil && len(dirs) > 0 && dirs[0].Path != "" {
								done(dirs[0].Path)
							}
						})
					})},
			}},
		}, p.designGroups(cx)...)},
		p.defaultAppCategory(cx),
		{ID: "mouse", Title: locales.PrefsMouse(cx), Description: locales.PrefsMouseHint(cx), Icon: solar.Mouse, Groups: p.mouseGroups(cx)},
		{ID: "keyboard", Title: locales.PrefsKeyboard(cx), Description: locales.PrefsKeyboardHint(cx), Icon: solar.Keyboard, Groups: p.keyboardGroups(cx)},
		{ID: "about", Title: locales.PrefsAbout(cx), Description: locales.PrefsAboutHint(cx), Icon: solar.InfoCircle, Groups: aboutGroups(cx, v)},
	}
}

// Keep one searchable item per extension. Group only the matches so a
// search for .png does not return every format opened by the same app.
func (p preferences) defaultAppCategory(cx *core.Scope) ui.SettingsCategory {
	group := ui.SettingsGroup{ID: "associations", Title: locales.PrefsDefaultAppsGroup(cx), Actions: []core.Node{
		headingTip{infoTip(cx, "tip-default-apps", locales.PrefsDefaultAppsHint(cx))},
		ui.Button{TestID: "default-apps-refresh", Text: locales.DesignRefresh(cx), Variant: ui.ButtonGhost,
			Style: buttonStyle(), TextStyle: core.Style{FontSize: textBody}, Disabled: p.appsBusy.Get, OnPress: p.refreshApps},
		ui.Button{TestID: "default-apps-open", Text: locales.PrefsDefaultAppOpen(cx), Variant: ui.ButtonPrimary,
			Style: buttonStyle(), TextStyle: core.Style{FontSize: textBody},
			OnPress: func() { p.v.openWebURL(cx, associations.SettingsURL()) }},
	}}
	entries := p.defaultApps.Get()
	group.Items = make([]ui.SettingsItem, 0, len(entries))
	for _, entry := range entries {
		app := entry.Application
		if app == "" {
			app = locales.PrefsDefaultAppNotSet(cx)
		}
		group.Items = append(group.Items, ui.SettingsItem{Title: app, Description: entry.Extension})
	}
	if len(entries) == 0 {
		group.Items = []ui.SettingsItem{{ID: "status", Title: pick(entries == nil, locales.PrefsDefaultAppsLoading(cx), locales.PrefsEmpty(cx))}}
	}
	return ui.SettingsCategory{ID: defaultAppsID, Title: locales.PrefsDefaultApps(cx), Description: locales.PrefsDefaultAppsHint(cx),
		Icon: solar.LinkMinimalistic2, Groups: []ui.SettingsGroup{group}}
}

func defaultAppRows(cx *core.Scope, items []ui.SettingsItem) []ui.SettingsItem {
	if len(items) == 1 && items[0].ID == "status" {
		return items
	}
	var apps []string
	byApp := make(map[string][]string)
	unset := locales.PrefsDefaultAppNotSet(cx)
	for _, item := range items {
		if app := item.Title; app != unset && len(byApp[app]) == 0 {
			apps = append(apps, app)
		}
		byApp[item.Title] = append(byApp[item.Title], item.Description)
	}
	if len(byApp[unset]) > 0 {
		apps = append(apps, unset)
	}
	var rows []ui.SettingsItem
	colors := ui.ColorsOf(cx)
	for _, app := range apps {
		exts := byApp[app]
		slices.Sort(exts)
		var formats []core.Node
		for _, ext := range exts {
			formats = append(formats, core.Text{TestID: "default-app-extension-" + strings.TrimPrefix(ext, "."), Content: ext,
				Style: core.Style{MinWidth: core.Pt(56), FlexShrink: core.NoShrink, LineHeight: 20, FontSize: textBody}, StyleFunc: ui.Colored(colors.Text)})
		}
		name := core.Text{Content: app, Style: core.Style{FontSize: textBody, FontWeight: ui.Semibold, LineHeight: 20}, StyleFunc: ui.Colored(colors.Text)}
		count := workLabel(cx, locales.PrefsDefaultAppsCount(cx, strconv.Itoa(len(exts))))
		row := core.View{Style: core.Style{Direction: core.Row, Gap: 20, Padding: core.Symmetric(16, 0)}, Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(136), FlexShrink: core.NoShrink, Gap: 4}, Children: []core.Node{name, count}},
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, RowGap: 4, ColumnGap: 8, MinWidth: core.Pt(0), FlexGrow: 1, FlexBasis: core.Pt(0)}, Children: formats},
		}}
		rows = append(rows, ui.SettingsItem{ID: strings.TrimPrefix(exts[0], "."), Content: row})
	}
	return rows
}

func defaultAppExtensions() []string {
	exts := append(catalog.ImageExtensions(), catalog.DesignExtensions()...)
	exts = append(exts, catalog.ArchiveExtensions()...)
	return append(exts, catalog.Model3DExtensions()...)
}

// The chosen path is the row's value line, truncated to two lines, so the
// buttons keep the panel's right edge. Clear shows only when there is a path.
func pathSetting(cx *core.Scope, v *viewer, id, tip string, get func(settings.Config) string, set func(*settings.Config, string), choose func(done func(string))) core.Node {
	value := func() string {
		if path := get(v.cfg.Get()); path != "" {
			return path
		}
		return locales.PrefsNotSet(cx)
	}
	return withValue(tip, value, ui.HStack{Gap: 8, Children: []core.Node{
		core.Show{When: func() bool { return get(v.cfg.Get()) != "" }, Then: func(*core.Scope) core.Node {
			return ui.Button{TestID: id + "-clear", Variant: ui.ButtonGhost, Style: buttonStyle(), TextStyle: core.Style{FontSize: textBody}, Text: locales.PrefsClear(cx), OnPress: func() { v.update(func(c *settings.Config) { set(c, "") }) }}
		}},
		ui.Button{TestID: id + "-choose", Variant: ui.ButtonOutline, Style: buttonStyle(), TextStyle: core.Style{FontSize: textBody}, Text: locales.PrefsChoose(cx), OnPress: func() { choose(func(path string) { v.update(func(c *settings.Config) { set(c, path) }) }) }},
	}})
}

func (p preferences) mouseGroups(cx *core.Scope) []ui.SettingsGroup {
	v := p.v
	options := []ui.Option[settings.Action]{{Value: settings.None, Label: actionLabel(cx, settings.None)}}
	for _, a := range settings.Actions {
		options = append(options, ui.Option[settings.Action]{Value: a, Label: actionLabel(cx, a)})
	}
	groups := []struct {
		id, title string
		gestures  []settings.Gesture
	}{
		{"buttons", locales.PrefsMouseButtons(cx), []settings.Gesture{settings.MiddleClick, settings.BackButton, settings.ForwardButton, settings.LeftDoubleClick, settings.RightClick}},
		{"wheel", locales.PrefsMouseWheel(cx), []settings.Gesture{settings.WheelUp, settings.WheelDown}},
		{"modified", locales.PrefsMouseModifiedWheel(cx), []settings.Gesture{settings.CtrlWheelUp, settings.CtrlWheelDown, settings.ShiftWheelUp, settings.ShiftWheelDown, settings.AltWheelUp, settings.AltWheelDown}},
	}
	var out []ui.SettingsGroup
	for _, g := range groups {
		group := ui.SettingsGroup{ID: g.id, Title: g.title}
		for _, gesture := range g.gestures {
			group.Items = append(group.Items, ui.SettingsItem{ID: string(gesture), Title: gestureLabel(cx, gesture),
				Control: ui.Select[settings.Action]{Options: options, TestID: "mouse-" + string(gesture), Searchable: true, Style: fieldStyle(232),
					Value: func() settings.Action {
						if a := v.cfg.Get().Mouse[gesture]; a != "" {
							return a
						}
						return settings.None
					},
					OnChange: func(a settings.Action) { v.update(func(c *settings.Config) { c.Mouse[gesture] = a }) }}})
		}
		out = append(out, group)
	}
	return out
}

func (p preferences) keyboardGroups(cx *core.Scope) []ui.SettingsGroup {
	cfg := core.Untracked(cx, p.v.cfg.Get)
	groups := []struct {
		id, title string
		actions   []settings.Action
	}{
		{"navigation", locales.PrefsKeyboardNavigation(cx), []settings.Action{settings.Previous, settings.Next, settings.First, settings.Last}},
		{"image", locales.PrefsKeyboardView(cx), []settings.Action{settings.ZoomIn, settings.ZoomOut, settings.ZoomFit, settings.ZoomOriginal, settings.RotateLeft, settings.RotateRight, settings.FlipH, settings.FlipV, settings.Info, settings.Navigator, settings.Filmstrip}},
		{"window", locales.PrefsKeyboardWindow(cx), []settings.Action{settings.FullScreen, settings.Escape, settings.Close, settings.Minimize, settings.AlwaysOnTop, settings.TitleBar, settings.Menu, settings.Preferences}},
		{"files", locales.PrefsKeyboardFiles(cx), []settings.Action{settings.Open, settings.Reveal, settings.CopyImage, settings.CopyPath, settings.Rename, settings.CopyTo, settings.MoveTo, settings.Edit, settings.Export, settings.Print, settings.OpenWith, settings.Properties, settings.ExportVideo, settings.Delete}},
		{"animation", locales.PrefsKeyboardAnimation(cx), []settings.Action{settings.Slideshow, settings.AnimPause, settings.AnimPrev, settings.AnimNext, settings.AnimSlower, settings.AnimFaster}},
	}
	var out []ui.SettingsGroup
	for _, g := range groups {
		group := ui.SettingsGroup{ID: g.id, Title: g.title}
		for _, action := range g.actions {
			// Search matches both the stored names and the chip labels.
			keywords := append([]string{}, cfg.Keys[action]...)
			for _, key := range cfg.Keys[action] {
				keywords = append(keywords, keyLabel(key))
			}
			group.Items = append(group.Items, ui.SettingsItem{ID: "key-" + string(action), Title: actionLabel(cx, action), Keywords: keywords, Control: shortcutField{v: p.v, action: action}})
		}
		out = append(out, group)
	}
	return out
}

// keyNames are the chip labels of named keys; letters and function keys
// are upper-cased, and other keys keep their character.
var keyNames = map[string]string{"left": "←", "right": "→", "up": "↑", "down": "↓", "pageup": "PgUp", "pagedown": "PgDn",
	"escape": "Esc", "delete": "Del", "insert": "Ins", "backspace": "Backspace", "space": "Space", "enter": "Enter", "tab": "Tab", "home": "Home", "end": "End"}

// keyLabel shows a stored shortcut such as "ctrl+shift+n" as "Ctrl + Shift + N".
// Modifiers come in core.KeyEvent.Shortcut's order: ctrl, alt, shift, meta.
func keyLabel(key string) string {
	var parts []string
	for _, m := range []struct{ prefix, name string }{{"ctrl+", "Ctrl"}, {"alt+", "Alt"}, {"shift+", "Shift"}, {"meta+", "Win"}} {
		if strings.HasPrefix(key, m.prefix) && len(key) > len(m.prefix) {
			parts, key = append(parts, m.name), key[len(m.prefix):]
		}
	}
	if name, ok := keyNames[key]; ok {
		key = name
	} else {
		key = strings.ToUpper(key)
	}
	return strings.Join(append(parts, key), " + ")
}

// shortcutField shows an action's shortcuts as removable key chips and an
// Add button that records the next key pressed. It reads the saved config
// directly, so restoring defaults refreshes it without a draft to sync.
type shortcutField struct {
	v      *viewer
	action settings.Action
}

func (f shortcutField) Render(cx *core.Scope) core.Node {
	v, a, colors := f.v, f.action, ui.ColorsOf(cx)
	recording := core.NewSignal(cx, false)
	recorder := &core.Ref{}
	set := func(keys []string) { v.update(func(c *settings.Config) { c.Keys[a] = keys }) }
	chips := core.Dynamic(func(cx *core.Scope) core.Node {
		keys := v.cfg.Get().Keys[a]
		var children []core.Node
		if len(keys) == 0 {
			children = append(children, ui.Text(locales.PrefsNotSet(cx), textSmall, ui.Regular, colors.Muted))
		}
		for i, key := range keys {
			label := keyLabel(key)
			children = append(children, core.View{TestID: "key-chip-" + string(a) + "-" + strconv.Itoa(i), StyleFunc: func() core.Style {
				return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Height: core.Pt(28), Padding: core.Edges{Left: 10, Right: 2},
					CornerRadius: radiusControl, BorderWidth: 1, BorderColor: colors.FieldBorder(), Background: colors.Field()}
			}, Children: []core.Node{
				core.Text{Content: label, Style: core.Style{FontSize: textSmall, LineHeight: 20}, StyleFunc: ui.Colored(colors.Text)},
				ui.IconButton{TestID: "key-remove-" + string(a) + "-" + strconv.Itoa(i), Icon: solar.CloseCircle, Variant: ui.IconButtonGhost, Size: 24, IconSize: 14, Tint: colors.Muted,
					Label: locales.PrefsRemoveKey(cx, label), OnPress: func() {
						set(append(append([]string{}, keys[:i]...), keys[i+1:]...))
					}},
			}})
		}
		return core.View{TestID: "keys-" + string(a), Style: core.Style{Direction: core.Row, Wrap: core.Wrap, JustifyContent: core.JustifyEnd, AlignItems: core.AlignCenter, Gap: 8}, Children: children}
	})
	record := core.View{Ref: recorder, Focusable: func() bool { return true }, TestID: "recorder-" + string(a), OnBlur: func() { recording.Set(false) },
		OnKeyDown: func(e core.KeyEvent) bool {
			if !recording.Get() {
				return false
			}
			key := e.Shortcut()
			if key == "" {
				return true
			} // wait for a key beyond the modifier itself
			keys := v.cfg.Get().Keys[a]
			if !slices.Contains(keys, key) {
				set(append(append([]string{}, keys...), key))
			}
			recording.Set(false)
			return true
		}, Children: []core.Node{ui.Button{TestID: "record-" + string(a), Variant: ui.ButtonOutline, TextStyle: core.Style{FontSize: textBody}, Style: buttonStyle().Merge(core.Style{MinWidth: core.Pt(88)}), TextFunc: func() string {
			if recording.Get() {
				return locales.PrefsRecording(cx)
			}
			return locales.PrefsRecord(cx)
		}, OnPress: func() { recording.Set(true); recorder.Focus() }}}}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinWidth: core.Pt(0)}, Children: []core.Node{
		core.View{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{chips}}, record}}
}
