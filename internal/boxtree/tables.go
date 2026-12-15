package boxtree

import (
	"encoding/binary"

	"github.com/deepch/vdk/format/mp4/mp4io"
)

// readMovie decodes one moov buffer.
// A complete box stays on Unmarshal. A truncated stts, stsc, stsz, stco,
// stss, or ctts box is decoded with UnmarshalPrefix, then the movie is read
// again. Version 1 composition offsets keep the signed value that prefix read.
func readMovie(b []byte, offset int) *mp4io.Movie {
	b = clampEntryCounts(b)
	if m, ok := unmarshalMovie(b, offset); ok {
		return m
	}
	fixed, signs := relaxTables(b, offset)
	if fixed == nil {
		return nil
	}
	m, ok := unmarshalMovie(fixed, offset)
	if !ok {
		return nil
	}
	applyCTTSSigns(m, signs)
	return m
}

func unmarshalMovie(b []byte, offset int) (*mp4io.Movie, bool) {
	if len(b) < 8 {
		return nil, false
	}
	m := &mp4io.Movie{}
	if _, err := m.Unmarshal(b, offset); err != nil {
		return nil, false
	}
	return m, true
}

type cttsSign struct {
	index   int
	entries []mp4io.CompositionOffsetEntry
}

func relaxTables(b []byte, offset int) ([]byte, []cttsSign) {
	out := append([]byte(nil), b...)
	var signs []cttsSign
	changed := false
	prev := -1
	for range 32 {
		off, avail, index, ok := findTruncatedTable(out)
		if !ok || off == prev || avail < 8 {
			break
		}
		neu, entries, isCTTS, ok := prefixMarshal(string(out[off+4:off+8]), out[off:off+avail], offset+off)
		if !ok {
			break
		}
		prev = off
		out = spliceBox(out, off, avail, neu)
		if isCTTS {
			signs = append(signs, cttsSign{index: index, entries: entries})
		}
		changed = true
	}
	if !changed {
		return nil, nil
	}
	return out, signs
}

// clampEntryCounts lowers a sample-table entry count that claims more
// rows than the box holds. The rows that fit stay. A count that fits is
// left alone, and a constant sample size has no row array to clamp.
func clampEntryCounts(b []byte) []byte {
	if len(b) < 16 {
		return b
	}
	out := append([]byte(nil), b...)
	changed := false
	var walk func(start, end int)
	walk = func(start, end int) {
		pos := start
		for pos+8 <= end {
			declared := int(binary.BigEndian.Uint32(out[pos:]))
			if declared < 8 || pos+declared > end {
				return
			}
			typ := string(out[pos+4 : pos+8])
			if movieContainer(typ) {
				walk(pos+8, pos+declared)
			} else if shrinkEntryCount(out[pos : pos+declared]) {
				changed = true
			}
			pos += declared
		}
	}
	walk(8, len(out))
	if !changed {
		return b
	}
	return out
}

// shrinkEntryCount sets the entry count to the number of rows that fit.
// It reports whether the count changed.
func shrinkEntryCount(box []byte) bool {
	if len(box) < 16 {
		return false
	}
	countAt, entry := 12, 0
	switch string(box[4:8]) {
	case "stts", "ctts":
		entry = 8
	case "stsc":
		entry = 12
	case "stco", "stss":
		entry = 4
	case "stsz":
		if len(box) < 20 || binary.BigEndian.Uint32(box[12:16]) != 0 {
			return false
		}
		countAt, entry = 16, 4
	default:
		return false
	}
	if countAt+4 > len(box) || entry < 1 {
		return false
	}
	room := len(box) - (countAt + 4)
	fit := room / entry
	count := uint64(binary.BigEndian.Uint32(box[countAt:]))
	if count <= uint64(fit) {
		return false
	}
	binary.BigEndian.PutUint32(box[countAt:], uint32(fit))
	return true
}

func findTruncatedTable(b []byte) (off, avail, index int, ok bool) {
	ctts := 0
	var walk func(start, end int) bool
	walk = func(start, end int) bool {
		pos := start
		for pos+8 <= end {
			declared := int(binary.BigEndian.Uint32(b[pos:]))
			if declared < 8 {
				return false
			}
			typ := string(b[pos+4 : pos+8])
			truncated := pos+declared > end
			limit := pos + declared
			if truncated {
				limit = end
			}
			if truncated && tableType(typ) {
				off = pos
				avail = end - pos
				index = ctts
				ok = true
				return true
			}
			if movieContainer(typ) && walk(pos+8, limit) {
				return true
			}
			if truncated {
				return false
			}
			if typ == "ctts" {
				ctts++
			}
			pos += declared
		}
		return false
	}
	if len(b) >= 16 {
		walk(8, len(b))
	}
	return off, avail, index, ok
}

func tableType(typ string) bool {
	switch typ {
	case "stts", "stsc", "stsz", "stco", "stss", "ctts":
		return true
	default:
		return false
	}
}

func movieContainer(typ string) bool {
	switch typ {
	case "moov", "trak", "mdia", "minf", "stbl", "edts", "mvex", "udta", "meta":
		return true
	default:
		return false
	}
}

