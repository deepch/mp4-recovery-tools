package scenario

import (
	"encoding/binary"
)

func box(typ string, payload []byte) []byte {
	b := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(b[:4], uint32(8+len(payload)))
	copy(b[4:8], typ)
	copy(b[8:], payload)
	return b
}

type hit struct {
	off, size, hdr int
	typ, parent    string
}

var descendBox = map[string]bool{
	"moov": true, "trak": true, "mdia": true, "minf": true, "stbl": true,
	"stsd": true, "dinf": true, "edts": true, "udta": true, "moof": true,
	"traf": true, "mvex": true,
}

func scanBoxes(b []byte) []hit {
	var out []hit
	var walk func(start, end int, parent string)
	walk = func(start, end int, parent string) {
		pos := start
		for pos+8 <= end {
			sz := int(binary.BigEndian.Uint32(b[pos:]))
			typ := string(b[pos+4 : pos+8])
			hdr := 8
			if sz == 1 {
				if pos+16 > end {
					return
				}
				sz = int(binary.BigEndian.Uint64(b[pos+8:]))
				hdr = 16
			}
			if sz < hdr || pos+sz > end {
				return
			}
			out = append(out, hit{off: pos, size: sz, hdr: hdr, typ: typ, parent: parent})
			child := pos + hdr
			if typ == "stsd" {
				child = pos + hdr + 8
			}
			if descendBox[typ] && child < pos+sz {
				walk(child, pos+sz, typ)
			}
			pos += sz
		}
	}
	walk(0, len(b), "")
	return out
}

func findType(b []byte, typ string) (hit, bool) {
	for _, h := range scanBoxes(b) {
		if h.typ == typ {
			return h, true
		}
	}
	return hit{}, false
}

func findEntry(b []byte, typ string) (hit, bool) {
	for _, h := range scanBoxes(b) {
		if h.typ == typ && h.parent == "stsd" {
			return h, true
		}
	}
	return hit{}, false
}

func boxSlice(b []byte, typ string) []byte {
	h, ok := findType(b, typ)
	if !ok {
		return nil
	}
	return b[h.off : h.off+h.size]
}

// insertAt grows every box that contains at, splices extra, then shifts
// absolute chunk offsets that pointed at or after the splice.
func insertAt(b []byte, at int, extra []byte) []byte {
	delta := len(extra)
	type bump struct {
		off   int
		large bool
	}
	var bumps []bump
	for _, h := range scanBoxes(b) {
		if h.off < at && at <= h.off+h.size {
			bumps = append(bumps, bump{off: h.off, large: h.hdr == 16})
		}
	}
	for _, bp := range bumps {
		if bp.large {
			v := binary.BigEndian.Uint64(b[bp.off+8:])
			binary.BigEndian.PutUint64(b[bp.off+8:], v+uint64(delta))
			continue
		}
		v := binary.BigEndian.Uint32(b[bp.off:])
		if v == 0 || v == 1 {
			continue
		}
		binary.BigEndian.PutUint32(b[bp.off:], v+uint32(delta))
	}
	out := make([]byte, 0, len(b)+delta)
	out = append(out, b[:at]...)
	out = append(out, extra...)
	out = append(out, b[at:]...)
	addAbs(out, int64(at), int64(delta))
	return out
}

func addAbs(b []byte, min, delta int64) {
	for _, h := range scanBoxes(b) {
		switch h.typ {
		case "stco":
			if h.size < 16 {
				continue
			}
			n := int(binary.BigEndian.Uint32(b[h.off+12:]))
			for i := 0; i < n; i++ {
				at := h.off + 16 + 4*i
				if at+4 > len(b) {
					break
				}
				v := int64(binary.BigEndian.Uint32(b[at:]))
				if v >= min {
					binary.BigEndian.PutUint32(b[at:], uint32(v+delta))
				}
			}
		case "co64":
			if h.size < 16 {
				continue
			}
			n := int(binary.BigEndian.Uint32(b[h.off+12:]))
			for i := 0; i < n; i++ {
				at := h.off + 16 + 8*i
				if at+8 > len(b) {
					break
				}
				v := int64(binary.BigEndian.Uint64(b[at:]))
				if v >= min {
					binary.BigEndian.PutUint64(b[at:], uint64(v+delta))
				}
			}
		}
	}
}

