package main

import (
	"errors"
	"sync/atomic"

	"github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/imageconversion"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

var conversionStateQuery = imageconversion.State
var changeConversion = imageconversion.SetEnabled
var conversionWorking atomic.Bool

type conversionSnapshot struct {
	status imageconversion.Status
	err    error
	loaded bool
}

func (v *viewer) refreshConversion() {
	v.conversionSeq++
	seq, query := v.conversionSeq, conversionStateQuery
	go func() {
		state, err := query()
		v.cx.Post(func() {
			if v.conversionSeq == seq {
				v.conversionState.Set(conversionSnapshot{state, err, true})
			}
		})
	}()
}

func (v *viewer) setConversion(on bool) {
	if !conversionWorking.CompareAndSwap(false, true) {
		return
	}
	v.conversionBusy.Set(true)
	v.conversionSeq++
	action, query := changeConversion, conversionStateQuery
	go func() {
		err := action(on)
		state, stateErr := query()
		conversionWorking.Store(false)
		v.cx.Post(func() {
			v.conversionBusy.Set(false)
			// A reopened preferences window may have queried the old state while
			// the operation was running. Completion supersedes all those reads.
			v.conversionSeq++
			v.conversionState.Set(conversionSnapshot{state, stateErr, true})
			if err != nil && !errors.Is(err, imageconversion.ErrCanceled) {
				v.showAlert(core.AlertConfig{Title: locales.ConversionTitle(v.cx), Message: locales.DesignInstallFailed(v.cx, err.Error()), Cancelable: true,
					Actions: []core.AlertAction{{Label: locales.UpdateOk(v.cx), Role: core.AlertDefault}}}, func(int) {})
			}
		})
	}()
}

func (p preferences) conversionItem(cx *core.Scope) ui.SettingsItem {
	v := p.v
	value := func() string {
		s := v.conversionState.Get()
		switch {
		case v.conversionBusy.Get():
			return locales.DesignWorking(cx)
		case !s.loaded:
			return locales.DesignChecking(cx)
		case s.err != nil:
			return locales.DesignInstallFailed(cx, s.err.Error())
		case s.status.Ready:
			return locales.ConversionEnabled(cx)
		case s.status.Installed:
			return locales.ConversionUnavailable(cx)
		default:
			return locales.ConversionDisabled(cx)
		}
	}
	return ui.SettingsItem{ID: "image-conversion", Title: locales.ConversionTitle(cx),
		Control: withValue(locales.ConversionHint(cx), value, ui.Switch{TestID: "image-conversion",
			Checked: func() bool { return v.conversionState.Get().status.Installed },
			Disabled: func() bool {
				return v.conversionBusy.Get() || !v.conversionState.Get().loaded || v.conversionState.Get().err != nil
			},
			OnChange: v.setConversion})}
}
