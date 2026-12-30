//go:build windows

package designpreview

import (
	"context"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// Sparse holes stand in for opaque metadata and layers. Exercise a real
// file-backed IStream, including offsets beyond 32 bits, without writing GiBs.
func TestPackagedLargePhotoshopThumbnails(t *testing.T) {
	exe := os.Getenv("FREEVIEW_DESIGN_EXE")
	if exe == "" {
		t.Skip("requires a packaged worker and the bundled Explorer DLL")
	}
	for _, tc := range []struct {
		name     string
		version  uint16
		resource uint16
		layers   uint64
	}{
		{"embedded.PSB", 2, 1036, 3 << 30},
		{"legacy.psb", 2, 1033, 3 << 30},
		{"composite.psb", 2, 0, 5 << 30},
		{"embedded.psd", 1, 1036, 32 << 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := fixturePSD(t, tc.version, tc.resource != 0)
			path := filepath.Join(t.TempDir(), tc.name)
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			var returned uint32
			if err := windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &returned, nil); err != nil {
				t.Fatal(err)
			}
			put := func(b []byte) {
				t.Helper()
				if _, err := f.Write(b); err != nil {
					t.Fatal(err)
				}
			}
			skip := func(n int64) {
				t.Helper()
				if _, err := f.Seek(n, io.SeekCurrent); err != nil {
					t.Fatal(err)
				}
			}
			end := 34 + int(binary.BigEndian.Uint32(data[30:]))
			if tc.resource != 0 {
				// A named 8BIM resource with odd data length and a padding byte
				// precedes the thumbnail. Its contents should never be read.
				const payload = 64<<20 + 1
				binary.BigEndian.PutUint32(data[30:], uint32(end-34+14+payload+1))
				binary.BigEndian.PutUint16(data[38:], tc.resource)
				put(data[:34])
				put([]byte("8BIM\x04\x24\x02ab\x00"))
				put(binary.BigEndian.AppendUint32(nil, payload))
				skip(payload + 1)
				put(data[34:end])
			} else {
				put(data[:end])
			}
			if tc.version == 2 {
				put(binary.BigEndian.AppendUint64(nil, tc.layers))
				end += 8
			} else {
				put(binary.BigEndian.AppendUint32(nil, uint32(tc.layers)))
				end += 4
			}
			skip(int64(tc.layers))
			put(data[end:])
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			img, err := runWorker(context.Background(), exe, nil, 128, path)
			if err != nil {
				t.Fatal(err)
			}
			p := img.RGBAAt(64, 64)
			if tc.resource == 1033 {
				p.R, p.B = p.B, p.R // upstream swaps BGR only for the old resource
			}
			if p.R < 220 || p.G > 40 || p.B > 40 || p.A < 240 || img.RGBAAt(0, 0).A != 0 {
				t.Fatalf("incorrect preview or transparent margins: %v", p)
			}
			// An oversized resource or overflowing layer length must not be
			// interpreted as a request to allocate or read the entire file.
			offset, length := int64(34), 8
			if tc.resource != 0 {
				offset, length = 44, 4
			}
			bad, err := os.OpenFile(path, os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			_, err = bad.WriteAt(binary.BigEndian.AppendUint64(nil, ^uint64(0))[:length], offset)
			bad.Close()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := runWorker(context.Background(), exe, nil, 128, path); err == nil {
				t.Fatal("accepted an out-of-bounds section")
			}
		})
	}
}
