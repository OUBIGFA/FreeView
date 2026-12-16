package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/OUBIGFA/FreeView/internal/settings"
)

func TestUIFontStackAndUserPriority(t *testing.T) {
	if got := uiFontFamily(""); got != defaultUIFontFamily {
		t.Fatalf("default font family = %q, want %q", got, defaultUIFontFamily)
	}
	if got := uiFontFamily("  Segoe UI  "); got != "Segoe UI, "+defaultUIFontFamily {
		t.Fatalf("user font family = %q, want user font first", got)
	}
	theme := lightboxTheme()
	if theme.Sans != defaultUIFontFamily {
		t.Fatalf("theme.Sans = %q, want %q", theme.Sans, defaultUIFontFamily)
	}
}

func TestAtRestOverlaysHaveNoOpacityOrTransformAndSolidBackground(t *testing.T) {
	rest := overlayMotionStyle(1.0, true)
	if rest.Opacity != (core.Opacity{}) || rest.Transform != (core.Transform{}) || rest.PointerEvents != 0 {
		t.Fatalf("at-rest overlayMotionStyle = %+v, want zero opacity/transform/pointer-events", rest)
	}
	fading := overlayMotionStyle(0.5, false)
	if fading.Opacity != core.Alpha(0.5) || fading.Transform.TranslateY <= 0 || fading.PointerEvents != core.PointerEventsNone {
		t.Fatalf("fading overlayMotionStyle = %+v, want partial opacity, translate and pointer-events none", fading)
	}
	ov := overlayStyle()
	if _, _, _, alpha := ov.Background.Components(); alpha != 1 {
		t.Fatalf("overlayStyle background alpha = %v, want 1 (solid opaque)", alpha)
	}
}

func TestViewerAndPreferencesInheritUIFontAndHonorUserOverride(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	var v *viewer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newViewer(cx)
		return v.render(cx)
	}, nsgotest.Size(1040, 700))
	title := app.Find("text:FreeView")
	if title.TextStyle.Font.Family != defaultUIFontFamily {
		t.Fatalf("empty title Font.Family = %q, want %q", title.TextStyle.Font.Family, defaultUIFontFamily)
	}
	app.Post(func() { v.update(func(c *settings.Config) { c.UIFont = "Consolas" }) })
	app.Settle()
	title = app.Find("text:FreeView")
	if want := "Consolas, " + defaultUIFontFamily; title.TextStyle.Font.Family != want {
		t.Fatalf("updated title Font.Family = %q, want %q", title.TextStyle.Font.Family, want)
	}

	t.Setenv("APPDATA", t.TempDir())
	prefsApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v2 := newViewer(cx)
		return preferences{v: v2}.Render(cx)
	}, nsgotest.Size(1040, 700))
	var firstText *nsgotest.View
	var walk func(*nsgotest.View)
	walk = func(n *nsgotest.View) {
		if firstText != nil || n == nil {
			return
		}
		if n.Kind == nsgotest.KindText && n.Text != "" {
			firstText = n
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(prefsApp.Find("id:settings-sidebar"))
	if firstText == nil || firstText.TextStyle.Font.Family != defaultUIFontFamily {
		t.Fatalf("preferences text Font.Family = %v, want %q", firstText, defaultUIFontFamily)
	}
}
