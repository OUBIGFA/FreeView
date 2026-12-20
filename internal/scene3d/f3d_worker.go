package scene3d

import (
	"bufio"
	"errors"
	"io"
	"runtime"
)

type f3dBackend interface {
	Load(filePath string, width, height int, opts *F3DOptions) (*F3DSceneSummary, []byte, int, int, error)
	Render(req F3DRenderRequest) (*F3DSceneSummary, []byte, int, int, error)
	Close()
}

// serveF3DWorker runs the request loop on a locked OS thread so WGL OpenGL
// contexts stay bound to one thread for the entire worker lifetime.
func serveF3DWorker(in io.Reader, out io.Writer) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	engine, err := newNativeF3DEngine()
	if err != nil {
		return err
	}
	defer engine.Close()

	reader := bufio.NewReaderSize(in, 64<<10)
	writer := bufio.NewWriterSize(out, 256<<10)

	for {
		req, err := readF3DRequest(reader)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			}
			return err
		}
		switch req.Cmd {
		case "quit":
			_ = writeF3DResponse(writer, F3DRenderResponse{OK: true}, nil)
			_ = writer.Flush()
			return nil
		case "load":
			summary, pix, w, h, loadErr := engine.Load(req.FilePath, req.Width, req.Height, req.Options)
			if loadErr != nil {
				if err := writeF3DResponse(writer, F3DRenderResponse{OK: false, Error: loadErr.Error()}, nil); err != nil {
					return err
				}
			} else {
				if err := writeF3DResponse(writer, F3DRenderResponse{OK: true, Summary: summary, Width: w, Height: h}, pix); err != nil {
					return err
				}
			}
			if err := writer.Flush(); err != nil {
				return err
			}
		case "render":
			summary, pix, w, h, renderErr := engine.Render(req)
			if renderErr != nil {
				if err := writeF3DResponse(writer, F3DRenderResponse{OK: false, Error: renderErr.Error()}, nil); err != nil {
					return err
				}
			} else {
				if err := writeF3DResponse(writer, F3DRenderResponse{OK: true, Summary: summary, Width: w, Height: h}, pix); err != nil {
					return err
				}
			}
			if err := writer.Flush(); err != nil {
				return err
			}
		default:
			if err := writeF3DResponse(writer, F3DRenderResponse{OK: false, Error: "unknown command: " + req.Cmd}, nil); err != nil {
				return err
			}
			if err := writer.Flush(); err != nil {
				return err
			}
		}
	}
}
