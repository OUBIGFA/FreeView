package scene3d

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// F3DClient is the interactive session contract implemented by F3DSession and
// replaceable in UI tests when the native F3D runtime is not installed.
type F3DClient interface {
	Load(ctx context.Context, filePath string, data []byte, width, height int, opts *F3DOptions) (F3DFrame, error)
	Render(ctx context.Context, req F3DRenderRequest) (F3DFrame, error)
	Close() error
}

// F3DSession manages a persistent, crash-isolated --f3d-worker subprocess.
// All calls are serialized so one worker handles load, camera orbit/pan/zoom,
// options, hierarchy visibility, and animation frames in order.
type F3DSession struct {
	mu       sync.Mutex
	exePath  string
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stdout   io.ReadCloser
	tempFile string
}

// NewF3DSession creates a lazy F3D session that spawns the worker on first Load.
// When exePath is empty, os.Executable() is used.
func NewF3DSession(exePath string) *F3DSession {
	return &F3DSession{exePath: exePath}
}

func (s *F3DSession) ensureStarted() error {
	if s.cmd != nil {
		return nil
	}
	if !F3DAvailable() {
		return ErrF3DMissing
	}
	exe := s.exePath
	if exe == "" {
		var err error
		exe, err = os.Executable()
		if err != nil {
			return err
		}
	}
	cmd := exec.Command(exe, F3DWorkerArg)
	hideF3DWorker(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return err
	}
	s.cmd = cmd
	s.stdin = stdin
	s.stdout = stdout
	return nil
}

// Load loads a 3D file into the worker and returns its initial rendered frame
// and scene metadata. When data is non-empty (e.g. an entry inside an archive),
// it is staged in a temporary file with the original extension until the next
// Load or Close.
func (s *F3DSession) Load(ctx context.Context, filePath string, data []byte, width, height int, opts *F3DOptions) (F3DFrame, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.removeTempFile()
	loadPath := filePath
	if len(data) > 0 {
		ext := filepath.Ext(filePath)
		if ext == "" {
			ext = ".glb"
		}
		tmp, err := os.CreateTemp("", "freeview-f3d-*"+ext)
		if err != nil {
			return F3DFrame{}, err
		}
		_, wErr := tmp.Write(data)
		cErr := tmp.Close()
		if wErr != nil || cErr != nil {
			_ = os.Remove(tmp.Name())
			if wErr != nil {
				return F3DFrame{}, wErr
			}
			return F3DFrame{}, cErr
		}
		s.tempFile = tmp.Name()
		loadPath = tmp.Name()
	}
	req := F3DRenderRequest{
		Cmd:      "load",
		FilePath: loadPath,
		Width:    width,
		Height:   height,
		Options:  opts,
	}
	return s.roundTripLocked(ctx, req)
}

// Render updates camera, options, node visibility, or animation time and
// returns the newly rendered frame.
func (s *F3DSession) Render(ctx context.Context, req F3DRenderRequest) (F3DFrame, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	req.Cmd = "render"
	return s.roundTripLocked(ctx, req)
}

// Close shuts down the worker subprocess and removes any staged archive file.
func (s *F3DSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removeTempFile()
	return s.shutdownLocked()
}

func (s *F3DSession) roundTripLocked(ctx context.Context, req F3DRenderRequest) (F3DFrame, error) {
	if err := ctx.Err(); err != nil {
		return F3DFrame{}, err
	}
	if err := s.ensureStarted(); err != nil {
		return F3DFrame{}, err
	}

	done := make(chan struct{})
	var canceled bool
	go func() {
		select {
		case <-ctx.Done():
			canceled = true
			if s.cmd != nil && s.cmd.Process != nil {
				_ = s.cmd.Process.Kill()
			}
		case <-done:
		}
	}()

	err := writeF3DRequest(s.stdin, req)
	var resp F3DRenderResponse
	var img *image.RGBA
	if err == nil {
		resp, img, err = readF3DResponse(s.stdout)
	}
	close(done)

	if err != nil {
		_ = s.killLocked()
		if canceled || ctx.Err() != nil {
			return F3DFrame{}, ctx.Err()
		}
		return F3DFrame{}, fmt.Errorf("F3D worker failed: %w", err)
	}
	if !resp.OK {
		msg := strings.TrimSpace(resp.Error)
		if msg == "" {
			msg = "F3D failed to render scene"
		}
		return F3DFrame{}, errors.New(msg)
	}
	return F3DFrame{Image: img, Summary: resp.Summary}, nil
}

func (s *F3DSession) shutdownLocked() error {
	if s.cmd == nil {
		return nil
	}
	_ = writeF3DRequest(s.stdin, F3DRenderRequest{Cmd: "quit"})
	_ = s.stdin.Close()
	_ = s.stdout.Close()
	waitCh := make(chan error, 1)
	cmd := s.cmd
	go func() { waitCh <- cmd.Wait() }()
	select {
	case <-waitCh:
	case <-time.After(1500 * time.Millisecond):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-waitCh
	}
	s.cmd = nil
	s.stdin = nil
	s.stdout = nil
	return nil
}

func (s *F3DSession) killLocked() error {
	if s.cmd == nil {
		return nil
	}
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	_ = s.stdin.Close()
	_ = s.stdout.Close()
	_ = s.cmd.Wait()
	s.cmd = nil
	s.stdin = nil
	s.stdout = nil
	return nil
}

func (s *F3DSession) removeTempFile() {
	if s.tempFile != "" {
		_ = os.Remove(s.tempFile)
		s.tempFile = ""
	}
}

// Shared thumbnail session isolated from the interactive viewport session so
// filmstrip generation never clears the active model being orbited.
var (
	f3dThumbMu      sync.Mutex
	f3dThumbSession *F3DSession
	f3dThumbTimer   *time.Timer
)

// RenderF3DThumbnail renders a square thumbnail for an F3D 3D file using a
// dedicated idle-reclaimed worker session.
func RenderF3DThumbnail(ctx context.Context, filePath string, data []byte, size int) (*image.RGBA, error) {
	if size < 64 {
		size = 64
	}
	if size > 512 {
		size = 512
	}
	f3dThumbMu.Lock()
	if f3dThumbSession == nil {
		f3dThumbSession = NewF3DSession("")
	}
	sess := f3dThumbSession
	if f3dThumbTimer != nil {
		f3dThumbTimer.Stop()
	}
	f3dThumbTimer = time.AfterFunc(20*time.Second, func() {
		f3dThumbMu.Lock()
		s := f3dThumbSession
		f3dThumbSession = nil
		f3dThumbMu.Unlock()
		if s != nil {
			_ = s.Close()
		}
	})
	f3dThumbMu.Unlock()

	opts := DefaultF3DOptions(filePath)
	opts.Grid = false
	opts.Axis = false
	frame, err := sess.Load(ctx, filePath, data, size, size, &opts)
	if err != nil {
		return nil, err
	}
	if frame.Image == nil {
		return nil, ErrNoPreview
	}
	return frame.Image, nil
}
