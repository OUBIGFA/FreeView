package scene3d

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"unicode/utf16"
)

func c4dObjects(data []byte) []Mesh {
	type object struct {
		kind       uint32
		parent     int
		parameters []byte
		geometry   []byte
		deformed   bool
		cached     bool
		transform  []byte
		world      [16]float32
	}
	var objects []object
	parent, start, parameters := -1, 0, 0
	marker := []byte{1, 0, 1, 0xad}
	for offset := 0; offset+14 <= len(data); {
		next := bytes.Index(data[offset:], marker)
		if next < 0 || offset+next+14 > len(data) {
			break
		}
		position := offset + next
		offset = position + len(marker)
		field := data[position:]
		switch field[4] {
		case 0xe2:
			parameters = position
		case 0xf0:
			kind := binary.BigEndian.Uint32(field[10:])
			if field[9] != 0x0f || (kind < 5100 || kind > 5299) && kind != 1019221 {
				continue
			}
			if kind == 5128 && parent >= 0 {
				objects[parent].deformed = true
			}
			objects = append(objects, object{
				kind:       kind,
				parent:     parent,
				parameters: data[parameters:position],
				cached:     kind == 5100 && bytes.HasSuffix(data[:parameters], []byte{15, 0x80, 0, 0, 0, 15, 0, 0, 0x13, 0xec, 1, 0, 15, 0x46, 0x83, 0, 0, 0, 0}),
			})
			parent = len(objects) - 1
			start = position + 14
		case 0xe4:
			if parent < 0 || field[9] != 0x17 {
				continue
			}
			objects[parent].geometry = data[start:position]
			objects[parent].transform = field[:min(len(field), 4096)]
			parent = objects[parent].parent
			start = position
		}
	}
	// Compute hierarchical world transforms sequentially (fast parent-first tree walk).
	for index := range objects {
		node := &objects[index]
		if node.transform == nil {
			continue
		}
		node.world = c4dObjectTransform(node.transform)
		if node.parent >= 0 && objects[node.parent].transform != nil {
			node.world = mulMat4(objects[node.parent].world, node.world)
		}
	}

	// Decode polygon/primitive geometry and transform vertices in parallel on large scenes.
	type decodedObject struct {
		mesh   Mesh
		name   string
		cached bool
		ok     bool
	}
	decoded := make([]decodedObject, len(objects))
	decodeOne := func(index int) {
		node := &objects[index]
		if node.transform == nil {
			return
		}
		var mesh Mesh
		if node.kind == 5100 {
			mesh = c4dPolygonObject(node.geometry)
		} else if !node.deformed {
			mesh = c4dPrimitive(node.kind, node.parameters)
		}
		if len(mesh.Indices) == 0 || !transformC4DVertices(mesh.Vertices, node.world) {
			return
		}
		name := c4dObjectName(node.parameters)
		mesh.Visible = true
		mesh.MaterialIndex = -1
		decoded[index] = decodedObject{mesh: mesh, name: name, cached: node.cached, ok: true}
	}

	workers := runtime.GOMAXPROCS(0)
	if len(objects) >= 8 && workers > 1 {
		if workers > len(objects) {
			workers = len(objects)
		}
		var next atomic.Int64
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for {
					idx := int(next.Add(1) - 1)
					if idx >= len(objects) {
						return
					}
					decodeOne(idx)
				}
			}()
		}
		wg.Wait()
	} else {
		for index := range objects {
			decodeOne(index)
		}
	}

	meshes := make([]Mesh, 0, len(objects))
	originals := make(map[string]int, len(objects))
	for index := range decoded {
		item := &decoded[index]
		if !item.ok {
			continue
		}
		mesh := item.mesh
		name := item.name
		mesh.Name = nonEmpty(name, fmt.Sprintf("%s %d", mesh.Name, len(meshes)+1))
		mesh.Group = mesh.Name
		if name != "" {
			previous, exists := originals[name]
			if item.cached && exists && previous >= 0 {
				meshes[previous] = mesh
				continue
			}
			if exists {
				originals[name] = -1
			} else {
				originals[name] = len(meshes)
			}
		}
		meshes = append(meshes, mesh)
	}
	return meshes
}

