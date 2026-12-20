package scene3d

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
)

// F3DWorkerArg launches FreeView in headless F3D rendering worker mode.
const F3DWorkerArg = "--f3d-worker"

// ErrF3DMissing indicates the bundled F3D runtime DLLs could not be found.
var ErrF3DMissing = errors.New("the bundled F3D 3D engine is missing or damaged")

const maxF3DFrameBytes = 128 << 20 // 128 MiB guard per rendered RGBA frame

// F3DOptions configures how F3D renders the active 3D scene.
type F3DOptions struct {
	ShowEdges        bool       `json:"showEdges"`
	Grid             bool       `json:"grid"`
	Axis             bool       `json:"axis"`
	AmbientOcclusion bool       `json:"ambientOcclusion"`
	ToneMapping      bool       `json:"toneMapping"`
	Unlit            bool       `json:"unlit"`
	Orthographic     bool       `json:"orthographic"`
	BackfaceHidden   bool       `json:"backfaceHidden"`
	HDRIAmbient      bool       `json:"hdriAmbient"`
	AntiAliasing     string     `json:"antiAliasing"`
	Blending         string     `json:"blending"`
	UpDirection      string     `json:"upDirection"`
	ColoringMode     string     `json:"coloringMode,omitempty"`
	ColoringField    string     `json:"coloringField,omitempty"`
	ColoringArray    string     `json:"coloringArray,omitempty"`
	PointSprites     string     `json:"pointSprites,omitempty"`
	PointSpritesSize float64    `json:"pointSpritesSize,omitempty"`
	PointSpritesAbs  bool       `json:"pointSpritesAbs,omitempty"`
	PointSize        float64    `json:"pointSize,omitempty"`
	Volume           bool       `json:"volume,omitempty"`
	VolumeInverse    bool       `json:"volumeInverse,omitempty"`
	LightIntensity   float64    `json:"lightIntensity,omitempty"`
	Background       [3]float64 `json:"background"`
}

// F3DNode describes one node in the F3D scene hierarchy tree.
type F3DNode struct {
	ID          int    `json:"id"`
	ParentID    int    `json:"parentId"`
	Level       int    `json:"level"`
	Label       string `json:"label"`
	Visible     bool   `json:"visible"`
	HasChildren bool   `json:"hasChildren"`
}

// F3DSceneSummary reports scene counts, hierarchy, and animations from F3D.
type F3DSceneSummary struct {
	Version    string     `json:"version"`
	Backend    string     `json:"backend"`
	Actors     int        `json:"actors"`
	Points     int64      `json:"points"`
	Cells      int64      `json:"cells"`
	Nodes      []F3DNode  `json:"nodes,omitempty"`
	Animations []string   `json:"animations,omitempty"`
	AnimRange  [2]float64 `json:"animRange"`
}

// F3DCameraDelta describes an incremental camera movement or camera reset.
type F3DCameraDelta struct {
	AzimuthDeg   float64 `json:"azimuthDeg,omitempty"`
	ElevationDeg float64 `json:"elevationDeg,omitempty"`
	PanRight     float64 `json:"panRight,omitempty"`
	PanUp        float64 `json:"panUp,omitempty"`
	Dolly        float64 `json:"dolly,omitempty"`
	Reset        bool    `json:"reset,omitempty"`
}

// F3DRenderRequest is one framed command sent to the F3D worker process.
type F3DRenderRequest struct {
	Cmd            string          `json:"cmd"` // "load", "render", "quit"
	FilePath       string          `json:"filePath,omitempty"`
	Width          int             `json:"width,omitempty"`
	Height         int             `json:"height,omitempty"`
	Options        *F3DOptions     `json:"options,omitempty"`
	Camera         *F3DCameraDelta `json:"camera,omitempty"`
	NodeVisibility map[int]bool    `json:"nodeVisibility,omitempty"`
	AnimIndex      *int            `json:"animIndex,omitempty"`
	AnimTime       *float64        `json:"animTime,omitempty"`
}

// F3DRenderResponse is the JSON header of one framed worker reply.
type F3DRenderResponse struct {
	OK      bool             `json:"ok"`
	Error   string           `json:"error,omitempty"`
	Summary *F3DSceneSummary `json:"summary,omitempty"`
	Width   int              `json:"width,omitempty"`
	Height  int              `json:"height,omitempty"`
}

// F3DFrame combines the rendered RGBA frame and optional scene metadata.
type F3DFrame struct {
	Image   *image.RGBA
	Summary *F3DSceneSummary
}

func writeF3DRequest(w io.Writer, req F3DRenderRequest) error {
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	var hdr [4]byte
	binary.LittleEndian.PutUint32(hdr[:], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err = w.Write(payload)
	return err
}

func readF3DRequest(r io.Reader) (F3DRenderRequest, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return F3DRenderRequest{}, err
	}
	size := binary.LittleEndian.Uint32(hdr[:])
	if size == 0 || size > 16<<20 {
		return F3DRenderRequest{}, fmt.Errorf("invalid F3D request size: %d", size)
	}
	buf := make([]byte, size)
	if _, err := io.ReadFull(r, buf); err != nil {
		return F3DRenderRequest{}, err
	}
	var req F3DRenderRequest
	if err := json.Unmarshal(buf, &req); err != nil {
		return F3DRenderRequest{}, err
	}
	return req, nil
}

func writeF3DResponse(w io.Writer, resp F3DRenderResponse, pixels []byte) error {
	payload, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	var hdr [8]byte
	binary.LittleEndian.PutUint32(hdr[0:4], uint32(len(payload)))
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(len(pixels)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if _, err := w.Write(payload); err != nil {
		return err
	}
	if len(pixels) > 0 {
		_, err = w.Write(pixels)
	}
	return err
}

func readF3DResponse(r io.Reader) (F3DRenderResponse, *image.RGBA, error) {
	var hdr [8]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return F3DRenderResponse{}, nil, err
	}
	jsonLen := binary.LittleEndian.Uint32(hdr[0:4])
	pixLen := binary.LittleEndian.Uint32(hdr[4:8])
	if jsonLen == 0 || jsonLen > 16<<20 {
		return F3DRenderResponse{}, nil, fmt.Errorf("invalid F3D response header size: %d", jsonLen)
	}
	if pixLen > maxF3DFrameBytes {
		return F3DRenderResponse{}, nil, fmt.Errorf("F3D frame too large: %d bytes", pixLen)
	}
	metaBuf := make([]byte, jsonLen)
	if _, err := io.ReadFull(r, metaBuf); err != nil {
		return F3DRenderResponse{}, nil, err
	}
	var resp F3DRenderResponse
	if err := json.Unmarshal(metaBuf, &resp); err != nil {
		return F3DRenderResponse{}, nil, err
	}
	if pixLen == 0 {
		return resp, nil, nil
	}
	want := resp.Width * resp.Height * 4
	if resp.Width <= 0 || resp.Height <= 0 || int(pixLen) != want {
		return F3DRenderResponse{}, nil, fmt.Errorf("F3D pixel size mismatch: got %d for %dx%d", pixLen, resp.Width, resp.Height)
	}
	img := image.NewRGBA(image.Rect(0, 0, resp.Width, resp.Height))
	if _, err := io.ReadFull(r, img.Pix); err != nil {
		return F3DRenderResponse{}, nil, err
	}
	return resp, img, nil
}
