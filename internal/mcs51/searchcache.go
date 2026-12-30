package mcs51

import "encoding/binary"

// A project can have thousands of permutations. Keep the full layouts
// first, followed by scores, bounds and finally routine orders. Every
// record has its own key, so a partial set only costs extra search time.
func (s savedSearch) encode(limit int) []byte {
	var buf []byte
	for _, l := range s.Layouts {
		start := len(buf)
		buf = append(buf, 'L')
		buf = append(buf, l.Key[:]...)
		buf = binary.AppendUvarint(buf, uint64(l.Size))
		buf = binary.AppendUvarint(buf, uint64(l.Retries))
		buf = binary.AppendUvarint(buf, uint64(len(l.Runs)))
		buf = append(buf, l.Runs...)
		if len(buf) > limit {
			return buf[:start]
		}
	}
	for _, score := range s.Scores {
		start := len(buf)
		buf = append(buf, 'S')
		buf = append(buf, score.Key[:]...)
		buf = binary.AppendUvarint(buf, uint64(score.Value))
		if len(buf) > limit {
			return buf[:start]
		}
	}
	for _, group := range []struct {
		tag  byte
		rows []savedFact
	}{{'P', s.Paths}, {'F', s.Facts}} {
		for _, f := range group.rows {
			start := len(buf)
			buf = append(buf, group.tag)
			buf = append(buf, f.Key[:]...)
			buf = binary.AppendUvarint(buf, uint64(len(f.Data)))
			buf = append(buf, f.Data...)
			if len(buf) > limit {
				return buf[:start]
			}
		}
	}
	for _, r := range s.Orders {
		start := len(buf)
		buf = append(buf, 'O')
		buf = append(buf, r.Key[:]...)
		buf = binary.AppendUvarint(buf, uint64(len(r.Perm)))
		buf = append(buf, r.Perm...)
		if len(buf) > limit {
			return buf[:start]
		}
	}
	return buf
}

func (s *savedSearch) decode(buf []byte) bool {
	var out savedSearch
	for len(buf) > 0 {
		if len(buf) < 1+len(digest{}) {
			return false
		}
		kind, key := buf[0], digest(buf[1:])
		buf = buf[1+len(key):]
		switch kind {
		case 'L':
			size, n := binary.Uvarint(buf)
			if n <= 0 || size > 65536 {
				return false
			}
			buf = buf[n:]
			retries, n := binary.Uvarint(buf)
			if n <= 0 || retries > 2 {
				return false
			}
			buf = buf[n:]
			count, n := binary.Uvarint(buf)
			if n <= 0 || count > uint64(len(buf)-n) {
				return false
			}
			buf = buf[n:]
			out.Layouts = append(out.Layouts, savedLayout{Key: key, Size: int(size), Retries: int(retries), Runs: buf[:count:count]})
			buf = buf[count:]
		case 'S':
			v, n := binary.Uvarint(buf)
			if n <= 0 || v > 65536*2+1 {
				return false
			}
			buf = buf[n:]
			out.Scores = append(out.Scores, savedScore{key, int(v)})
		case 'O', 'F', 'P':
			count, n := binary.Uvarint(buf)
			if n <= 0 || count > uint64(len(buf)-n) {
				return false
			}
			buf = buf[n:]
			if kind == 'P' {
				out.Paths = append(out.Paths, savedFact{key, buf[:count:count]})
			} else if kind == 'F' {
				out.Facts = append(out.Facts, savedFact{key, buf[:count:count]})
			} else {
				out.Orders = append(out.Orders, savedOrder{key, buf[:count:count]})
			}
			buf = buf[count:]
		default:
			return false
		}
	}
	*s = out
	return true
}
