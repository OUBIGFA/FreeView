//go:build !windows

package scene3d

import "errors"

type nativeF3DEngine struct{}

func newNativeF3DEngine() (*nativeF3DEngine, error) {
	return nil, errors.New("F3D worker is only supported on Windows")
}

func (e *nativeF3DEngine) Close() {}

func (e *nativeF3DEngine) Load(string, int, int, *F3DOptions) (*F3DSceneSummary, []byte, int, int, error) {
	return nil, nil, 0, 0, errors.New("F3D worker is only supported on Windows")
}

func (e *nativeF3DEngine) Render(F3DRenderRequest) (*F3DSceneSummary, []byte, int, int, error) {
	return nil, nil, 0, 0, errors.New("F3D worker is only supported on Windows")
}