func prefixMarshal(typ string, b []byte, offset int) (neu []byte, entries []mp4io.CompositionOffsetEntry, isCTTS, ok bool) {
	switch typ {
	case "stts":
		var atom mp4io.TimeToSample
		if _, _, err := atom.UnmarshalPrefix(b, offset); err != nil {
			return nil, nil, false, false
		}
		return marshalAtom(atom), nil, false, true
	case "stsc":
		var atom mp4io.SampleToChunk
		if _, _, err := atom.UnmarshalPrefix(b, offset); err != nil {
			return nil, nil, false, false
		}
		return marshalAtom(atom), nil, false, true
	case "stsz":
		var atom mp4io.SampleSize
		if _, _, err := atom.UnmarshalPrefix(b, offset); err != nil {
			return nil, nil, false, false
		}
		return marshalAtom(atom), nil, false, true
	case "stco":
		var atom mp4io.ChunkOffset
		if _, _, err := atom.UnmarshalPrefix(b, offset); err != nil {
			return nil, nil, false, false
		}
		return marshalAtom(atom), nil, false, true
	case "stss":
		var atom mp4io.SyncSample
		if _, _, err := atom.UnmarshalPrefix(b, offset); err != nil {
			return nil, nil, false, false
		}
		return marshalAtom(atom), nil, false, true
	case "ctts":
		var atom mp4io.CompositionOffset
		if _, _, err := atom.UnmarshalPrefix(b, offset); err != nil {
			return nil, nil, false, false
		}
		entries = append([]mp4io.CompositionOffsetEntry(nil), atom.Entries...)
		return marshalAtom(atom), entries, true, true
	default:
		return nil, nil, false, false
	}
}

type atomMarshal interface {
	Len() int
	Marshal([]byte) int
}

func marshalAtom(atom atomMarshal) []byte {
	buf := make([]byte, atom.Len())
	atom.Marshal(buf)
	return buf
}

func spliceBox(b []byte, off, avail int, neu []byte) []byte {
	out := make([]byte, 0, off+len(neu)+len(b)-(off+avail))
	out = append(out, b[:off]...)
	out = append(out, neu...)
	if off+avail < len(b) {
		out = append(out, b[off+avail:]...)
	}
	clampSizes(out)
	return out
}

func clampSizes(b []byte) {
	if len(b) >= 8 {
		clampBox(b, 0, len(b))
	}
}

func clampBox(b []byte, start, end int) {
	if start < 0 || end > len(b) || end-start < 8 {
		return
	}
	declared := int(binary.BigEndian.Uint32(b[start:]))
	if declared < 8 || start+declared > end {
		binary.BigEndian.PutUint32(b[start:], uint32(end-start))
		declared = end - start
	}
	if !movieContainer(string(b[start+4 : start+8])) {
		return
	}
	pos := start + 8
	limit := start + declared
	for pos+8 <= limit {
		child := int(binary.BigEndian.Uint32(b[pos:]))
		if child < 8 || pos+child > limit {
			binary.BigEndian.PutUint32(b[pos:], uint32(limit-pos))
			clampBox(b, pos, limit)
			return
		}
		clampBox(b, pos, pos+child)
		pos += child
	}
}

func applyCTTSSigns(m *mp4io.Movie, signs []cttsSign) {
	if m == nil || len(signs) == 0 {
		return
	}
	var boxes []*mp4io.CompositionOffset
	for _, tr := range m.Tracks {
		st := trackTable(tr)
		if st != nil && st.CompositionOffset != nil {
			boxes = append(boxes, st.CompositionOffset)
		}
	}
	for _, sign := range signs {
		if sign.index < 0 || sign.index >= len(boxes) {
			continue
		}
		dst := boxes[sign.index]
		if dst.Version != 1 {
			continue
		}
		for i := range dst.Entries {
			if i < len(sign.entries) {
				dst.Entries[i].OffsetS = sign.entries[i].OffsetS
			}
		}
	}
}

// decodeFileType reads an ftyp box.
// A complete box uses Unmarshal. A truncated box uses UnmarshalPrefix.
func decodeFileType(b []byte, offset int) (mp4io.FileType, bool) {
	var ft mp4io.FileType
	if len(b) < 8 {
		return ft, false
	}
	declared := int(binary.BigEndian.Uint32(b[:4]))
	if declared >= 8 && declared <= len(b) {
		_, err := ft.Unmarshal(b[:declared], offset)
		return ft, err == nil
	}
	_, _, err := ft.UnmarshalPrefix(b, offset)
	return ft, err == nil
}

func brandsFrom(b []byte, headerLen, offset int) (major string, brands []string, ok bool) {
	if headerLen != 8 {
		return manualBrands(b, headerLen)
	}
	ft, ok := decodeFileType(b, offset)
	if !ok {
		return "", nil, false
	}
	major = fourccString(ft.MajorBrand)
	if len(major) != 4 || allZero([]byte(major)) || !printable(fourBytes([]byte(major))) {
		return "", nil, false
	}
	brands = []string{major}
	for _, compat := range ft.CompatibleBrands {
		s := fourccString(compat)
		raw := fourBytes([]byte(s))
		if printable(raw) && !allZero(raw[:]) {
			brands = append(brands, s)
		}
	}
	return major, brands, true
}

func manualBrands(b []byte, headerLen int) (string, []string, bool) {
	if headerLen < 0 || len(b) < headerLen+4 {
		return "", nil, false
	}
	payload := b[headerLen:]
	if len(payload) < 4 || allZero(payload[:4]) || !printable(fourBytes(payload[:4])) {
		return "", nil, false
	}
	major := string(payload[:4])
	brands := []string{major}
	if len(payload) > 8 {
		rest := payload[8:]
		for len(rest) >= 4 {
			if printable(fourBytes(rest[:4])) && !allZero(rest[:4]) {
				brands = append(brands, string(rest[:4]))
			}
			rest = rest[4:]
		}
	}
	return major, brands, true
}

func fourccString(v uint32) string {
	b := [4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
	return string(b[:])
}
