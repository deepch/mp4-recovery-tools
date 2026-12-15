package boxtree

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/deepch/mp4-recovery-tools/internal/report"
)

// resyncParent is a movie container whose children are searched one byte at a
// time after a bad header. free and skip stay on the aligned walk.
func resyncParent(parent string) bool {
	switch parent {
	case "moov", "trak", "mdia", "minf", "stbl", "dinf", "edts", "mvex", "moof", "traf", "udta":
		return true
	default:
		return false
	}
}

func knownChild(parent string, fourcc [4]byte) bool {
	switch parent {
	case "moov":
		switch cc(fourcc) {
		case "mvhd", "trak", "mvex", "udta", "iods", "meta", "pssh", "free", "skip":
			return true
		}
	case "trak":
		switch cc(fourcc) {
		case "tkhd", "mdia", "edts", "udta", "tref", "meta":
			return true
		}
	case "mdia":
		switch cc(fourcc) {
		case "mdhd", "hdlr", "minf", "elng":
			return true
		}
	case "minf":
		switch cc(fourcc) {
		case "vmhd", "smhd", "hmhd", "nmhd", "sthd", "dinf", "stbl", "hdlr":
			return true
		}
	case "stbl":
		switch cc(fourcc) {
		case "stsd", "stts", "ctts", "stss", "stsc", "stsz", "stz2", "stco", "co64":
			return true
		}
	case "dinf":
		return cc(fourcc) == "dref"
	case "edts":
		return cc(fourcc) == "elst"
	case "mvex":
		switch cc(fourcc) {
		case "mehd", "trex", "trep":
			return true
		}
	case "moof":
		switch cc(fourcc) {
		case "mfhd", "traf", "udta":
			return true
		}
	case "traf":
		switch cc(fourcc) {
		case "tfhd", "tfdt", "trun", "sdtp", "saiz", "saio", "senc", "uuid", "sbgp", "sgpd":
			return true
		}
	case "udta":
		switch cc(fourcc) {
		case "meta", "cprt", "hnti", "free", "skip":
			return true
		}
	}
	return false
}

// fitsParent is true when the header can sit inside the parent.
// A size of 0 means "through the end of the parent" and is left to the
// existing size-0 path. A size past the parent is not a fit.
func fitsParent(h header, pos, end int64) bool {
	if h.size == 0 {
		return true
	}
	if h.size < int64(h.hdr) || pos < 0 || h.size > end-pos {
		return false
	}
	return true
}

// boundaryMeets is true when the declared end is the parent end or a header
// that fits in the parent starts there. An unknown type counts. A size that
// merely lands on printable bytes inside the next box does not count.
// The walk uses this on an aligned child so a healthy file is not searched
// one byte at a time.
func boundaryMeets(r io.ReaderAt, pos, end int64, h header) bool {
	if h.size == 0 {
		return true
	}
	if !headerFits(h, pos, end) {
		return false
	}
	next := pos + h.size
	if next == end {
		return true
	}
	return headerFitsAt(r, next, end)
}

// knownLanding accepts a header found while sliding. The type has to be a
// known child, and the declared size has to land on the next header or on
// the parent end. A size of 0 does not count. A large size is not rejected.
func knownLanding(r io.ReaderAt, parent string, pos, end int64, ok bool, h header) bool {
	if !ok || !knownChild(parent, h.four) {
		return false
	}
	if cc(h.four) == "moov" && !hasMvhd(r, pos, h) {
		return false
	}
	if h.size == 0 || !headerFits(h, pos, end) {
		return false
	}
	next := pos + h.size
	if next == end {
		return true
	}
	return headerFitsAt(r, next, end)
}

func headerFits(h header, pos, end int64) bool {
	if h.hdr < 8 || h.size < int64(h.hdr) || pos < 0 || h.size > end-pos {
		return false
	}
	return true
}

