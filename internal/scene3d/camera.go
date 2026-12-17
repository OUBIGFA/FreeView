package scene3d

import "math"

// OrbitCamera implements a standard right-handed studio turntable/orbit camera.
type OrbitCamera struct {
	Target   [3]float32
	Yaw      float32 // radians around +Y
	Pitch    float32 // radians from XZ plane, clamped to (-pi/2+0.02, pi/2-0.02)
	Distance float32
	FOVDeg   float32
	Near     float32
	Far      float32
	Radius   float32 // bounding sphere radius of framed subject
}

// FrameBounds resets the camera to frame the given AABB cleanly at 3/4 view.
func (c *OrbitCamera) FrameBounds(minV, maxV [3]float32) {
	cx := (minV[0] + maxV[0]) * 0.5
	cy := (minV[1] + maxV[1]) * 0.5
	cz := (minV[2] + maxV[2]) * 0.5
	dx := maxV[0] - minV[0]
	dy := maxV[1] - minV[1]
	dz := maxV[2] - minV[2]
	radius := float32(math.Sqrt(float64(dx*dx+dy*dy+dz*dz))) * 0.5
	if radius < 1e-4 {
		radius = 1.0
	}
	c.Target = [3]float32{cx, cy, cz}
	c.Radius = radius
	c.FOVDeg = 42
	c.Yaw = 0.62   // ~35 deg
	c.Pitch = 0.34 // ~20 deg
	fovRad := float64(c.FOVDeg) * math.Pi / 180.0
	c.Distance = float32(float64(radius)/math.Sin(fovRad*0.5)) * 1.15
	c.Near = max(radius*0.005, 0.001)
	c.Far = max(radius*100, 100)
}

// ApplyPreset positions the camera to match an embedded scene camera preset.
func (c *OrbitCamera) ApplyPreset(p CameraPreset) {
	c.Target = p.Target
	dx := float64(p.Eye[0] - p.Target[0])
	dy := float64(p.Eye[1] - p.Target[1])
	dz := float64(p.Eye[2] - p.Target[2])
	dist := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if dist < 1e-4 {
		dist = 3.0
	}
	c.Distance = float32(dist)
	c.Yaw = float32(math.Atan2(dx, dz))
	c.Pitch = clampFloat32(float32(math.Asin(clampFloat64(dy/dist, -1, 1))), -1.52, 1.52)
	if p.FOVDeg >= 10 && p.FOVDeg <= 120 {
		c.FOVDeg = p.FOVDeg
	}
}

// Orbit rotates yaw and pitch by screen-space deltas.
func (c *OrbitCamera) Orbit(dx, dy float32) {
	c.Yaw -= dx * 0.008
	c.Pitch = clampFloat32(c.Pitch+dy*0.008, -1.52, 1.52)
}

// Pan translates Target along the camera's right and up axes.
func (c *OrbitCamera) Pan(dx, dy float32) {
	eye := c.Eye()
	fwd := norm3([3]float32{c.Target[0] - eye[0], c.Target[1] - eye[1], c.Target[2] - eye[2]})
	right := norm3(cross3(fwd, [3]float32{0, 1, 0}))
	up := cross3(right, fwd)
	scale := c.Distance * 0.0016
	for k := range 3 {
		c.Target[k] += (-right[k]*dx + up[k]*dy) * scale
	}
}

// Zoom multiplies distance smoothly within sensible bounds.
func (c *OrbitCamera) Zoom(factor float32) {
	if factor <= 0 {
		return
	}
	minD := max(c.Radius*0.15, 0.05)
	maxD := max(c.Radius*40, 200)
	c.Distance = clampFloat32(c.Distance*factor, minD, maxD)
	c.Near = max(c.Distance*0.002, 0.001)
	c.Far = max(c.Distance*40+c.Radius*10, 100)
}

// Eye returns the camera position in world space.
func (c OrbitCamera) Eye() [3]float32 {
	cosP := float32(math.Cos(float64(c.Pitch)))
	sinP := float32(math.Sin(float64(c.Pitch)))
	cosY := float32(math.Cos(float64(c.Yaw)))
	sinY := float32(math.Sin(float64(c.Yaw)))
	return [3]float32{
		c.Target[0] + c.Distance*cosP*sinY,
		c.Target[1] + c.Distance*sinP,
		c.Target[2] + c.Distance*cosP*cosY,
	}
}

// Matrices returns column-major View, Projection (WebGPU/D3D [0,1] depth), and
// combined ViewProj matrices.
func (c OrbitCamera) Matrices(aspect float32) (view, proj, viewProj [16]float32) {
	if aspect <= 0 || math.IsNaN(float64(aspect)) {
		aspect = 1
	}
	eye := c.Eye()
	view = lookAtRH(eye, c.Target, [3]float32{0, 1, 0})
	fov := c.FOVDeg
	if fov <= 0 {
		fov = 42
	}
	near := c.Near
	if near <= 0 {
		near = 0.01
	}
	far := c.Far
	if far <= near*2 {
		far = near * 1000
	}
	proj = perspectiveRH(fov*math.Pi/180.0, aspect, near, far)
	viewProj = mulMat4(proj, view)
	return view, proj, viewProj
}

func lookAtRH(eye, target, up [3]float32) [16]float32 {
	f := norm3([3]float32{target[0] - eye[0], target[1] - eye[1], target[2] - eye[2]})
	s := norm3(cross3(f, up))
	u := cross3(s, f)
	return [16]float32{
		s[0], u[0], -f[0], 0,
		s[1], u[1], -f[1], 0,
		s[2], u[2], -f[2], 0,
		-dot3(s, eye), -dot3(u, eye), dot3(f, eye), 1,
	}
}

func perspectiveRH(fovYRad, aspect, near, far float32) [16]float32 {
	f := float32(1.0 / math.Tan(float64(fovYRad)*0.5))
	return [16]float32{
		f / aspect, 0, 0, 0,
		0, f, 0, 0,
		0, 0, far / (near - far), -1,
		0, 0, (far * near) / (near - far), 0,
	}
}

func mulMat4(a, b [16]float32) [16]float32 {
	var out [16]float32
	for col := range 4 {
		for row := range 4 {
			var sum float32
			for k := range 4 {
				sum += a[k*4+row] * b[col*4+k]
			}
			out[col*4+row] = sum
		}
	}
	return out
}

func cross3(a, b [3]float32) [3]float32 {
	return [3]float32{
		a[1]*b[2] - a[2]*b[1],
		a[2]*b[0] - a[0]*b[2],
		a[0]*b[1] - a[1]*b[0],
	}
}

func dot3(a, b [3]float32) float32 {
	return a[0]*b[0] + a[1]*b[1] + a[2]*b[2]
}

func norm3(v [3]float32) [3]float32 {
	l := float32(math.Sqrt(float64(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])))
	if l < 1e-6 {
		return [3]float32{0, 1, 0}
	}
	return [3]float32{v[0] / l, v[1] / l, v[2] / l}
}

func clampFloat32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampFloat64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
