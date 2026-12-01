package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/image/tiff"

	"github.com/OUBIGFA/FreeView/internal/colorprofile"
	"github.com/OUBIGFA/FreeView/internal/settings"
)

// taggedTIFF makes a real TIFF with a synthetic P3 ICC profile, without binary assets.
func taggedTIFF(t *testing.T) []byte {
	t.Helper()
	profile := synthProfile("FreeView audit P3", [3][3]float64{{0.5151, 0.2412, -0.0011}, {0.2920, 0.6922, 0.0419}, {0.1571, 0.0666, 0.7841}}, 2.2)
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for y := range 30 {
		for x := range 40 {
			img.SetRGBA(x, y, color.RGBA{180, 90, 90, 255})
		}
	}
	var b bytes.Buffer
	if err := tiff.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	le := binary.LittleEndian
	old := int(le.Uint32(data[4:]))
	n := int(le.Uint16(data[old:]))
	offset := len(data)
	data = append(data, profile...)
	// Copy the IFD to the end so all existing pixel offsets stay valid.
	ifd := len(data)
	data = le.AppendUint16(data, uint16(n+1))
	data = append(data, data[old+2:old+2+n*12]...)
	data = le.AppendUint16(data, 34675)
	data = le.AppendUint16(data, 7)
	data = le.AppendUint32(data, uint32(len(profile)))
	data = le.AppendUint32(data, uint32(offset))
	data = le.AppendUint32(data, 0)
	le.PutUint32(data[4:], uint32(ifd))
	return data
}

func TestTIFFColorManagementReachesPreparedDisplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wide-gamut.tiff")
	data := taggedTIFF(t)
	converted, err := colorprofile.Convert(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("fixture: needsTransform=%v converted=%v", needsTransform(data), converted.At(10, 10))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	app, v := inspectViewer(t)
	app.Post(func() { v.update(func(c *settings.Config) { c.ShowInfo = true; c.SmoothZoom = false }) })
	app.DropFiles("id:viewport", fileURI(path))
	waitInfo(t, app, "wide-gamut.tiff")
	app.WaitUntil(2*time.Second, func() bool { p := v.slots[v.front.Get()].Get().Pixels; return p != nil && p.RGBAAt(10, 10).R > 190 })
	app.Post(func() {
		p := v.slots[v.front.Get()].Get().Pixels
		if p == nil || p.RGBAAt(10, 10).R <= 190 {
			t.Error("TIFF stayed unconverted")
		}
		v.update(func(c *settings.Config) { c.SmoothZoom = true })
		v.zoomTo(0.5, v.center())
	})
	app.WaitUntil(2*time.Second, func() bool {
		p := v.slots[v.front.Get()].Get().Pixels
		return p != nil && p.Rect.Dx() == 20 && p.Rect.Dy() == 15
	})
	app.Post(func() {
		p := v.slots[v.front.Get()].Get().Pixels
		if p == nil || p.RGBAAt(5, 5).R <= 190 {
			t.Errorf("smooth layer lost TIFF color conversion")
		}
		v.update(func(c *settings.Config) { c.ColorManagement = false; c.SmoothZoom = false })

	})
	app.Settle()
	app.WaitUntil(2*time.Second, func() bool {
		p := v.slots[v.front.Get()].Get().Pixels
		return p != nil && p.Rect.Dx() == 40 && p.RGBAAt(10, 10).R == 180
	})
}

// s15 encodes v as an ICC s15Fixed16Number.
func s15(v float64) uint32 {
	if v < 0 {
		return uint32(int32(v*65536 - 0.5))
	}
	return uint32(int32(v*65536 + 0.5))
}

// synthProfile builds a minimal valid ICC v2 display profile: header,
// desc, cprt, wtpt, rXYZ/gXYZ/bXYZ and a pure gamma for every channel.
func synthProfile(desc string, colorants [3][3]float64, gamma float64) []byte {
	be := binary.BigEndian
	xyz := func(v [3]float64) []byte {
		b := []byte("XYZ \x00\x00\x00\x00")
		for _, c := range v {
			b = be.AppendUint32(b, s15(c))
		}
		return b
	}
	textDesc := be.AppendUint32([]byte("desc\x00\x00\x00\x00"), uint32(len(desc)+1))
	textDesc = append(textDesc, desc...)
	textDesc = append(textDesc, 0)
	textDesc = append(textDesc, make([]byte, 4+4+2+1+67)...) // empty Unicode and ScriptCode parts
	curv := be.AppendUint16([]byte("curv\x00\x00\x00\x00\x00\x00\x00\x01"), uint16(gamma*256+0.5))
	tags := []struct {
		sig  string
		data []byte
	}{
		{"desc", textDesc},
		{"cprt", []byte("text\x00\x00\x00\x00No copyright\x00")},
		{"wtpt", xyz([3]float64{0.9642, 1, 0.8249})},
		{"rXYZ", xyz(colorants[0])},
		{"gXYZ", xyz(colorants[1])},
		{"bXYZ", xyz(colorants[2])},
		{"rTRC", curv},
		{"gTRC", curv},
		{"bTRC", curv},
	}
	header := make([]byte, 128)
	be.PutUint32(header[8:], 0x02100000)
	copy(header[12:], "mntrRGB XYZ ")
	be.PutUint16(header[24:], 2026)
	be.PutUint16(header[26:], 1)
	be.PutUint16(header[28:], 1)
	copy(header[36:], "acsp")
	be.PutUint32(header[68:], s15(0.9642))
	be.PutUint32(header[72:], s15(1))
	be.PutUint32(header[76:], s15(0.8249))
	table := be.AppendUint32(nil, uint32(len(tags)))
	var body []byte
	off := 128 + 4 + 12*len(tags)
	for _, t := range tags {
		table = append(table, t.sig...)
		table = be.AppendUint32(table, uint32(off+len(body)))
		table = be.AppendUint32(table, uint32(len(t.data)))
		body = append(body, t.data...)
		for len(body)%4 != 0 {
			body = append(body, 0)
		}
	}
	out := append(append(header, table...), body...)
	be.PutUint32(out, uint32(len(out)))
	return out
}