// headerFitsAt is a header whose size stays inside the parent.
// Size 0 reaches the parent end, so it counts. A size past the parent does not.
func headerFitsAt(r io.ReaderAt, pos, end int64) bool {
	h, ok := readHeader(r, pos, end)
	if !ok {
		return false
	}
	if h.size == 0 {
		return true
	}
	return headerFits(h, pos, end)
}

// landingInside reports the first known child that starts strictly inside the
// declared span and itself lands on a real header. The search uses the parent
// end, so a table that sticks out of this box but still fits the parent counts.
func landingInside(r io.ReaderAt, parent string, pos, end int64, h header) (int64, bool) {
	if h.size <= int64(h.hdr) {
		return 0, false
	}
	start := pos + int64(h.hdr)
	declaredEnd := pos + h.size
	if declaredEnd > end {
		declaredEnd = end
	}
	off := scanHeaders(r, start, end, func(at int64, cand header) bool {
		if at <= start || at >= declaredEnd {
			return false
		}
		return knownLanding(r, parent, at, end, true, cand)
	})
	if off <= start {
		return 0, false
	}
	return off, true
}

func (t *Tree) noteResync(offset, gap int64, opt Options) error {
	if err := t.warn(report.WarnResync, offset, opt); err != nil {
		return err
	}
	if len(t.Warnings) == 0 {
		return nil
	}
	w := &t.Warnings[len(t.Warnings)-1]
	if w.Code == report.WarnResync && w.Detail == "" {
		w.Detail = fmt.Sprintf("offset %d, gap %d", offset, gap)
	}
	return nil
}

// boxBytes is the buffer passed to Unmarshal. A container whose children
// already cover its body is copied as stored. A gap or a clipped child is
// rebuilt from the children so the bytes after the damage are still parsed.
func boxBytes(r io.ReaderAt, n *Node) ([]byte, error) {
	if n == nil || n.Actual < 8 {
		return nil, io.ErrUnexpectedEOF
	}
	if spansClean(n) || !isContainer(n.FourCC) || len(n.Children) == 0 {
		b, err := readSpan(r, n.Offset, n.Actual)
		if err != nil {
			return nil, err
		}
		rewriteSize(b)
		return b, nil
	}
	return compactBox(r, n)
}

func spansClean(n *Node) bool {
	if n == nil || !isContainer(n.FourCC) || len(n.Children) == 0 {
		return true
	}
	pos := n.Offset + int64(n.HeaderLen)
	for _, c := range n.Children {
		if c == nil || c.Offset != pos || c.Actual != c.Declared || c.Truncated || c.Err != "" {
			return false
		}
		if !spansClean(c) {
			return false
		}
		pos += c.Actual
	}
	return pos == n.Offset+n.Actual
}

func compactBox(r io.ReaderAt, n *Node) ([]byte, error) {
	var body []byte
	for _, c := range n.Children {
		b, err := boxBytes(r, c)
		if err != nil {
			return nil, err
		}
		body = append(body, b...)
	}
	hdr := n.HeaderLen
	if hdr != 16 {
		hdr = 8
	}
	if int64(hdr)+int64(len(body)) > maxTypedBox {
		return nil, io.ErrUnexpectedEOF
	}
	out := make([]byte, hdr+len(body))
	copy(out[4:8], n.FourCC[:])
	copy(out[hdr:], body)
	if hdr == 16 {
		binary.BigEndian.PutUint32(out[:4], 1)
		binary.BigEndian.PutUint64(out[8:16], uint64(len(out)))
		return out, nil
	}
	binary.BigEndian.PutUint32(out[:4], uint32(len(out)))
	return out, nil
}

// rewriteSize fixes a 32-bit size that was clipped back to the bytes kept.
// A size of 0 or 1 is left alone: 0 runs to the parent, and 1 is a largesize.
func rewriteSize(b []byte) {
	if len(b) < 8 || len(b) > 0xFFFFFFFF {
		return
	}
	sz := binary.BigEndian.Uint32(b[:4])
	if sz == 0 || sz == 1 || int(sz) == len(b) {
		return
	}
	binary.BigEndian.PutUint32(b[:4], uint32(len(b)))
}
