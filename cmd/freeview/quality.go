package main

// Color policy is captured on the engine and used by background display work.
import (
	"github.com/nsgo-dev/nsgo/core"

	"github.com/OUBIGFA/FreeView/internal/colorprofile"
	"github.com/OUBIGFA/FreeView/internal/winmouse"
)

// needsTransform reports whether data embeds a profile other than sRGB.
func needsTransform(data []byte) bool {
	prof := colorprofile.Embedded(data)
	return prof != nil && !colorprofile.IsSRGB(prof)
}

// colorTarget returns, for a heavy worker to call, what converts data's
// colors: the monitor's profile when color management is on and data
// embeds a profile other than sRGB (converted), else data's own profile,
// with which WIC changes no color. The monitor's profile is read once.
func (v *viewer) colorTarget() func(data []byte) (to []byte, converted bool) {
	e := &v.extras
	manage, display, read := v.cfg.Get().ColorManagement, e.display, e.displayRead
	hwnd := winmouse.Window()
	return func(data []byte) ([]byte, bool) {
		prof := colorprofile.Embedded(data)
		if !manage || prof == nil || colorprofile.IsSRGB(prof) {
			return prof, false
		}
		if !read {
			display, _ = colorprofile.Display(hwnd)
			v.cx.Post(func() { e.display, e.displayRead = display, true })
		}
		return display, true
	}
}

var hiddenStyle = core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Width: core.Pt(1), Height: core.Pt(1),
	Opacity: core.Alpha(0), PointerEvents: core.PointerEventsNone}
