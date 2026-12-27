package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/OUBIGFA/FreeView/assets/icons/solar"
	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/associations"
	"github.com/OUBIGFA/FreeView/internal/catalog"
)

var (
	readDefaultApps  = associations.Snapshot
	chooseDefaultApp = associations.ChooseDefault
)

// The settings window owns the selection. Filtering and regrouping the
// snapshot must not move checks to another extension or discard them.
type defaultApps struct {
	cx       *core.Scope
	entries  *core.Signal[[]associations.Entry]
	selected *core.Signal[[]string]
	busy     *core.Signal[bool]
	message  *core.Signal[string]
}

func newDefaultApps(cx *core.Scope) *defaultApps {
	return &defaultApps{cx: cx, busy: core.NewSignal(cx, false), message: core.NewSignal(cx, ""),
		selected: core.NewSignalFunc(cx, []string(nil), slices.Equal[[]string]),
		entries: core.NewSignalFunc(cx, []associations.Entry(nil), func(a, b []associations.Entry) bool {
			// nil means not loaded, distinct from a completed empty snapshot.
			return (a == nil) == (b == nil) && slices.Equal(a, b)
		})}
}

func (a *defaultApps) refresh() {
	if !a.busy.GetUntracked() {
		a.busy.Set(true)
		a.message.Set("")
		a.load()
	}
}

func (a *defaultApps) load() {
	query := readDefaultApps
	go func() {
		rows := query(defaultAppExtensions())
		a.cx.Post(func() {
			a.entries.Set(rows)
			selected := slices.Clone(a.selected.GetUntracked())
			a.selected.Set(slices.DeleteFunc(selected, func(ext string) bool {
				return !slices.ContainsFunc(rows, func(row associations.Entry) bool { return row.Extension == ext })
			}))
			a.busy.Set(false)
		})
	}()
}

func (a *defaultApps) count(exts []string) int {
	selected := a.selected.Get()
	n := 0
	for _, ext := range exts {
		if slices.Contains(selected, ext) {
			n++
		}
	}
	return n
}

func (a *defaultApps) selectTypes(exts []string, on bool) {
	a.message.Set("")
	selected := slices.Clone(a.selected.GetUntracked())
	for _, ext := range exts {
		i := slices.Index(selected, ext)
		if on && i < 0 {
			selected = append(selected, ext)
		}
		if !on && i >= 0 {
			selected = slices.Delete(selected, i, i+1)
		}
	}
	a.selected.Set(selected)
}

func (a *defaultApps) apply() {
	selected := a.selected.GetUntracked()
	if len(selected) == 0 || a.busy.GetUntracked() {
		return
	}
	a.busy.Set(true)
	a.next(len(selected))
}

// Launch just one chooser at a time. Posting the result to the settings
// scope also prevents further dialogs after that window closes.
func (a *defaultApps) next(total int) {
	pending := a.selected.GetUntracked()
	if len(pending) == 0 {
		a.message.Set(locales.PrefsDefaultAppsDone(a.cx, strconv.Itoa(total)))
		a.load()
		return
	}
	ext := pending[0]
	a.message.Set(locales.PrefsDefaultAppsProgress(a.cx, ext, strconv.Itoa(total-len(pending)+1), strconv.Itoa(total)))
	owner, _ := desktop.NativeWindow(a.cx)
	choose := chooseDefaultApp
	go func() {
		ok, err := choose(owner.Handle, ext)
		a.cx.Post(func() {
			switch {
			case err != nil:
				a.message.Set(locales.PrefsDefaultAppsFailed(a.cx, ext))
			case !ok:
				a.message.Set(locales.PrefsDefaultAppsStopped(a.cx, ext))
			default:
				a.selected.Set(pending[1:])
				a.next(total)
				return
			}
			a.load()
		})
	}()
}

