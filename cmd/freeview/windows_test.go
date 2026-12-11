package main

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/OUBIGFA/FreeView/internal/update"
)

// Read the real platform batches: nsgotest.Alerts combines all windows and
// cannot tell whether an alert is hidden on the viewer behind preferences.
func TestUpdateAlertsFollowPreferencesWindow(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	previous := updateApp
	updateApp = func() core.AppInfo { return core.AppInfo{Development: true} }
	t.Cleanup(func() { updateApp = previous })
	posts := make(chan func(), 128)
	root := core.NewRoot(core.RootOptions{Windows: &core.WindowOptions{}, Post: func(fn func()) { posts <- fn }})
	t.Cleanup(root.Dispose)
	tree := core.NewTree(root, core.ApproxTextEngine{})
	var v *viewer
	tree.Mount(func(cx *core.Scope) core.Node {
		desktop.SetMainWindow(cx, desktop.OpenWindow(cx, desktop.WindowOptions{Width: 800, Height: 600}, func(cx *core.Scope) core.Node {
			v = newViewer(cx)
			return core.View{}
		}))
		return core.View{}
	})
	// Every batch goes to its tree's native window. Inspect that routing,
	// rather than the scope pointer chosen by the implementation.
	alerts := func() []uint32 {
		for len(posts) > 0 {
			(<-posts)()
		}
		tree.Commit()
		var windows []uint32
		for _, surface := range tree.Surfaces() {
			if batch := surface.Commit(); batch != nil {
				for _, item := range batch.Items {
					// nsgo v0.6.0 reads the alert payload through a method.
					if item.Alert() != nil {
						windows = append(windows, surface.ID())
					}
				}
			}
		}
		return windows
	}
	alerts()
	main := tree.Surfaces()[0]
	openPreferences(v)
	alerts()
	prefs := tree.Surfaces()[1]
	checkReplies := func(want uint32) {
		t.Helper()
		for _, reply := range []struct {
			name string
			show func()
		}{
			{"development", func() { v.checkUpdates(true) }},
			{"failed", func() { v.updateFailed(errors.New("download failed")) }},
			{"available", func() { v.offerUpdate(update.Release{Version: "99.0.0"}) }},
		} {
			v.cx.Run(reply.show)
			if got := alerts(); len(got) != 1 || got[0] != want {
				t.Fatalf("%s reply went to windows %v, want %d", reply.name, got, want)
			}
		}
	}
	checkReplies(prefs.ID())
	// Closing settings while a request is pending must not lose its reply.
	prefs.Window().Close()
	alerts()
	checkReplies(main.ID())
	openPreferences(v)
	alerts()
	reopened := tree.Surfaces()[2]
	checkReplies(reopened.ID())
}
