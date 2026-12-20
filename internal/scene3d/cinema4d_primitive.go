package scene3d

import (
	"bytes"
	"encoding/binary"
	"math"
)

type c4dParameters []byte

func (params c4dParameters) field(key uint32, kind byte) []byte {
	marker := []byte{15, 0, 0, 0, 0, 15, 0, 0, 0, kind, kind}
	binary.BigEndian.PutUint32(marker[1:], key)
	_, value, _ := bytes.Cut(params, marker)
	return value
}

func (params c4dParameters) integer(key uint32, fallback int) int {
	value := params.field(key, 15)
	if len(value) < 4 {
		return fallback
	}
	return int(binary.BigEndian.Uint32(value))
}

func (params c4dParameters) distance(key uint32) float32 {
	value := params.field(key, 19)
	if len(value) < 8 {
		return 0
	}
	return float32(math.Float64frombits(binary.BigEndian.Uint64(value)))
}

func c4dPrimitive(kind uint32, params c4dParameters) Mesh {
	var mesh Mesh
	switch kind {
	case 5159:
		lengths := params.field(1100, 23)
		if len(lengths) < 24 {
			return Mesh{}
		}
		var half [3]float32
		for axis := range half {
			half[axis] = float32(math.Float64frombits(binary.BigEndian.Uint64(lengths[axis*8:]))) / 2
			if half[axis] <= 0 {
				return Mesh{}
			}
		}
		var radius float32
		if params.integer(1107, 0) != 0 {
			radius = min(params.distance(1105), half[0], half[1], half[2])
		}
		return c4dCube(half, radius, min(16, params.integer(1106, 4)))
	case 5160:
		radius := params.distance(1110)
		if radius <= 0 {
			return Mesh{}
		}
		segments := min(256, max(12, params.integer(1111, 32)))
		mesh = MakePreviewSphere("Sphere", segments/2, segments, radius, -1)
	case 5163:
		major, minor := params.distance(1150), params.distance(1151)
		if major <= 0 || minor <= 0 {
			return Mesh{}
		}
		mesh.Name = "Torus"
		rings := min(256, max(3, params.integer(1153, 36)))
		sides := min(256, max(3, params.integer(1152, 18)))
		for ring := range rings {
			sinRing, cosRing := math.Sincos(2 * math.Pi * float64(ring) / float64(rings))
			for side := range sides {
				sinSide, cosSide := math.Sincos(2 * math.Pi * float64(side) / float64(sides))
				radius := major + minor*float32(cosSide)
				mesh.addPoint(radius*float32(cosRing), minor*float32(sinSide), radius*float32(sinRing))
				next := (ring + 1) % rings
				adjacent := (side + 1) % sides
				mesh.addQuad(ring*sides+side, ring*sides+adjacent, next*sides+adjacent, next*sides+side)
			}
		}
	case 5168:
		width, depth := params.distance(1230)/2, params.distance(1231)/2
		if width <= 0 || depth <= 0 {
			return Mesh{}
		}
		mesh.Name = "Plane"
		mesh.addPoint(-width, 0, -depth)
		mesh.addPoint(-width, 0, depth)
		mesh.addPoint(width, 0, depth)
		mesh.addPoint(width, 0, -depth)
		mesh.addQuad(0, 1, 2, 3)
	case 5170:
		radius, half := params.distance(5000), params.distance(5005)/2
		if radius <= 0 || half <= 0 {
			return Mesh{}
		}
		mesh.Name = "Cylinder"
		segments := min(512, max(3, params.integer(5008, 36)))
		caps := params.integer(5001, 1) != 0
		for side := range segments {
			sine, cosine := math.Sincos(2 * math.Pi * float64(side) / float64(segments))
			for _, height := range []float32{-half, half} {
				mesh.addPoint(radius*float32(cosine), height, radius*float32(sine))
			}
			current, next := side*2, (side+1)%segments*2
			mesh.addQuad(current, current+1, next+1, next)
		}
		if caps {
			mesh.Vertices = append(mesh.Vertices, mesh.Vertices...)
			base := uint32(segments * 2)
			for side := uint32(1); side < uint32(segments-1); side++ {
				corner := base + side*2
				mesh.Indices = append(mesh.Indices, base, corner, corner+2, base+1, corner+3, corner+1)
			}
		}
	default:
		return Mesh{}
	}
	axis := params.integer(1300, 2)
	for index := range mesh.Vertices {
		vertex := &mesh.Vertices[index]
		vertex.Normal = [3]float32{}
		point := vertex.Pos
		if axis%2 == 1 {
			point[1], point[2] = -point[1], -point[2]
		}
		switch axis / 2 {
		case 0:
			point[0], point[1] = point[1], -point[0]
		case 2:
			point[2], point[1] = point[1], -point[2]
		}
		vertex.Pos = point
	}
	return mesh
}

func (mesh *Mesh) addPoint(horizontal, vertical, depth float32) {
	mesh.Vertices = append(mesh.Vertices, Vertex{Pos: [3]float32{horizontal, vertical, depth}})
}

func (mesh *Mesh) addQuad(first, second, third, fourth int) {
	mesh.Indices = append(mesh.Indices, uint32(first), uint32(second), uint32(third), uint32(first), uint32(third), uint32(fourth))
}

func c4dCube(half [3]float32, radius float32, bevelSegments int) Mesh {
	mesh := Mesh{Name: "Cube"}
	steps := 1
	if radius > 0 {
		steps += 2 * max(1, bevelSegments)
	}
	coordinate := func(axis, step int) float32 {
		if steps == 1 {
			return half[axis] * float32(2*step-1)
		}
		value := half[axis] - radius*float32(min(step, steps-step))/float32(steps/2)
		if step <= steps/2 {
			return -value
		}
		return value
	}
	for axis := range 3 {
		for _, sign := range []float32{-1, 1} {
			for row := 0; row <= steps; row++ {
				for column := 0; column <= steps; column++ {
					var point [3]float32
					point[axis] = half[axis] * sign
					point[(axis+1)%3] = coordinate((axis+1)%3, row)
					point[(axis+2)%3] = coordinate((axis+2)%3, column) * sign
					if radius > 0 {
						var excess [3]float32
						for component := range point {
							limit := half[component] - radius
							excess[component] = point[component] - clampFloat32(point[component], -limit, limit)
						}
						direction := norm3(excess)
						for component := range point {
							point[component] += direction[component]*radius - excess[component]
						}
					}
					last := len(mesh.Vertices)
					mesh.Vertices = append(mesh.Vertices, Vertex{Pos: point})
					if row > 0 && column > 0 {
						mesh.addQuad(last-steps-2, last-1, last, last-steps-1)
					}
				}
			}
		}
	}
	return mesh
}
