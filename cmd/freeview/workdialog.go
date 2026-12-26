package main

import (
	"fmt"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

type dialogStatus struct {
	Text string
	Err  bool
}

func workRootStyle(cx *core.Scope, v *viewer) core.Style {
	return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Direction: core.Row,
		Background: cx.Palette().Background, Color: ui.ColorsOf(cx).Text(),
		FontFamily: uiFontFamily(v.cfg.Get().UIFont)}
}

func workHeading(cx *core.Scope, text string) core.Text {
	return ui.Text(text, textTitle, ui.Semibold, ui.ColorsOf(cx).Text)
}

func workLabel(cx *core.Scope, text string) core.Text {
	return ui.Text(text, textSmall, ui.Regular, ui.ColorsOf(cx).Muted)
}

func workVerticalLine(cx *core.Scope) core.View {
	return core.View{StyleFunc: func() core.Style {
		return core.Style{Width: core.Pt(1), Background: cx.Palette().Colors["line"]}
	}}
}

// itemSelection stores one byte per catalog item so it remains comparable and
// lightweight enough for a signal while preserving the catalog's display order.
type itemSelection string

func singleSelection(index int) itemSelection {
	if index < 0 {
		return ""
	}
	bits := make([]byte, index+1)
	bits[index] = 1
	return itemSelection(bits)
}

func allSelection(count int) itemSelection {
	bits := make([]byte, max(0, count))
	for index := range bits {
		bits[index] = 1
	}
	return itemSelection(bits)
}

func (s itemSelection) contains(index int) bool {
	return index >= 0 && index < len(s) && s[index] != 0
}

func (s itemSelection) with(index int, on bool) itemSelection {
	if index < 0 {
		return s
	}
	length := max(len(s), index+1)
	bits := make([]byte, length)
	copy(bits, s)
	if on {
		bits[index] = 1
	} else {
		bits[index] = 0
	}
	return itemSelection(bits)
}

func (s itemSelection) count() int {
	count := 0
	for index := range len(s) {
		if s[index] != 0 {
			count++
		}
	}
	return count
}

func (s itemSelection) indices() []int {
	indices := make([]int, 0, s.count())
	for index := range len(s) {
		if s[index] != 0 {
			indices = append(indices, index)
		}
	}
	return indices
}

// Both workflows use the same virtual list, including the order and the
// archive path used to distinguish files with the same base name.
func workList(id string, sources []workSource, selected *core.Signal[itemSelection], busy func() bool, change func(int, bool)) core.List {
	return core.List{TestID: id + "-list", Count: func() int { return len(sources) }, Key: func(i int) any { return i },
		EstimatedSize: 24, Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
		Row: func(cx *core.Scope, row core.ListRow) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				index := row.Index()
				return ui.Checkbox{TestID: fmt.Sprintf("%s-image-%d", id, index), Text: sources[index].label(),
					Checked: func() bool { return selected.Get().contains(index) }, Disabled: busy,
					OnChange: func(on bool) { change(index, on) }}
			})
		}}
}
