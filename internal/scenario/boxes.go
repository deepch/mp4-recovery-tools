package scenario

import (
	"bytes"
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

func visualEntry(typ string) bool {
	switch typ {
	case "avc1", "avc3", "hvc1", "hev1", "encv":
		return true
	default:
		return false
	}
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
			switch typ {
			case "stsd":
				child = pos + hdr + 8
			case "avc1", "avc3", "hvc1", "hev1", "encv":
				child = pos + hdr + 78
			}
			if (descendBox[typ] || visualEntry(typ)) && child < pos+sz {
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
	out := append([]byte{}, b...)
	h, ok := findType(out, "moov")
	if !ok {
		return nil, errMissing("moov")
	}
	payload := make([]byte, 24)
	for i := 0; i < 16; i++ {
		payload[4+i] = 1
	}
	return insertAt(out, h.off+h.hdr, box("pssh", payload)), nil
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

// insertGap splices extra at a box boundary. A box that ends at that
// boundary is not grown.
func insertGap(b []byte, at int, extra []byte) []byte {
	return insertBytes(b, at, extra, int64(at))
}

// insertInside splices extra into a sample. Offsets that point at the
// sample stay put; later offsets move.
func insertInside(b []byte, at int, extra []byte) []byte {
	return insertBytes(b, at, extra, int64(at)+1)
}

func insertBytes(b []byte, at int, extra []byte, shiftMin int64) []byte {
	delta := len(extra)
	for _, h := range scanBoxes(b) {
		if h.off < at && at < h.off+h.size {
			growBox(b, h, delta)
		}
	}
	out := make([]byte, 0, len(b)+delta)
	out = append(out, b[:at]...)
	out = append(out, extra...)
	out = append(out, b[at:]...)
	addAbs(out, shiftMin, int64(delta))
	return out
}

func growBox(b []byte, h hit, delta int) {
	if h.hdr == 16 {
		v := binary.BigEndian.Uint64(b[h.off+8:])
		binary.BigEndian.PutUint64(b[h.off+8:], v+uint64(delta))
		return
	}
	v := binary.BigEndian.Uint32(b[h.off:])
	if v == 0 || v == 1 {
		return
	}
	binary.BigEndian.PutUint32(b[h.off:], v+uint32(delta))
}

func dropFtyp(b []byte) ([]byte, error) {
	h, ok := findType(b, "ftyp")
	if !ok {
		return nil, errMissing("ftyp")
	}
	return replaceRange(b, h.off, h.size, nil), nil
}

func trimFtyp(b []byte, keep int) ([]byte, error) {
	h, ok := findType(b, "ftyp")
	if !ok || keep < 8 || keep > h.size {
		return nil, errMissing("ftyp")
	}
	neu := append([]byte{}, b[h.off:h.off+keep]...)
	binary.BigEndian.PutUint32(neu[:4], uint32(keep))
	return replaceRange(b, h.off, h.size, neu), nil
}

func zeroFtypBrand(b []byte) ([]byte, error) {
	out := append([]byte{}, b...)
	h, ok := findType(out, "ftyp")
	if !ok || h.size < 12 {
		return nil, errMissing("ftyp")
	}
	for i := h.off + 8; i < h.off+h.size; i++ {
		out[i] = 0
	}
	return out, nil
}

func moovWithShiftedOffsets(b []byte) ([]byte, error) {
	h, ok := findType(b, "moov")
	if !ok {
		return nil, errMissing("moov")
	}
	dup := append([]byte{}, b[h.off:h.off+h.size]...)
	for _, c := range scanBoxes(dup) {
		if c.typ != "stco" || c.size < 16 {
			continue
		}
		n := int(binary.BigEndian.Uint32(dup[c.off+12:]))
		for i := 0; i < n; i++ {
			at := c.off + 16 + 4*i
			if at+4 > len(dup) {
				break
			}
			v := binary.BigEndian.Uint32(dup[at:])
			binary.BigEndian.PutUint32(dup[at:], v+0x100000)
		}
	}
	out := make([]byte, 0, len(b)+len(dup))
	out = append(out, b...)
	out = append(out, dup...)
	return out, nil
}

func zeroVideoDurations(b []byte) ([]byte, error) {
	out := append([]byte{}, b...)
	h, ok := videoBox(out, "stts")
	if !ok || h.size < 20 {
		return nil, errMissing("stts")
	}
	n := int(binary.BigEndian.Uint32(out[h.off+12:]))
	if n < 1 || h.off+16+8*n > h.off+h.size {
		return nil, errMissing("stts")
	}
	for i := 0; i < n; i++ {
		binary.BigEndian.PutUint32(out[h.off+20+8*i:], 0)
	}
	return out, nil
}

func insertFreePayload(b []byte, n int) ([]byte, error) {
	h, ok := findType(b, "ftyp")
	if !ok {
		return nil, errMissing("ftyp")
	}
	body := make([]byte, n)
	return insertGap(b, h.off+h.size, box("free", body)), nil
}

func dropAVCCPrepend(b []byte) ([]byte, error) {
	b = append([]byte{}, b...)
	h, ok := findType(b, "avcC")
	if !ok {
		return nil, errMissing("avcC")
	}
	payload := append([]byte{}, b[h.off+h.hdr:h.off+h.size]...)
	sps, pps, err := spsPPS(payload)
	if err != nil {
		return nil, err
	}
	out := replaceRange(b, h.off, h.size, nil)
	sampleAt, stsz, ok := firstVideoSample(out)
	if !ok {
		return nil, errMissing("sample")
	}
	extra := append(avccNAL(sps), avccNAL(pps)...)
	out = insertInside(out, sampleAt, extra)
	if stsz.off+24 > len(out) {
		return nil, errMissing("stsz")
	}
	if binary.BigEndian.Uint32(out[stsz.off+12:]) != 0 {
		return nil, errMissing("stsz table")
	}
	sz := binary.BigEndian.Uint32(out[stsz.off+20:])
	binary.BigEndian.PutUint32(out[stsz.off+20:], sz+uint32(len(extra)))
	return out, nil
}

func videoBox(b []byte, typ string) (hit, bool) {
	trak, ok := videoTrak(b)
	if !ok {
		return hit{}, false
	}
	for _, h := range scanBoxes(b) {
		if h.typ == typ && h.off >= trak.off && h.off < trak.off+trak.size {
			return h, true
		}
	}
	return hit{}, false
}

func videoTrak(b []byte) (hit, bool) {
	for _, h := range scanBoxes(b) {
		if h.typ != "trak" {
			continue
		}
		for _, c := range scanBoxes(b) {
			if c.typ == "vmhd" && c.off >= h.off && c.off < h.off+h.size {
				return h, true
			}
		}
	}
	return hit{}, false
}

func audioTrak(b []byte) (hit, bool) {
	for _, h := range scanBoxes(b) {
		if h.typ != "trak" {
			continue
		}
		for _, c := range scanBoxes(b) {
			if c.typ == "smhd" && c.off >= h.off && c.off < h.off+h.size {
				return h, true
			}
		}
	}
	return hit{}, false
}

func firstVideoSample(b []byte) (int, hit, bool) {
	stco, ok := videoBox(b, "stco")
	stsz, szOK := videoBox(b, "stsz")
	if !ok || !szOK || stco.size < 20 || stsz.size < 24 {
		return 0, hit{}, false
	}
	if binary.BigEndian.Uint32(b[stco.off+12:]) < 1 {
		return 0, hit{}, false
	}
	off := int(binary.BigEndian.Uint32(b[stco.off+16:]))
	return off, stsz, true
}

func moovLast(b []byte) ([]byte, error) {
	f := boxSlice(b, "ftyp")
	m := boxSlice(b, "mdat")
	o := boxSlice(b, "moov")
	if f == nil || m == nil || o == nil {
		return nil, errMissing("boxes")
	}
	mdat, ok := findType(b, "mdat")
	if !ok {
		return nil, errMissing("mdat")
	}
	out := make([]byte, 0, len(f)+len(m)+len(o))
	out = append(out, f...)
	out = append(out, m...)
	out = append(out, o...)
	delta := int64(len(f)+mdat.hdr) - int64(mdat.off+mdat.hdr)
	addAbs(out, 0, delta)
	return out, nil
}

func setTopSize(b []byte, typ string, size uint32) ([]byte, error) {
	out := append([]byte{}, b...)
	h, ok := findType(out, typ)
	if !ok || h.hdr != 8 {
		return nil, errMissing(typ)
	}
	binary.BigEndian.PutUint32(out[h.off:], size)
	return out, nil
}

func gapBeforeVideoTrak(b, extra []byte) ([]byte, int, error) {
	src := append([]byte{}, b...)
	trak, ok := videoTrak(src)
	if !ok {
		return nil, 0, errMissing("trak")
	}
	type chunkBox struct {
		off  int
		co64 bool
		n    int
	}
	var chunks []chunkBox
	for _, h := range scanBoxes(src) {
		if (h.typ != "stco" && h.typ != "co64") || h.size < 16 {
			continue
		}
		chunks = append(chunks, chunkBox{
			off: h.off, co64: h.typ == "co64", n: int(binary.BigEndian.Uint32(src[h.off+12:])),
		})
	}
	if len(chunks) == 0 {
		return nil, 0, errMissing("stco")
	}
	// insertGap shifts chunk offsets only when it can still see stco after the
	// splice. A gap inside moov hides those tables from that scan, so the
	// positions are recorded first and adjusted here.
	out := insertGap(src, trak.off, extra)
	delta := len(extra)
	for _, h := range chunks {
		off := h.off
		if off >= trak.off {
			off += delta
		}
		for i := 0; i < h.n; i++ {
			if h.co64 {
				at := off + 16 + 8*i
				if at+8 > len(out) {
					return nil, 0, errMissing("co64")
				}
				v := binary.BigEndian.Uint64(out[at:])
				binary.BigEndian.PutUint64(out[at:], v+uint64(delta))
				continue
			}
			at := off + 16 + 4*i
			if at+4 > len(out) {
				return nil, 0, errMissing("stco")
			}
			v := binary.BigEndian.Uint32(out[at:])
			binary.BigEndian.PutUint32(out[at:], v+uint32(delta))
		}
	}
	return out, trak.off, nil
}

// inflateVideoStts grows the video stts size field without moving the next table.
func inflateVideoStts(b []byte, extra int) ([]byte, error) {
	h, ok := videoBox(b, "stts")
	if !ok || h.hdr != 8 || extra < 1 {
		return nil, errMissing("stts")
	}
	out := append([]byte{}, b...)
	binary.BigEndian.PutUint32(out[h.off:], uint32(h.size+extra))
	return out, nil
}

// hugeVideoStts splits the single video duration row so the last sample is huge.
func hugeVideoStts(b []byte) ([]byte, error) {
	h, ok := videoBox(b, "stts")
	if !ok || h.size < 24 || binary.BigEndian.Uint32(b[h.off+12:]) != 1 {
		return nil, errMissing("stts")
	}
	count := binary.BigEndian.Uint32(b[h.off+16:])
	dur := binary.BigEndian.Uint32(b[h.off+20:])
	if count < 2 || dur == 0 {
		return nil, errMissing("stts row")
	}
	neu := make([]byte, 32)
	binary.BigEndian.PutUint32(neu[:4], 32)
	copy(neu[4:8], "stts")
	binary.BigEndian.PutUint32(neu[12:], 2)
	binary.BigEndian.PutUint32(neu[16:], count-1)
	binary.BigEndian.PutUint32(neu[20:], dur)
	binary.BigEndian.PutUint32(neu[24:], 1)
	binary.BigEndian.PutUint32(neu[28:], 0x00100000)
	return replaceRange(append([]byte{}, b...), h.off, h.size, neu), nil
}

// shortVideoStts lowers the single video stts count and leaves the duration.
func shortVideoStts(b []byte, keep uint32) ([]byte, error) {
	h, ok := videoBox(b, "stts")
	if !ok || h.size < 24 || binary.BigEndian.Uint32(b[h.off+12:]) != 1 {
		return nil, errMissing("stts")
	}
	if keep == 0 || keep >= binary.BigEndian.Uint32(b[h.off+16:]) {
		return nil, errMissing("stts count")
	}
	out := append([]byte{}, b...)
	binary.BigEndian.PutUint32(out[h.off+16:], keep)
	return out, nil
}

func patchVideoCtts(b []byte, count, offset uint32) ([]byte, error) {
	out := append([]byte{}, b...)
	h, ok := videoBox(out, "ctts")
	if !ok || h.size < 24 {
		return nil, errMissing("ctts")
	}
	if binary.BigEndian.Uint32(out[h.off+12:]) != 1 {
		return nil, errMissing("ctts")
	}
	out[h.off+8] = 0
	binary.BigEndian.PutUint32(out[h.off+16:], count)
	binary.BigEndian.PutUint32(out[h.off+20:], offset)
	return out, nil
}

func setVideoStss(b []byte, v uint32) ([]byte, error) {
	out := append([]byte{}, b...)
	h, ok := videoBox(out, "stss")
	if !ok || h.size < 20 {
		return nil, errMissing("stss")
	}
	if binary.BigEndian.Uint32(out[h.off+12:]) != 1 {
		return nil, errMissing("stss")
	}
	binary.BigEndian.PutUint32(out[h.off+16:], v)
	return out, nil
}

func patchFirstVideoStsc(b []byte) ([]byte, error) {
	out := append([]byte{}, b...)
	h, ok := videoBox(out, "stsc")
	if !ok || h.size < 28 {
		return nil, errMissing("stsc")
	}
	binary.BigEndian.PutUint32(out[h.off+16:], 5)
	binary.BigEndian.PutUint32(out[h.off+20:], 0)
	binary.BigEndian.PutUint32(out[h.off+24:], 0)
	return out, nil
}

func constantVideoStsz(b []byte) ([]byte, error) {
	b = append([]byte{}, b...)
	h, ok := videoBox(b, "stsz")
	if !ok || h.size < 24 {
		return nil, errMissing("stsz")
	}
	if binary.BigEndian.Uint32(b[h.off+12:]) != 0 {
		return nil, errMissing("stsz")
	}
	count := binary.BigEndian.Uint32(b[h.off+16:])
	neu := make([]byte, 20)
	binary.BigEndian.PutUint32(neu[0:], 20)
	copy(neu[4:], "stsz")
	copy(neu[8:12], b[h.off+8:h.off+12])
	binary.BigEndian.PutUint32(neu[12:], 1)
	binary.BigEndian.PutUint32(neu[16:], count)
	return replaceRange(b, h.off, h.size, neu), nil
}

func setMovieDurations(b []byte, dur uint32) ([]byte, error) {
	out := append([]byte{}, b...)
	n := 0
	for _, h := range scanBoxes(out) {
		switch h.typ {
		case "mvhd":
			if err := putDuration(out, h, 24, dur); err != nil {
				return nil, err
			}
			n++
		case "tkhd":
			if err := putDuration(out, h, 28, dur); err != nil {
				return nil, err
			}
			n++
		}
	}
	if n < 3 {
		return nil, errMissing("duration")
	}
	return out, nil
}

func putDuration(b []byte, h hit, field int, dur uint32) error {
	if h.off+8 >= len(b) || b[h.off+8] != 0 {
		return errMissing(h.typ)
	}
	at := h.off + field
	if at+4 > h.off+h.size || at+4 > len(b) {
		return errMissing(h.typ)
	}
	binary.BigEndian.PutUint32(b[at:], dur)
	return nil
}

func dropTrak(b []byte, video bool) ([]byte, error) {
	b = append([]byte{}, b...)
	var h hit
	var ok bool
	if video {
		h, ok = videoTrak(b)
	} else {
		h, ok = audioTrak(b)
	}
	if !ok {
		return nil, errMissing("trak")
	}
	return replaceRange(b, h.off, h.size, nil), nil
}

func findEsds(b []byte) (hit, bool) {
	trak, ok := audioTrak(b)
	if !ok || trak.off+trak.size > len(b) {
		return hit{}, false
	}
	region := b[trak.off : trak.off+trak.size]
	rel := 0
	for {
		i := bytes.Index(region[rel:], []byte("esds"))
		if i < 0 {
			return hit{}, false
		}
		at := rel + i
		if at >= 4 {
			sz := int(binary.BigEndian.Uint32(region[at-4:]))
			off := trak.off + at - 4
			if sz >= 8 && off >= trak.off && off+sz <= trak.off+trak.size {
				return hit{off: off, size: sz, hdr: 8, typ: "esds"}, true
			}
		}
		rel = at + 4
	}
}

func dropEsds(b []byte) ([]byte, error) {
	b = append([]byte{}, b...)
	h, ok := findEsds(b)
	if !ok {
		return nil, errMissing("esds")
	}
	return replaceRange(b, h.off, h.size, nil), nil
}

func dropMdat(b []byte) ([]byte, error) {
	b = append([]byte{}, b...)
	h, ok := findType(b, "mdat")
	if !ok {
		return nil, errMissing("mdat")
	}
	return replaceRange(b, h.off, h.size, nil), nil
}

type missingBox string

func (e missingBox) Error() string { return "missing " + string(e) }

func errMissing(name string) error { return missingBox(name) }
