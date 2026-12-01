package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/OUBIGFA/FreeView/internal/anim"
	"github.com/OUBIGFA/FreeView/internal/catalog"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

func TestAnimationsReuseFramesWithoutNativeHiddenPlayback(t *testing.T) {
	for _, ext := range []string{"gif", "apng", "webp"} {
		t.Run(ext, func(t *testing.T) {
			dir := folder(t, map[string][2]int{"b.png": {40, 30}})
			path := filepath.Join(dir, "a."+ext)
			if err := os.WriteFile(path, animationBytes(t, ext), 0600); err != nil {
				t.Fatal(err)
			}
			app, v := inspectViewer(t)
			app.DropFiles("id:viewport", fileURI(path))
			app.WaitUntil(time.Second, func() bool { return v.extras.frames != nil })
			var frames *anim.Animation
			app.Post(func() {
				frames = v.extras.frames
				if len(v.slots[v.front.Get()].Get().Data) > 0 {
					t.Error("a second native player was started")
				}
				v.show(1)
			})
			app.Settle()
			app.WaitUntil(time.Second, func() bool { return v.img.Get().item.Name == "b.png" })
			app.Post(func() {
				v.show(0)
				if v.extras.frames != frames || v.extras.player == nil {
					t.Error("cached animation was decoded again")
				}
			})
			app.Settle()
		})
	}
}

// Three solid 8x8 frames (red, blue, green), 10 seconds per frame, made
// with Pillow for these tests. Keeping tiny serialized files here tests
// independent encoders without requiring image tools at test time.
var controlAnimations = map[string]string{
	"gif":  "R0lGODlhCAAIAIEAAP8AAAAAAAAAAAAAACH/C05FVFNDQVBFMi4wAwEAAAAh+QQA6AMAACwAAAAACAAIAAAIDwABCBxIsKDBgwgTKkwYEAAh+QQB6AMBACwAAAAACAAIAIEAAP8AAAAAAAAAAAAIDwABCBxIsKDBgwgTKkwYEAAh+QQB6AMBACwAAAAACAAIAIEAgAAAAAAAAAAAAAAIDwABCBxIsKDBgwgTKkwYEAA7",
	"apng": "iVBORw0KGgoAAAANSUhEUgAAAAgAAAAICAIAAABLbSncAAAACGFjVEwAAAADAAAAAM7tusAAAAAaZmNUTAAAAAAAAAAIAAAACAAAAAAAAAAAAAoAAQAAictkkgAAABJJREFUeJxj/M+AHTDhEB+kEgDNQQEP6EHibwAAABpmY1RMAAAAAQAAAAgAAAAIAAAAAAAAAAAACgABAAASuI5GAAAAGGZkQVQAAAACeJxjZGD4z4ANMGEVHbQSAMtDAQ+LnnysAAAAGmZjVEwAAAADAAAACAAAAAgAAAAAAAAAAAAKAAEAAP8uXa8AAAAXZmRBVAAAAAR4nGNkaGDACpiwCw9WCQBqCACQFDnvQwAAAABJRU5ErkJggg==",
	"webp": "UklGRrQAAABXRUJQVlA4WAoAAAACAAAABwAABwAAQU5JTQYAAAAAAAAAAABBTk1GKAAAAAAAAAAAAAcAAAcAABAnAAJWUDhMDwAAAC8HwAEABxD9j/4HIqL/AQBBTk1GKAAAAAAAAAAAAAcAAAcAABAnAABWUDhMDwAAAC8HwAEABxDR//4HIqL/AQBBTk1GKAAAAAAAAAAAAAcAAAcAABAnAABWUDhMDwAAAC8HwAEAB1DAiP4HIqL/AQA=",
}

func animationBytes(t *testing.T, ext string) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(controlAnimations[ext])
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestAnimationControlsForEveryAdvertisedFormat(t *testing.T) {
	for _, ext := range []string{"gif", "apng", "webp"} {
		t.Run(ext, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "control."+ext)
			if err := os.WriteFile(path, animationBytes(t, ext), 0o600); err != nil {
				t.Fatal(err)
			}
			app, v := inspectViewer(t)
			app.Post(func() { v.update(func(c *settings.Config) { c.ShowInfo = true }) })
			app.DropFiles("id:viewport", fileURI(path))
			waitInfo(t, app, "control."+ext)
			app.Key("k")
			waitMessage(t, app, "Animation paused")
			app.Key("l")
			waitMessage(t, app, "Frame 2 of 3")
			app.Post(func() {
				p := v.slots[v.front.Get()].Get().Pixels
				if p == nil || p.RGBAAt(4, 4).B < 250 {
					t.Error("step did not display the blue second frame")
				}
			})
			app.Key("]")
			waitMessage(t, app, "Animation speed × 1.5")
			app.Post(func() {
				if !v.extras.paused || v.extras.player.Frame() != 1 {
					t.Error("changing speed reset a paused frame")
				}
			})
			app.Key("j")
			waitMessage(t, app, "Frame 1 of 3")
			app.Key("k")
			waitMessage(t, app, "Animation playing")
		})
	}
}

func TestDamagedAPNGReportsAnimationFailure(t *testing.T) {
	data := animationBytes(t, "apng")
	// The default PNG remains valid; corrupt the first animation-only zlib stream.
	p := bytes.Index(data, []byte("fdAT"))
	data[p+8] = 0
	path := filepath.Join(t.TempDir(), "damaged.apng")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	app := start(t)
	app.DropFiles("id:viewport", fileURI(path))
	app.WaitUntil(time.Second, func() bool {
		loadImages(app)
		return app.Exists("id:message") && strings.Contains(app.Find("id:message").Text, "Decoding failed")
	})
}

func TestAnimatedWebPHasAThumbnailInsideAnArchive(t *testing.T) {
	var archive bytes.Buffer
	z := zip.NewWriter(&archive)
	w, err := z.Create("animation.webp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(animationBytes(t, "webp")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "animation.zip")
	if err := os.WriteFile(path, archive.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	cat, _, err := catalog.Open(context.Background(), path, catalog.Order{})
	if err != nil {
		t.Fatal(err)
	}
	thumb, err := makeThumb(cat, cat.Items[0])
	if err != nil {
		t.Fatal(err)
	}
	if thumb.RGBAAt(4, 4).R < 250 {
		t.Fatal("thumbnail did not show the red first frame")
	}
}
