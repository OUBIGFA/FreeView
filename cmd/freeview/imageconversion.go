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
var compressionQuery = imageconversion.Compression
var changeCompression = imageconversion.SetCompression
var conversionWorking atomic.Bool

type conversionSnapshot struct {
	status imageconversion.Status
	err    error
	loaded bool
}

func (v *viewer) refreshConversion() {
	v.conversionSeq++
	seq, query, compression := v.conversionSeq, conversionStateQuery, compressionQuery
	go func() {
		state, err := query()
		compress, compressErr := compression()
		if err == nil {
			err = compressErr // shown on the conversion row, which then stays locked
		}
		v.cx.Post(func() {
			if v.conversionSeq == seq {
				v.conversionState.Set(conversionSnapshot{state, err, true})
				v.conversionCompress.Set(compress)
			}
		})
	}()
}

// setCompression writes one registry value, fast enough for the UI thread.
// The bumped sequence discards a status read that started before the write.
func (v *viewer) setCompression(on bool) {
	v.conversionSeq++
	if err := changeCompression(on); err != nil {
		v.showAlert(core.AlertConfig{Title: locales.ConversionCompressTitle(v.cx), Message: locales.DesignInstallFailed(v.cx, err.Error()), Cancelable: true,
			Actions: []core.AlertAction{{Label: locales.UpdateOk(v.cx), Role: core.AlertDefault}}}, func(int) {})
		return
	}
	v.conversionCompress.Set(on)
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

// compressionItem is off by default; off keeps the original conversion. It can
// change only while the menu component is installed and ready.
func (p preferences) compressionItem(cx *core.Scope) ui.SettingsItem {
	v := p.v
	return ui.SettingsItem{ID: "image-compression", Title: locales.ConversionCompressTitle(cx),
		Control: withTip(locales.ConversionCompressHint(cx), ui.Switch{TestID: "image-compression",
			Checked: v.conversionCompress.Get,
			Disabled: func() bool {
				s := v.conversionState.Get()
				return v.conversionBusy.Get() || !s.loaded || s.err != nil || !s.status.Ready
			},
			OnChange: v.setCompression})}
}
