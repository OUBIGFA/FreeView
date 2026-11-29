package main

import (
	"path/filepath"
	"testing"

	"github.com/OUBIGFA/FreeView/internal/settings"
	"github.com/nsgo-dev/nsgo/core"
)

func TestCustomWheelAndClickBindingsUseTheirOwnGesture(t *testing.T) {
	dir := folder(t, map[string][2]int{"a.png": {20, 20}})
	app, v := inspectViewer(t)
	app.Post(func() { v.cfgPath = "" }) // This test checks input routing, not asynchronous persistence.
	app.DropFiles("id:viewport", fileURI(filepath.Join(dir, "a.png")))
	app.Key("i")
	waitInfo(t, app, "a.png")
	for _, tc := range []struct {
		gesture settings.Gesture
		mods    core.Modifiers
		delta   core.Points
	}{
		{settings.WheelUp, core.Modifiers{}, 120}, {settings.WheelDown, core.Modifiers{}, -120},
		{settings.CtrlWheelUp, core.Modifiers{Control: true}, 120}, {settings.CtrlWheelDown, core.Modifiers{Control: true}, -120},
		{settings.ShiftWheelUp, core.Modifiers{Shift: true}, 120}, {settings.ShiftWheelDown, core.Modifiers{Shift: true}, -120},
		{settings.AltWheelUp, core.Modifiers{Alt: true}, 120}, {settings.AltWheelDown, core.Modifiers{Alt: true}, -120},
		{settings.LeftDoubleClick, core.Modifiers{}, 0}, {settings.RightClick, core.Modifiers{}, 0},
	} {
		app.Post(func() {
			v.info.Set(false)
			v.update(func(c *settings.Config) {
				for _, g := range settings.Gestures {
					c.Mouse[g] = settings.None
				}
				c.Mouse[tc.gesture] = settings.Info
			})
		})
		app.Settle()
		switch tc.gesture {
		case settings.LeftDoubleClick:
			app.DoublePress("id:viewport")
		case settings.RightClick:
			app.RightClick("id:viewport")
		default:
			app.Wheel("id:viewport", core.Point{Y: tc.delta}, tc.mods)
		}
		if !app.Exists("id:info") {
			t.Errorf("%s did not run its assigned action", tc.gesture)
		}
	}
}