// The main page keeps these controls within reach while scrolling. A
// global search embeds the same actions next to just the matching types.
func (a *defaultApps) controls(cx *core.Scope, matches []ui.SettingsItem) core.Node {
	all := prefsAction("default-apps-all", locales.ExportAll(cx), a.busy.Get, func() {
		var exts []string
		if matches == nil {
			for _, row := range a.entries.GetUntracked() {
				exts = append(exts, row.Extension)
			}
		} else {
			for _, item := range matches {
				exts = append(exts, item.Description)
			}
		}
		a.selectTypes(exts, true)
	})
	noSelection := func() bool { return a.busy.Get() || len(a.selected.Get()) == 0 }
	clearSelection := prefsAction("default-apps-clear", locales.PrefsDefaultAppsClear(cx), noSelection, func() {
		a.selected.Set(nil)
		a.message.Set("")
	})
	apply := prefsAction("default-apps-apply", locales.PrefsDefaultAppsApply(cx), noSelection, a.apply)
	apply.Variant = ui.ButtonPrimary
	colors := ui.ColorsOf(cx)
	count := core.Text{TestID: "default-apps-count", ContentFunc: func() string {
		return locales.PrefsDefaultAppsSelected(cx, strconv.Itoa(len(a.selected.Get())))
	}, Style: core.Style{FontSize: textSmall, LineHeight: 20}, StyleFunc: ui.Colored(colors.Muted)}
	status := core.Text{TestID: "default-apps-status", ContentFunc: func() string {
		if message := a.message.Get(); message != "" {
			return message
		}
		return locales.PrefsDefaultAppsGuide(cx)
	}, Style: core.Style{FontSize: textSmall, LineHeight: 20}, StyleFunc: func() core.Style {
		return core.Style{Color: pick(a.message.Get() != "", colors.Text(), colors.Muted())}
	}}
	return core.View{TestID: "default-apps-controls", Style: core.Style{Padding: core.Symmetric(14, 0), Gap: 8}, Children: []core.Node{
		status,
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
			all, clearSelection, core.View{Style: core.Style{FlexGrow: 1}}, count, apply,
		}},
	}}
}

// Keep one searchable item per extension. Group only the matches so a
// search for .png does not return every format opened by the same app.
func (p preferences) defaultAppCategory(cx *core.Scope) ui.SettingsCategory {
	group := ui.SettingsGroup{ID: "associations", Title: locales.PrefsDefaultAppsGroup(cx), Actions: []core.Node{
		headingTip{infoTip(cx, "tip-default-apps", locales.PrefsDefaultAppsHint(cx))},
		prefsAction("default-apps-refresh", locales.DesignRefresh(cx), p.apps.busy.Get, p.apps.refresh),
		prefsAction("default-apps-open", locales.PrefsDefaultAppOpen(cx), p.apps.busy.Get, func() { p.v.openWebURL(cx, associations.SettingsURL()) }),
	}}
	entries := p.apps.entries.Get()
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

func (a *defaultApps) rows(cx *core.Scope, items []ui.SettingsItem) []ui.SettingsItem {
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
			formats = append(formats, ui.Checkbox{
				TestID: "default-app-extension-" + strings.TrimPrefix(ext, "."), Text: ext, Disabled: a.busy.Get,
				Style:    core.Style{MinWidth: core.Pt(76), MinHeight: core.Pt(28), FlexShrink: core.NoShrink, JustifyContent: core.JustifyStart},
				Checked:  func() bool { return slices.Contains(a.selected.Get(), ext) },
				OnChange: func(on bool) { a.selectTypes([]string{ext}, on) },
			})
		}
		name := core.Text{Content: app, Style: core.Style{FontSize: textBody, FontWeight: ui.Semibold, LineHeight: 20}, StyleFunc: ui.Colored(colors.Text)}
		count := workLabel(cx, locales.PrefsDefaultAppsCount(cx, strconv.Itoa(len(exts))))
		text := core.View{Style: core.Style{Gap: 4, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, Children: []core.Node{name, count}}
		var label core.Node
		if len(exts) > 1 {
			label = ui.Checkbox{TestID: "default-app-group-" + strings.TrimPrefix(exts[0], "."), Label: app, Children: []core.Node{text}, Style: core.Style{JustifyContent: core.JustifyStart, AlignItems: core.AlignStart},
				Disabled: a.busy.Get, Checked: func() bool { return a.count(exts) == len(exts) },
				Indeterminate: func() bool { n := a.count(exts); return n > 0 && n < len(exts) },
				OnChange:      func(on bool) { a.selectTypes(exts, on) }}
		} else {
			// Align a lone application name with the text beside a group checkbox.
			text.Style.Padding = core.Edges{Left: 24}
			label = text
		}
		row := core.View{Style: core.Style{Direction: core.Row, Gap: 20, Padding: core.Symmetric(16, 0)}, Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(136), FlexShrink: core.NoShrink, Padding: core.Edges{Top: 4}}, Children: []core.Node{label}},
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, RowGap: 2, ColumnGap: 8, MinWidth: core.Pt(0), FlexGrow: 1, FlexBasis: core.Pt(0)}, Children: formats},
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