func retagEntry(b []byte, from, to string) ([]byte, hit, bool) {
	out := append([]byte{}, b...)
	h, ok := findEntry(out, from)
	if !ok {
		return out, hit{}, false
	}
	copy(out[h.off+4:], to)
	return out, h, true
}

// EncryptVideo retags the avc1 sample entry to encv and appends sinf/frma.
// The AAC track stays clear.
func EncryptVideo(b []byte) ([]byte, error) {
	out, h, ok := retagEntry(b, "avc1", "encv")
	if !ok {
		return nil, errMissing("avc1")
	}
	sinf := box("sinf", box("frma", []byte("avc1")))
	return insertAt(out, h.off+h.size, sinf), nil
}

// EncryptBothTracks encrypts the video entry and then the audio entry.
func EncryptBothTracks(b []byte) ([]byte, error) {
	out, err := EncryptVideo(b)
	if err != nil {
		return nil, err
	}
	out, h, ok := retagEntry(out, "mp4a", "enca")
	if !ok {
		return nil, errMissing("mp4a")
	}
	sinf := box("sinf", box("frma", []byte("mp4a")))
	return insertAt(out, h.off+h.size, sinf), nil
}

func retagAV1(b []byte) ([]byte, error) {
	out, _, ok := retagEntry(b, "avc1", "av01")
	if !ok {
		return nil, errMissing("avc1")
	}
	return out, nil
}

func sizeOneMdat(b []byte) ([]byte, error) {
	h, ok := findType(b, "mdat")
	if !ok {
		return nil, errMissing("mdat")
	}
	hdr := make([]byte, 16)
	binary.BigEndian.PutUint32(hdr[0:], 1)
	copy(hdr[4:], "mdat")
	binary.BigEndian.PutUint64(hdr[8:], uint64(h.size+8))
	payload := b[h.off+h.hdr : h.off+h.size]
	out := make([]byte, 0, len(b)+8)
	out = append(out, b[:h.off]...)
	out = append(out, hdr...)
	out = append(out, payload...)
	out = append(out, b[h.off+h.size:]...)
	addAbs(out, int64(h.off+h.hdr), 8)
	return out, nil
}

func cutMdat70(b []byte) ([]byte, error) {
	h, ok := findType(b, "mdat")
	if !ok {
		return nil, errMissing("mdat")
	}
	body := h.size - h.hdr
	keep := body * 70 / 100
	end := h.off + h.hdr + keep
	return append([]byte{}, b[:end]...), nil
}

func ftypPlusMdat(b []byte) ([]byte, error) {
	f := boxSlice(b, "ftyp")
	m := boxSlice(b, "mdat")
	if f == nil || m == nil {
		return nil, errMissing("ftyp or mdat")
	}
	out := make([]byte, 0, len(f)+len(m))
	out = append(out, f...)
	out = append(out, m...)
	return out, nil
}

func moovMovedThenCut(b []byte) ([]byte, error) {
	f := boxSlice(b, "ftyp")
	m := boxSlice(b, "mdat")
	o := boxSlice(b, "moov")
	if f == nil || m == nil || o == nil {
		return nil, errMissing("boxes")
	}
	all := make([]byte, 0, len(f)+len(m)+len(o))
	all = append(all, f...)
	all = append(all, m...)
	all = append(all, o...)
	return all[:len(f)+len(m)], nil
}

func cutFirstStbl(b []byte) ([]byte, error) {
	h, ok := findType(b, "stbl")
	if !ok {
		return nil, errMissing("stbl")
	}
	mid := h.off + h.size/2
	return append([]byte{}, b[:mid]...), nil
}

