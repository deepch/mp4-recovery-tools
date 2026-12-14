// Package boxtree walks an ISO BMFF file without loading mdat bodies.
package boxtree

import (
	"encoding/binary"
	"io"

	"github.com/deepch/mp4-recovery-tools/internal/identify"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

const (
	maxDepth    = 64
	maxTypedBox = 32 << 20
)

// Options controls a walk. Strict forbids resync and fails on a bad size.
// ScanLimit 0 reads the whole file. A smaller limit stops the top-level
// search and marks the unread tail as cut.
type Options struct {
	Strict    bool
	ScanLimit int64
}

// Node is one box. The body of a leaf is not stored.
type Node struct {
	FourCC    [4]byte
	Offset    int64
	Declared  int64
	HeaderLen int
	Actual    int64
	Truncated bool
	Err       string
	Children  []*Node
	UUID      *[16]byte
}

// Frag is one moof. Movie is set only when Unmarshal accepted the box.
type Frag struct {
	Node  *Node
	Movie *mp4io.MovieFrag
	Err   error
}

// Tree is the top-level walk. Movie is set only for a complete moov.
type Tree struct {
	Root          []*Node
	Moov          *Node
	Mdat          []*Node
	Moof          []*Node
	Warnings      []report.Warning
	Movie         *mp4io.Movie
	Frags         []Frag
	Kind          identify.Kind
	TailTruncated bool
}

// Walk reads headers from r. It does not stop at the first bad box, and it
// does not read an mdat body into memory.
func Walk(r io.ReaderAt, size int64, opt Options) (*Tree, error) {
	t := &Tree{Kind: identify.KindUnknown}
	if r == nil || size < 0 {
		return t, nil
	}
	end := size
	if opt.ScanLimit > 0 && opt.ScanLimit < size {
		end = opt.ScanLimit
		t.TailTruncated = true
	}
	root, err := t.walk(r, 0, end, 1, true, opt)
	if err != nil {
		return t, err
	}
	t.Root = root
	t.classify()
	if err := t.parseTyped(r); err != nil {
		return t, err
	}
	return t, nil
}

func (t *Tree) warn(code string, offset int64, opt Options) error {
	t.Warnings = append(t.Warnings, report.Warning{Code: code, Offset: offset})
	if opt.Strict && (code == report.WarnBadBoxSize || code == report.WarnResync) {
		return report.Errorf(report.ErrInconsistent, "%s at %d", code, offset)
	}
	return nil
}

func (t *Tree) walk(r io.ReaderAt, start, end int64, depth int, top bool, opt Options) ([]*Node, error) {
	var nodes []*Node
	pos := start
	gap := int64(-1)
	for pos+8 <= end {
		h, ok := readHeader(r, pos, end)
		if !ok {
			if !top {
				if err := t.warn(report.WarnBadBoxSize, pos, opt); err != nil {
					return nodes, err
				}
				break
			}
			if gap < 0 {
				gap = pos
			}
			if opt.Strict {
				if err := t.warn(report.WarnResync, gap, opt); err != nil {
					return nodes, err
				}
			}
			pos++
			continue
		}
		if gap >= 0 {
			if err := t.warn(report.WarnResync, gap, opt); err != nil {
				return nodes, err
			}
			gap = -1
		}
		n := &Node{
			FourCC:    h.four,
			Offset:    pos,
			Declared:  h.size,
			HeaderLen: h.hdr,
		}
		if depth > maxDepth {
			n.Err = report.WarnBoxTooDeep
			n.Actual = h.size
			if pos+n.Actual > end {
				n.Actual = end - pos
				n.Truncated = true
			}
			if n.Actual < int64(h.hdr) {
				n.Actual = int64(h.hdr)
			}
			if err := t.warn(report.WarnBoxTooDeep, pos, opt); err != nil {
				return nodes, err
			}
			nodes = append(nodes, n)
			t.note(n)
			pos += n.Actual
			continue
		}
		switch {
		case h.size == 0:
			cand := findKnown(r, pos+int64(h.hdr), end)
			if cand < 0 {
				n.Declared = end - pos
				n.Actual = n.Declared
			} else {
				n.Declared = 0
				n.Actual = cand - pos
				n.Err = report.WarnBadBoxSize
				if err := t.warn(report.WarnBadBoxSize, pos, opt); err != nil {
					return nodes, err
				}
			}
		case h.over:
			if top {
				cand := findRecovery(r, pos+int64(h.hdr), end)
				if cand > pos {
					n.Actual = cand - pos
					n.Err = report.WarnBadBoxSize
					if err := t.warn(report.WarnBadBoxSize, pos, opt); err != nil {
						return nodes, err
					}
				} else {
					n.Actual = end - pos
					n.Truncated = true
					n.Err = report.WarnBadBoxSize
					if err := t.warn(report.WarnBadBoxSize, pos, opt); err != nil {
						return nodes, err
					}
					if h.four == four("mdat") {
						if err := t.warn(report.WarnTruncatedMdat, pos, opt); err != nil {
							return nodes, err
						}
					}
				}
			} else {
				n.Actual = end - pos
				n.Truncated = true
				n.Err = report.WarnBadBoxSize
				if err := t.warn(report.WarnBadBoxSize, pos, opt); err != nil {
					return nodes, err
				}
				if h.four == four("mdat") {
					if err := t.warn(report.WarnTruncatedMdat, pos, opt); err != nil {
						return nodes, err
					}
				}
			}
		default:
			n.Actual = h.size
		}
		if n.Actual < int64(n.HeaderLen) {
			n.Actual = int64(n.HeaderLen)
		}
		if cc(h.four) == "uuid" && n.Actual >= int64(n.HeaderLen)+16 {
			var id [16]byte
			if _, err := r.ReadAt(id[:], pos+int64(n.HeaderLen)); err == nil {
				n.UUID = &id
			}
		}
		if isContainer(h.four) && n.Err != report.WarnBoxTooDeep && n.Actual > int64(n.HeaderLen) {
			kids, err := t.walk(r, pos+int64(n.HeaderLen), pos+n.Actual, depth+1, false, opt)
			if err != nil {
				return nodes, err
			}
			n.Children = kids
		}
		nodes = append(nodes, n)
		t.note(n)
		pos += n.Actual
	}
	if top && gap >= 0 {
		if err := t.warn(report.WarnResync, gap, opt); err != nil {
			return nodes, err
		}
	}
	if top && pos < end && pos+8 > end && gap < 0 && len(nodes) == 0 {
		if err := t.warn(report.WarnBadBoxSize, pos, opt); err != nil {
			return nodes, err
		}
	}
	return nodes, nil
}

func (t *Tree) note(n *Node) {
	switch cc(n.FourCC) {
	case "moov":
		if t.Moov == nil {
			t.Moov = n
		}
	case "mdat":
		t.Mdat = append(t.Mdat, n)
	case "moof":
		t.Moof = append(t.Moof, n)
	}
}

func (t *Tree) classify() {
	frag := false
	moov := false
	var walk func(*Node)
	walk = func(n *Node) {
		switch cc(n.FourCC) {
		case "moof", "styp", "mvex":
			frag = true
		case "moov":
			moov = true
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, n := range t.Root {
		walk(n)
	}
	switch {
	case frag:
		t.Kind = identify.KindFragmented
	case moov:
		t.Kind = identify.KindProgressive
	default:
		t.Kind = identify.KindUnknown
	}
}

func (t *Tree) parseTyped(r io.ReaderAt) error {
	if t.Moov == nil {
		t.Warnings = append(t.Warnings, report.Warning{Code: report.WarnMoovMissing})
	} else if complete(t.Moov) {
		b, err := readSpan(r, t.Moov.Offset, t.Moov.Actual)
		if err != nil {
			t.Warnings = append(t.Warnings, report.Warning{Code: report.WarnMoovTruncated, Offset: t.Moov.Offset})
		} else {
			m := &mp4io.Movie{}
			if _, err := m.Unmarshal(b, int(t.Moov.Offset)); err != nil {
				t.Warnings = append(t.Warnings, report.Warning{Code: report.WarnMoovTruncated, Offset: t.Moov.Offset})
			} else {
				t.Movie = m
			}
		}
	} else if t.Moov.Truncated || t.Moov.Err != "" {
		t.Warnings = append(t.Warnings, report.Warning{Code: report.WarnMoovTruncated, Offset: t.Moov.Offset})
	}
	for _, n := range t.Moof {
		fr := Frag{Node: n}
		if complete(n) {
			b, err := readSpan(r, n.Offset, n.Actual)
			if err != nil {
				fr.Err = err
				t.Warnings = append(t.Warnings, report.Warning{Code: report.WarnFragmentTruncated, Offset: n.Offset})
			} else {
				mf := &mp4io.MovieFrag{}
				if _, err := mf.Unmarshal(b, int(n.Offset)); err != nil {
					fr.Err = err
					t.Warnings = append(t.Warnings, report.Warning{Code: report.WarnFragmentTruncated, Offset: n.Offset})
				} else {
					fr.Movie = mf
				}
			}
		} else {
			fr.Err = report.Errorf(report.WarnFragmentTruncated, "incomplete moof")
			t.Warnings = append(t.Warnings, report.Warning{Code: report.WarnFragmentTruncated, Offset: n.Offset})
		}
		t.Frags = append(t.Frags, fr)
	}
	return nil
}

func complete(n *Node) bool {
	return n != nil && !n.Truncated && n.Err == "" && n.Actual == n.Declared && n.Actual > 0 && n.Actual <= maxTypedBox
}

func readSpan(r io.ReaderAt, off, n int64) ([]byte, error) {
	if n <= 0 || n > maxTypedBox {
		return nil, io.ErrUnexpectedEOF
	}
	b := make([]byte, n)
	got, err := r.ReadAt(b, off)
	if int64(got) < n {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return b, nil
}

type header struct {
	four [4]byte
	size int64
	hdr  int
	over bool
}

func readHeader(r io.ReaderAt, off, end int64) (header, bool) {
	if off < 0 || off+8 > end {
		return header{}, false
	}
	var b [16]byte
	if _, err := r.ReadAt(b[:8], off); err != nil {
		return header{}, false
	}
	var fourcc [4]byte
	copy(fourcc[:], b[4:8])
	if !printable(fourcc) {
		return header{}, false
	}
	sz := binary.BigEndian.Uint32(b[:4])
	switch sz {
	case 0:
		return header{four: fourcc, size: 0, hdr: 8}, true
	case 1:
		if off+16 > end {
			return header{}, false
		}
		if _, err := r.ReadAt(b[8:16], off+8); err != nil {
			return header{}, false
		}
		large := binary.BigEndian.Uint64(b[8:16])
		if large < 16 {
			return header{}, false
		}
		h := header{four: fourcc, size: int64(large), hdr: 16}
		if off+h.size > end {
			h.over = true
		}
		return h, true
	default:
		if sz < 8 {
			return header{}, false
		}
		h := header{four: fourcc, size: int64(sz), hdr: 8}
		if off+h.size > end {
			h.over = true
		}
		return h, true
	}
}

func printable(cc [4]byte) bool {
	for _, c := range cc {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

func four(s string) [4]byte {
	var b [4]byte
	copy(b[:], s)
	return b
}

func cc(b [4]byte) string { return string(b[:]) }

func isContainer(b [4]byte) bool {
	switch cc(b) {
	case "moov", "trak", "mdia", "minf", "stbl", "dinf", "edts", "mvex", "moof", "traf", "udta":
		return true
	default:
		return false
	}
}

var knownExplicit = map[[4]byte]struct{}{
	four("ftyp"): {}, four("moov"): {}, four("moof"): {}, four("mdat"): {},
	four("free"): {}, four("skip"): {}, four("wide"): {}, four("uuid"): {},
	four("sidx"): {}, four("styp"): {},
}

var recoveryCC = map[[4]byte]struct{}{
	four("ftyp"): {}, four("moov"): {}, four("moof"): {}, four("mdat"): {},
	four("free"): {}, four("sidx"): {},
}

// findKnown looks for a later box with an explicit size. A size of 0 does not count.
func findKnown(r io.ReaderAt, from, end int64) int64 {
	return scanHeaders(r, from, end, func(off int64, h header) bool {
		if _, ok := knownExplicit[h.four]; !ok {
			return false
		}
		return h.size >= int64(h.hdr)
	})
}

// findRecovery looks for a top-level box that ends on EOF or on another header.
func findRecovery(r io.ReaderAt, from, end int64) int64 {
	return scanHeaders(r, from, end, func(off int64, h header) bool {
		if _, ok := recoveryCC[h.four]; !ok || h.size < int64(h.hdr) {
			return false
		}
		if off+h.size == end {
			return true
		}
		if off+h.size > end {
			return false
		}
		_, ok := readHeader(r, off+h.size, end)
		return ok
	})
}

func scanHeaders(r io.ReaderAt, from, end int64, accept func(int64, header) bool) int64 {
	if from < 0 {
		from = 0
	}
	const win = 64 << 10
	buf := make([]byte, win+32)
	for base := from; base+8 <= end; {
		n := int64(len(buf))
		if base+n > end {
			n = end - base
		}
		if n < 8 {
			break
		}
		got, err := r.ReadAt(buf[:n], base)
		if int64(got) < n {
			if got < 8 {
				break
			}
			n = int64(got)
		}
		_ = err
		limit := int(n) - 8
		for i := 0; i <= limit; i++ {
			abs := base + int64(i)
			if abs < from {
				continue
			}
			h, ok := headerFrom(buf[i:n], abs, end)
			if !ok {
				continue
			}
			if accept(abs, h) {
				return abs
			}
		}
		if n < int64(len(buf)) {
			break
		}
		base += win
	}
	return -1
}

func headerFrom(b []byte, abs, end int64) (header, bool) {
	if len(b) < 8 {
		return header{}, false
	}
	var fourcc [4]byte
	copy(fourcc[:], b[4:8])
	if !printable(fourcc) {
		return header{}, false
	}
	sz := binary.BigEndian.Uint32(b[:4])
	switch sz {
	case 0:
		return header{four: fourcc, size: 0, hdr: 8}, true
	case 1:
		if len(b) < 16 {
			return header{}, false
		}
		large := binary.BigEndian.Uint64(b[8:16])
		if large < 16 {
			return header{}, false
		}
		h := header{four: fourcc, size: int64(large), hdr: 16}
		if abs+h.size > end {
			h.over = true
		}
		return h, true
	default:
		if sz < 8 {
			return header{}, false
		}
		h := header{four: fourcc, size: int64(sz), hdr: 8}
		if abs+h.size > end {
			h.over = true
		}
		return h, true
	}
}
