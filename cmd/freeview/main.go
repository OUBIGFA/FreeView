// Command freeview is FreeView, a lightweight image viewer for Windows. It
// follows qView's simple, chrome-free viewing and adds Honeyview's
// customization: every mouse gesture and keyboard shortcut can run any
// action, and archives open like folders.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	_ "github.com/OUBIGFA/FreeView/cmd/freeview/locales"
	"github.com/OUBIGFA/FreeView/internal/catalog"
	"github.com/OUBIGFA/FreeView/internal/designpreview"
	"github.com/OUBIGFA/FreeView/internal/settings"
	"github.com/OUBIGFA/FreeView/internal/winmouse"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--remove-design-shell" {
		if err := designpreview.RemoveShell(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == designpreview.WorkerArg {
		if err := designpreview.Worker(os.Args[2:], os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	// Capture the launching app before image loading delays the window.
	winmouse.RequestActivation()
	// Collect at half the default heap growth: decoding a photo makes
	// garbage several times its pixels, and at the default the heap grew
	// about 100 MB further while browsing 24 MP JPEGs, at no measurable
	// saving of CPU time.
	debug.SetGCPercent(50)
	frames = loadFrames()
	// The viewer reports a configuration it cannot read once it shows;
	// until then the defaults decide.
	if path, err := settings.Path(); err == nil {
		startCfg, _ = settings.Load(path)
	}
	// nsgo hands the regular files named on the command line to
	// OnOpenFiles, as the system's Open With does.
	for _, arg := range os.Args[1:] {
		if fi, err := os.Stat(arg); err == nil && fi.Mode().IsRegular() {
			launching = true
			if path, err := filepath.Abs(arg); err == nil && catalog.IsImage(path) &&
				!(startCfg.DesignPreviews && designpreview.Supports(path)) {
				w, h := float64(startWidth), float64(startHeight)
				if f, ok := frames.frame("main"); ok && startCfg.RememberWindow {
					w, h = float64(f.Width), float64(f.Height)
				}
				firstPicture = prepareLaunch(path, startCfg, w, h)
			}
			break
		}
	}
	opts := []nsgo.Option{nsgo.WindowSize(startWidth, startHeight)}
	if fontPaths := bundledFontPaths(); len(fontPaths) > 0 {
		opts = append(opts, nsgo.Fonts(fontPaths...))
	}
	// A key no other run shares gives this run its own single-instance
	// lock: later launches neither reach this window nor hand theirs here.
	if startCfg.MultipleWindows {
		opts = append(opts, nsgo.InstanceKey(strconv.Itoa(os.Getpid())))
	}
	nsgo.Run(App, opts...)
	applyStagedUpdateOnExit()
}

// startCfg is the configuration as FreeView starts, which decides the
// single-instance lock and the main window's frame.
var startCfg = settings.Default()

const startWidth, startHeight = 1100, 760

var firstPicture *launchPicture

// App runs FreeView as a desktop app, which may open windows besides the
// main one (the preferences); closing the main window quits. The main
// window opens hidden and shows once ready (viewer.reveal): shown at
// once, it would first show its title bar and no image.
func App(app *core.Scope) {
	ensureEmbeddedFonts(app)
	app.SetTheme(lightboxTheme())
	desktop.SetShutdownMode(app, desktop.ShutdownOnMainWindowClose)
	opts := desktop.WindowOptions{
		Hidden:      true,
		TitleBar:    pick(startCfg.ShowTitleBar, desktop.TitleBarDefault, desktop.TitleBarHidden),
		Maximized:   startCfg.OpenMaximized || startCfg.RememberWindow && frames.maximized("main"),
		Constraints: core.WindowConstraints{MinWidth: 320, MinHeight: 240},
	}
	if f, ok := frames.frame("main"); ok && startCfg.RememberWindow {
		opts.Frame = f
	}
	desktop.SetMainWindow(app, desktop.OpenWindow(app, opts, Root))
}

// Root is the main window: the viewer, which owns all state.
func Root(cx *core.Scope) core.Node {
	desktop.SetMenuBar(cx, desktop.MenuBarAutoHide)
	v := newViewer(cx)
	if firstPicture != nil {
		v.launch, firstPicture = firstPicture, nil
		v.rasterSlots = v.launch.slots
	}
	// Read the live preference after the first image; a startup snapshot
	// would ignore a switch turned off while this timer was waiting.
	timer := time.AfterFunc(10*time.Second, func() { cx.Post(v.checkDaily) })
	cx.Cleanup(func() { timer.Stop() })
	return v.render(cx)
}
