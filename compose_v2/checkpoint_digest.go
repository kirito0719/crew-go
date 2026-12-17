package compose_v2

import (
	"bytes"
	"slices"
	"unicode/utf8"
)

// orderedCheckpoint 只处理 MarshalCheckpoint 已校验、已去空白的 JSON。
// 常见的大块正文和数组直接沿用原字节。只有对象顺序变化时才分配输出，
// 重排时只移动字段，数值从不经过浮点转换。不能原样沿用的编码交给标准库。
func orderedCheckpoint(data []byte) ([]byte, bool) {
	if !utf8.Valid(data) {
		return nil, false
	}
	s := checkpointOrder{data: data}
	end, ok := s.value(0, 0)
	return s.data, ok && end == len(data)
}

type checkpointField struct{ start, keyEnd, end int }

type checkpointOrder struct {
	data, scratch []byte
	fields        []checkpointField
}

// value 在紧凑 JSON 中寻找值的末尾。对象自内向外处理，子对象排序不改变字节数。
// 深层输入沿用通用实现，限制递归深度和大块字段的搬移次数。
func (s *checkpointOrder) value(i, depth int) (int, bool) {
	if depth > 64 || i >= len(s.data) {
		return 0, false
	}
	switch s.data[i] {
	case '{':
		return s.object(i, depth)
	case '[':
		i++
		for i < len(s.data) && s.data[i] != ']' {
			end, ok := s.value(i, depth+1)
			if !ok {
				return 0, false
			}
			i = end
			if i < len(s.data) && s.data[i] == ',' {
				i++
			}
		}
		return i + 1, i < len(s.data)
	case '"':
		// 转义的引号不结束字符串。反斜杠自身也可能被转义。
		for i++; i < len(s.data); i++ {
			switch s.data[i] {
			case '"':
				return i + 1, true
			case '\\':
				i++
				if i >= len(s.data) || s.data[i] == '/' {
					return 0, false
				}
				if s.data[i] == 'u' {
					// HTML、URL 和行分隔符经 json.Marshal 后仍使用这些转义。
					// 其他 Unicode 转义可能缩写为原字符，交给标准库。
					if len(s.data)-i < 5 {
						return 0, false
					}
					switch string(s.data[i+1 : i+5]) {
					case "003c", "003e", "0026", "2028", "2029":
						i += 4
					default:
						return 0, false
					}
				}
			}
		}
		return 0, false
	default:
		// 数字、布尔和 null 都以逗号或容器结尾为界。
		start := i
		for i < len(s.data) && s.data[i] != ',' && s.data[i] != ']' && s.data[i] != '}' {
			i++
		}
		return i, i > start
	}
}

func (s *checkpointOrder) object(start, depth int) (int, bool) {
	base := len(s.fields)
	i := start + 1
	for i < len(s.data) && s.data[i] != '}' {
		if s.data[i] != '"' {
			return 0, false
		}
		keyEnd := i + 1
		for keyEnd < len(s.data) && s.data[keyEnd] != '"' {
			if s.data[keyEnd] == '\\' {
				return 0, false
			}
			keyEnd++
		}
		end, ok := s.value(keyEnd+2, depth+1)
		if !ok {
			return 0, false
		}
		s.fields = append(s.fields, checkpointField{i, keyEnd, end})
		i = end
		if i < len(s.data) && s.data[i] == ',' {
			i++
		}
	}
	if i >= len(s.data) {
		return 0, false
	}
	fields := s.fields[base:]
	s.fields = s.fields[:base]
	compare := func(a, b checkpointField) int {
		return bytes.Compare(s.data[a.start:a.keyEnd], s.data[b.start:b.keyEnd])
	}
	ordered := slices.IsSortedFunc(fields, compare)
	if !ordered {
		slices.SortFunc(fields, compare)
	}
	for j := 1; j < len(fields); j++ {
		// 重复键由 encoding/json 决定保留哪一项。
		if compare(fields[j-1], fields[j]) == 0 {
			return 0, false
		}
	}
	if !ordered {
		if s.scratch == nil {
			s.data = bytes.Clone(s.data)
			s.scratch = make([]byte, 0, len(s.data))
		}
		s.scratch = s.scratch[:0]
		for j, field := range fields {
			if j > 0 {
				s.scratch = append(s.scratch, ',')
			}
			s.scratch = append(s.scratch, s.data[field.start:field.end]...)
		}
		copy(s.data[start+1:i], s.scratch)
	}
	return i + 1, true
}