func hugeFtyp(b []byte) []byte {
	out := append([]byte{}, b...)
	binary.BigEndian.PutUint32(out[:4], 0x0FFFFFF0)
	return out
}

func insertPSSH(b []byte) ([]byte, error) {
	h, ok := findType(b, "moov")
	if !ok {
		return nil, errMissing("moov")
	}
	payload := make([]byte, 24)
	for i := 0; i < 16; i++ {
		payload[4+i] = 1
	}
	return insertAt(b, h.off+h.hdr, box("pssh", payload)), nil
}

func stcoToCo64(b []byte) ([]byte, error) {
	out := append([]byte{}, b...)
	var at []int
	for _, h := range scanBoxes(out) {
		if h.typ == "stco" {
			at = append(at, h.off)
		}
	}
	if len(at) < 2 {
		return nil, errMissing("stco")
	}
	for i := len(at) - 1; i >= 0; i-- {
		h, ok := boxAt(out, at[i], "stco")
		if !ok {
			return nil, errMissing("stco")
		}
		neu, err := co64Box(out, h)
		if err != nil {
			return nil, err
		}
		out = replaceRange(out, h.off, h.size, neu)
	}
	return out, nil
}

func boxAt(b []byte, off int, typ string) (hit, bool) {
	for _, h := range scanBoxes(b) {
		if h.off == off && h.typ == typ {
			return h, true
		}
	}
	return hit{}, false
}

func co64Box(b []byte, h hit) ([]byte, error) {
	if h.size < 16 || h.off+h.size > len(b) {
		return nil, errMissing("stco")
	}
	n := int(binary.BigEndian.Uint32(b[h.off+12:]))
	if n < 0 || h.off+16+4*n > h.off+h.size {
		return nil, errMissing("stco")
	}
	neu := make([]byte, 16+8*n)
	binary.BigEndian.PutUint32(neu[0:], uint32(len(neu)))
	copy(neu[4:], "co64")
	copy(neu[8:16], b[h.off+8:h.off+16])
	for i := 0; i < n; i++ {
		v := binary.BigEndian.Uint32(b[h.off+16+4*i:])
		binary.BigEndian.PutUint64(neu[16+8*i:], uint64(v))
	}
	return neu, nil
}

func replaceRange(b []byte, off, oldLen int, neu []byte) []byte {
	delta := len(neu) - oldLen
	if delta != 0 {
		for _, h := range scanBoxes(b) {
			if h.off >= off || off >= h.off+h.size {
				continue
			}
			if h.hdr == 16 {
				v := binary.BigEndian.Uint64(b[h.off+8:])
				binary.BigEndian.PutUint64(b[h.off+8:], v+uint64(delta))
				continue
			}
			v := binary.BigEndian.Uint32(b[h.off:])
			if v == 0 || v == 1 {
				continue
			}
			binary.BigEndian.PutUint32(b[h.off:], v+uint32(delta))
		}
	}
	out := make([]byte, 0, len(b)+delta)
	out = append(out, b[:off]...)
	out = append(out, neu...)
	out = append(out, b[off+oldLen:]...)
	if delta != 0 {
		addAbs(out, int64(off+oldLen), int64(delta))
	}
	return out
}

func stcoPastEOF(b []byte) ([]byte, error) {
	out := append([]byte{}, b...)
	found := 0
	for _, h := range scanBoxes(out) {
		if h.typ != "stco" || h.size < 16 {
			continue
		}
		n := int(binary.BigEndian.Uint32(out[h.off+12:]))
		if n < 2 {
			return nil, errMissing("stco entries")
		}
		for i := n - 2; i < n; i++ {
			binary.BigEndian.PutUint32(out[h.off+16+4*i:], 0xFFFFFFF0)
		}
		found++
	}
	if found < 2 {
		return nil, errMissing("stco")
	}
	return out, nil
}

type missingBox string

func (e missingBox) Error() string { return "missing " + string(e) }

func errMissing(name string) error { return missingBox(name) }