func c4dTagArrays(object []byte, tag, kind byte, components, width, limit int) [][]byte {
	marker := []byte{1, 0, 0, 0x15, tag, 0, 0, 0, 0, 0x0f}
	_, data, found := bytes.Cut(object, marker)
	if !found || len(data) < 4 {
		return nil
	}
	count := int(binary.BigEndian.Uint32(data))
	if count < 1 || count > limit {
		return nil
	}
	data = data[4:]
	size := count * width
	planes := make([][]byte, components)
	for axis := range planes {
		if len(data) < 6+size || data[0] != 0x8c || int(binary.BigEndian.Uint32(data[1:])) != size+1 || data[5] != kind {
			return nil
		}
		planes[axis] = data[6 : 6+size]
		data = data[6+size:]
	}
	return planes
}

func c4dPolygonObject(object []byte) Mesh {
	points := c4dTagArrays(object, 0xe0, 6, 3, 8, 5_000_000)
	faces := c4dTagArrays(object, 0xe4, 3, 4, 4, 10_000_000)
	if points == nil || faces == nil {
		return Mesh{}
	}
	count := len(points[0]) / 8
	indices := polygonIndices(len(faces[0])/4, count, func(face, slot int) uint32 {
		return binary.BigEndian.Uint32(faces[slot][face*4:])
	})
	if count < 3 || len(indices) == 0 {
		return Mesh{}
	}
	vertices := make([]Vertex, count)
	for index := range vertices {
		for axis := range points {
			vertices[index].Pos[axis] = float32(math.Float64frombits(binary.BigEndian.Uint64(points[axis][index*8:])))
		}
	}
	return Mesh{Name: "Polygon", Vertices: vertices, Indices: indices}
}

func transformC4DVertices(vertices []Vertex, matrix [16]float32) bool {
	for index := range vertices {
		vertex := &vertices[index]
		position := vertex.Pos
		for axis := range position {
			value := matrix[axis]*position[0] + matrix[4+axis]*position[1] + matrix[8+axis]*position[2] + matrix[12+axis]
			if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
				return false
			}
			vertex.Pos[axis] = value
		}
		vertex.Pos[2] = -vertex.Pos[2]
		vertex.Color = [4]float32{1, 1, 1, 1}
		vertex.GroupColor = PolyGroupColor(0)
	}
	return true
}

func c4dObjectName(parameters []byte) string {
	end := bytes.LastIndex(parameters, []byte{15, 0, 0, 0, 0, 15, 0, 0, 0, 1, 15, 0, 0, 0, 0, 0x80, 0, 0, 0, 14})
	for start := end - 7; start >= 0 && end-start <= 2053; start -= 2 {
		if parameters[start] != 0x82 || int(binary.BigEndian.Uint32(parameters[start+1:])) != end-start-5 {
			continue
		}
		name := make([]uint16, (end-start-5)/2)
		for index := range name {
			name[index] = binary.BigEndian.Uint16(parameters[start+5+index*2:])
		}
		return string(utf16.Decode(name))
	}
	return ""
}

func c4dObjectTransform(field []byte) [16]float32 {
	identity := [16]float32{0: 1, 5: 1, 10: 1, 15: 1}
	if len(field) < 9+3*25 {
		return identity
	}
	var vectors [3][3]float64
	for index := range vectors {
		vector := field[9+index*25:]
		if vector[0] != 0x17 {
			return identity
		}
		for axis := range vectors[index] {
			vectors[index][axis] = math.Float64frombits(binary.BigEndian.Uint64(vector[1+axis*8:]))
		}
	}
	translation, scale, rotation := vectors[0], vectors[1], vectors[2]
	sinH, cosH := math.Sincos(rotation[0])
	sinP, cosP := math.Sincos(rotation[1])
	sinB, cosB := math.Sincos(rotation[2])
	rotationMatrix := [3][3]float64{
		{cosH*cosB + sinH*sinP*sinB, cosP * sinB, cosH*sinP*sinB - sinH*cosB},
		{sinH*sinP*cosB - cosH*sinB, cosP * cosB, cosH*sinP*cosB + sinH*sinB},
		{sinH * cosP, -sinP, cosH * cosP},
	}
	matrix := identity
	for column, vector := range rotationMatrix {
		for axis, value := range vector {
			matrix[column*4+axis] = float32(value * scale[column])
		}
		matrix[12+column] = float32(translation[column])
	}
	return matrix
}
