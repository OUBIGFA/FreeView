package scene3d

import (
	"encoding/binary"
	"math"
	"slices"
)

func zbrushSubTool(points, polygons zbrushBlock, name string) (Mesh, bool) {
	faces := zbrushArray(polygons, 16, 10_000_000)
	if len(faces) == 0 {
		return Mesh{}, false
	}
	indices := polygonIndices(len(faces)/16, 5_000_000, func(face, slot int) uint32 {
		return binary.LittleEndian.Uint32(faces[face*16+slot*4:])
	})
	if len(indices) == 0 {
		return Mesh{}, false
	}
	count := int(slices.Max(indices)) + 1
	positions := zbrushArray(points, 12, count)
	if count < 3 || len(positions) != count*12 {
		return Mesh{}, false
	}
	vertices := make([]Vertex, count)
	for index := range vertices {
		vertex := &vertices[index]
		for axis := range 3 {
			value := math.Float32frombits(binary.LittleEndian.Uint32(positions[index*12+axis*4:]))
			if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
				return Mesh{}, false
			}
			vertex.Pos[axis] = value
		}
		vertex.Pos[1] = -vertex.Pos[1]
		vertex.Pos[2] = -vertex.Pos[2]
		vertex.Color = [4]float32{1, 1, 1, 1}
		vertex.GroupColor = PolyGroupColor(0)
	}
	return Mesh{
		Name:          name,
		Group:         name,
		Visible:       true,
		MaterialIndex: -1,
		Vertices:      vertices,
		Indices:       indices,
	}, true
}

func zbrushArray(section zbrushBlock, stride, limit int) []byte {
	order := binary.LittleEndian
	for _, block := range section.children {
		header := block.payload
		if (block.typ != 3 && block.typ != 4) || len(header) < 18 || len(block.children) == 0 {
			continue
		}
		if order.Uint32(header) != 1024 || int(order.Uint32(header[4:])) != stride {
			continue
		}
		count := int(order.Uint32(header[9:]))
		packed := block.children[0]
		if count == 0 || (packed.typ != 5 && packed.typ != 6) || len(packed.payload) < 24 {
			continue
		}
		if stride == 16 && count > limit {
			return nil
		}
		return unpackZBrushArray(packed, stride, count, min(limit, count))
	}
	return nil
}

func unpackZBrushArray(block zbrushBlock, stride, count, wanted int) []byte {
	order := binary.LittleEndian
	data := block.payload
	size := int(order.Uint32(data))
	chunk := int(order.Uint32(data[12:]))
	slots := int(order.Uint32(data[16:]))
	if size != count*stride || int(order.Uint16(data[4:])) != stride || chunk == 0 || chunk > 131072 || chunk%stride != 0 {
		return nil
	}
	if slots < (size+chunk-1)/chunk || slots > (len(data)-20)/4 || size > len(data)*64 {
		return nil
	}
	payload := data[20+4*slots:]
	output := make([]byte, wanted*stride)
	for offset := 0; offset < len(output); offset += chunk {
		length := int(order.Uint32(data[20+4*(offset/chunk):]))
		if length == 0 || length > len(payload) {
			return nil
		}
		encoded := payload[:length]
		payload = payload[length:]
		fixedPoint := false
		if block.typ == 6 {
			if len(encoded) < 4 {
				return nil
			}
			encoding := order.Uint32(encoded)
			fixedPoint = encoding == 6 && stride == 12
			if encoding != 1 && !fixedPoint {
				return nil
			}
			encoded = encoded[4:]
		}
		planes := unpackZBrushRLE(encoded, min(chunk, size-offset))
		if planes == nil {
			return nil
		}
		rows := len(planes) / stride
		used := min(rows, (len(output)-offset)/stride)
		for column := range stride {
			plane := planes[column*rows : (column+1)*rows]
			for row, value := range plane[:used] {
				output[offset+row*stride+column] = value
			}
		}
		if fixedPoint {
			for position := offset; position < offset+used*stride; position += 4 {
				value := float32(int32(order.Uint32(output[position:]))) / (1 << 18)
				order.PutUint32(output[position:], math.Float32bits(value))
			}
		}
	}
	return output
}
