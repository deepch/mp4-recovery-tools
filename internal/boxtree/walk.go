// Package boxtree walks an ISO BMFF file without loading mdat bodies.
package boxtree

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/deepch/mp4-recovery-tools/internal/identify"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

const (
	// maxDepth stops a container nest. A real movie fits in about fifteen levels.
	maxDepth = 32
	// maxSibling stops one level. Boxes past the limit are not read.
	maxSibling  = 10000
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
	Major         string
	Brands        []string
	ImageBrand    string
	TailTruncated bool
	UUIDs         [][]byte
	// Overlaps are top-level boxes whose declared end runs past the next
	// real header. Amount is that declared end minus the header.
	Overlaps []Overlap
}

// Overlap is one top-level box whose declared size covers the next header.
// Offset is the box. Next is the header it runs into. Amount is the overlap.
type Overlap struct {
	Offset int64
	Next   int64
	Amount int64
}

// Walk reads headers from r. Top-level headers come from mp4io.ScanBoxes.
// Nested boxes are read in this package. The walk does not stop at the first
// bad box, and it does not read an mdat body into memory.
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
	root, err := t.walk(r, 0, end, 1, "", opt)
	if err != nil {
		return t, err
	}
	t.Root = root
	t.classify()
	if err := t.parseTyped(r); err != nil {
		return t, err
	}
	t.noteTail(r, size)
	t.noteFree()
	t.noteBrand(r)
	t.noteUUID(r)
	t.noteUnknown()
	t.noteDuration()
	return t, nil
}

func (t *Tree) warn(code string, offset int64, opt Options) error {
	t.Warnings = append(t.Warnings, report.Warning{Code: code, Offset: offset})
	if opt.Strict && (code == report.WarnBadBoxSize || code == report.WarnResync) {
		return report.Errorf(report.ErrInconsistent, "%s at %d", code, offset)
	}
	return nil
}

func (t *Tree) warnClip(offset, declared, actual int64, opt Options) error {
	if err := t.warn(report.WarnBadBoxSize, offset, opt); err != nil {
		return err
	}
	t.noteClip(declared, actual)
	return nil
}

func (t *Tree) noteClip(declared, actual int64) {
	if len(t.Warnings) == 0 {
		return
	}
	w := &t.Warnings[len(t.Warnings)-1]
	if w.Code != report.WarnBadBoxSize || w.Detail != "" {
		return
	}
	w.Detail = fmt.Sprintf("declared %d, actual %d", declared, actual)
}

func (t *Tree) noteLimit(detail string) {
	if len(t.Warnings) == 0 {
		return
	}
	w := &t.Warnings[len(t.Warnings)-1]
	if w.Code == report.WarnBoxTooDeep && w.Detail == "" {
		w.Detail = detail
	}
}

func (t *Tree) walk(r io.ReaderAt, start, end int64, depth int, parent string, opt Options) ([]*Node, error) {
	var nodes []*Node
	var tops topCursor
	pos := start
	gap := int64(-1)
	top := parent == ""
	recover := resyncParent(parent)
	for pos+8 <= end {
		if len(nodes) >= maxSibling {
			if err := t.warn(report.WarnBoxTooDeep, pos, opt); err != nil {
				return nodes, err
			}
			t.noteLimit("too wide")
			break
		}
		var h header
		var ok bool
		if top {
			h, ok = tops.next(r, pos, end)
		} else {
			h, ok = readHeader(r, pos, end)
		}
		// A zeroed type whose size lands on the next header is still media.
		// The search starts only on an aligned failure, not inside a sample.
		if top && !ok && gap < 0 {
			if alt, yes := zeroTypeMedia(r, pos, end); yes {
				h = alt
				ok = true
			}
		}
		clip := int64(-1)
		if recover {
			if gap >= 0 {
				if !knownLanding(r, parent, pos, end, ok, h) {
					if opt.Strict {
						if err := t.warn(report.WarnResync, gap, opt); err != nil {
							return nodes, err
						}
					}
					pos++
					continue
				}
				if err := t.noteResync(gap, pos-gap, opt); err != nil {
					return nodes, err
				}
				gap = -1
			} else if !ok || !fitsParent(h, pos, end) {
				gap = pos
				if opt.Strict {
					if err := t.warn(report.WarnResync, gap, opt); err != nil {
						return nodes, err
					}
				}
				pos++
				continue
			} else if h.size != 0 && !boundaryMeets(r, pos, end, h) {
				if next, found := landingInside(r, parent, pos, end, h); found {
					clip = next
				}
			}
		} else if !ok {
			if !top {
				if err := t.warn(report.WarnBadBoxSize, pos, opt); err != nil {
					return nodes, err
				}
				break
			}
			// Bytes after the last real box are a tail, not a hole in the middle.
			if len(nodes) > 0 && findKnown(r, pos, end) < 0 {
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
			t.noteLimit("depth was cut")
			nodes = append(nodes, n)
			t.note(n)
			pos += n.Actual
			continue
		}
		switch {
		case h.size == 0:
			cand := findPlausible(r, pos+int64(h.hdr), end)
			if cand < 0 {
				n.Declared = end - pos
				n.Actual = n.Declared
			} else {
				// The size field stays 0 on disk. Declared matches the repaired
				// span so a moov that ends on the next real box can still be read.
				n.Actual = cand - pos
				n.Declared = n.Actual
				if err := t.warn(report.WarnBadBoxSize, pos, opt); err != nil {
					return nodes, err
				}
				t.Warnings = append(t.Warnings, report.Warning{
					Code:   report.WarnBoxSizeZero,
					Offset: pos,
					Detail: fmt.Sprintf("declared 0, found %d", n.Actual),
				})
			}
		case h.over:
			if top {
				cand := findRecovery(r, pos+int64(h.hdr), end)
				if cand > pos {
					n.Actual = cand - pos
					n.Err = report.WarnBadBoxSize
					if err := t.warnClip(pos, h.size, n.Actual, opt); err != nil {
						return nodes, err
					}
				} else {
					n.Actual = end - pos
					n.Truncated = true
					n.Err = report.WarnBadBoxSize
					if err := t.warnClip(pos, h.size, n.Actual, opt); err != nil {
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
				if err := t.warnClip(pos, h.size, n.Actual, opt); err != nil {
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
			if clip >= 0 {
				n.Actual = clip - pos
				if err := t.warnClip(pos, h.size, n.Actual, opt); err != nil {
					return nodes, err
				}
			} else if top {
				if err := t.correctSize(r, n, h, pos, end); err != nil {
					return nodes, err
				}
			}
		}
		if n.Actual < int64(n.HeaderLen) {
			n.Actual = int64(n.HeaderLen)
		}
		if top && cc(n.FourCC) == "moov" {
			t.stretchMoov(r, n, end)
		}
		if cc(h.four) == "uuid" && n.Actual >= int64(n.HeaderLen)+16 {
			var id [16]byte
			if _, err := r.ReadAt(id[:], pos+int64(n.HeaderLen)); err == nil {
				n.UUID = &id
			}
		}
		if descend(r, n) && n.Err != report.WarnBoxTooDeep && n.Actual > int64(n.HeaderLen) {
			kids, err := t.walk(r, pos+int64(n.HeaderLen), pos+n.Actual, depth+1, cc(n.FourCC), opt)
			if err != nil {
				return nodes, err
			}
			n.Children = kids
		}
		nodes = append(nodes, n)
		t.note(n)
		pos += n.Actual
	}
	if recover && gap >= 0 {
		if err := t.noteResync(gap, end-gap, opt); err != nil {
			return nodes, err
		}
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
	t.captureBrands(r)
	t.chooseMoov(r)
	for _, n := range t.Moof {
		fr := Frag{Node: n}
		if !complete(n) {
			fr.Err = report.Errorf(report.WarnFragmentTruncated, "incomplete moof")
			t.warnFrag(n, fmt.Sprintf("fragment %d cut_offset %d", moofSeq(r, n), n.Offset+n.Actual))
			t.Frags = append(t.Frags, fr)
			continue
		}
		b, err := boxBytes(r, n)
		if err != nil {
			fr.Err = err
			t.warnFrag(n, fmt.Sprintf("fragment %d cut_offset %d", moofSeq(r, n), n.Offset+n.Actual))
			t.Frags = append(t.Frags, fr)
			continue
		}
		clamped := clampMoof(b)
		mf, err := unmarshalMoof(b, int(n.Offset))
		if err != nil {
			fr.Err = err
			detail := fmt.Sprintf("fragment %d cut_offset %d", mfhdSeq(b), n.Offset+n.Actual)
			if clamped {
				detail = fmt.Sprintf("fragment %d sample_count", mfhdSeq(b))
			}
			t.warnFrag(n, detail)
		} else {
			fr.Movie = mf
			if clamped {
				seq := mfhdSeq(b)
				if mf.Header != nil {
					seq = mf.Header.Seqnum
				}
				t.warnFrag(n, fmt.Sprintf("fragment %d sample_count", seq))
			}
		}
		t.Frags = append(t.Frags, fr)
	}
	return nil
}

func (t *Tree) warnFrag(n *Node, detail string) {
	t.Warnings = append(t.Warnings, report.Warning{
		Code:   report.WarnFragmentTruncated,
		Offset: n.Offset,
		Detail: detail,
	})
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

// topCursor reads one top-level range with mp4io.ScanBoxes.
// ScanBoxes starts at offset 0, so the cursor shifts the reader.
// A span this walk clips is dropped, and the next header is read again.
// Nested boxes do not use the cursor.
type topCursor struct {
	base  int64
	spans []mp4io.BoxSpan
	i     int
	live  bool
}

func (c *topCursor) next(r io.ReaderAt, pos, end int64) (header, bool) {
	if c.live && c.i < len(c.spans) {
		sp := c.spans[c.i]
		if c.base+sp.Offset == pos {
			c.i++
			h, ok := headerFromSpan(sp)
			if !ok {
				c.live = false
			}
			return h, ok
		}
	}
	if pos < 0 || pos > end || end-pos < 8 {
		return header{}, false
	}
	spans, err := mp4io.ScanBoxes(atOffset{r: r, base: pos}, end-pos)
	c.base = pos
	c.spans = nil
	c.i = 0
	c.live = false
	if err != nil && len(spans) == 0 {
		// A size below 8 or a short read is not a box. The caller moves one byte.
		return header{}, false
	}
	if len(spans) == 0 || spans[0].Offset != 0 {
		return header{}, false
	}
	// When err is set, spans are the headers before the failing one.
	// Those headers stay. The walk reads the gap again on the next call.
	c.spans = spans
	c.live = true
	c.i = 1
	h, ok := headerFromSpan(spans[0])
	if !ok {
		c.live = false
		return header{}, false
	}
	return h, true
}

func headerFromSpan(sp mp4io.BoxSpan) (header, bool) {
	if sp.HeaderOnly || sp.HeaderSize < 8 {
		return header{}, false
	}
	fourcc := fourFromTag(sp.Tag)
	if !printable(fourcc) {
		return header{}, false
	}
	h := header{four: fourcc, hdr: sp.HeaderSize, over: sp.Truncated}
	if sp.SizeIsEOF {
		h.size = 0
		return h, true
	}
	if sp.Size < int64(sp.HeaderSize) {
		return header{}, false
	}
	h.size = sp.Size
	return h, true
}

func fourFromTag(tag mp4io.Tag) [4]byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], uint32(tag))
	return b
}

// atOffset lets ScanBoxes, which always starts at 0, read from base.
type atOffset struct {
	r    io.ReaderAt
	base int64
}

func (a atOffset) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || a.r == nil {
		return 0, io.EOF
	}
	at := a.base + off
	if at < a.base {
		return 0, io.EOF
	}
	return a.r.ReadAt(p, at)
}

// zeroTypeMedia is a top-level box whose type bytes are zero and whose size
// ends on EOF or on a known header. The payload is media.
func zeroTypeMedia(r io.ReaderAt, pos, end int64) (header, bool) {
	if pos < 0 || pos+8 > end {
		return header{}, false
	}
	var b [8]byte
	if _, err := r.ReadAt(b[:], pos); err != nil {
		return header{}, false
	}
	if b[4] != 0 || b[5] != 0 || b[6] != 0 || b[7] != 0 {
		return header{}, false
	}
	sz := int64(binary.BigEndian.Uint32(b[:4]))
	if sz < 8 || pos+sz > end {
		return header{}, false
	}
	next := pos + sz
	if next != end && !knownAt(r, next, end) {
		return header{}, false
	}
	return header{four: four("mdat"), size: sz, hdr: 8}, true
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

// descend walks movie containers. free and skip are walked only when the
// body starts with a box that fits, so a nest of free boxes stops at the
// depth limit and ordinary padding stays a leaf.
func descend(r io.ReaderAt, n *Node) bool {
	if n == nil {
		return false
	}
	if isContainer(n.FourCC) {
		return true
	}
	if cc(n.FourCC) != "free" && cc(n.FourCC) != "skip" {
		return false
	}
	body := n.Offset + int64(n.HeaderLen)
	end := n.Offset + n.Actual
	h, ok := readHeader(r, body, end)
	if !ok || h.over {
		return false
	}
	if h.size > 0 && body+h.size > end {
		return false
	}
	return true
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

// correctSize moves a top-level boundary when the size field does not meet
// the next real box. The declared size still fits in the file.
func (t *Tree) correctSize(r io.ReaderAt, n *Node, h header, pos, end int64) error {
	if h.size < int64(h.hdr) {
		return nil
	}
	next := pos + h.size
	if next >= end || headerMeets(r, next, end) {
		return nil
	}
	cand := findPlausible(r, pos+int64(h.hdr), end)
	if cand <= pos || cand == next {
		return nil
	}
	n.Actual = cand - pos
	// A declared end past the next real header is an overlap. The shift is
	// that distance. Sample bytes are not scanned for a four-character code.
	if cand < next {
		if typ, ok := headerTypeAt(r, cand, end); ok && overlapType(typ) {
			t.Overlaps = append(t.Overlaps, Overlap{
				Offset: pos,
				Next:   cand,
				Amount: next - cand,
			})
		}
	}
	t.Warnings = append(t.Warnings, report.Warning{
		Code:   report.WarnBoxSizeWrong,
		Offset: pos,
		Detail: fmt.Sprintf("declared %d, found %d", h.size, n.Actual),
	})
	return nil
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

func findPlausible(r io.ReaderAt, from, end int64) int64 {
	return scanHeaders(r, from, end, func(off int64, h header) bool {
		return plausibleHeader(r, off, end, h)
	})
}

func headerTypeAt(r io.ReaderAt, off, end int64) (string, bool) {
	h, ok := readHeader(r, off, end)
	if !ok {
		return "", false
	}
	return cc(h.four), true
}

func overlapType(typ string) bool {
	switch typ {
	case "ftyp", "free", "skip", "wide", "mdat", "moov", "moof", "mfra", "sidx":
		return true
	default:
		return false
	}
}

func knownAt(r io.ReaderAt, off, end int64) bool {
	h, ok := readHeader(r, off, end)
	if !ok {
		return false
	}
	_, ok = knownExplicit[h.four]
	return ok
}

// headerMeets is a box whose declared size lands on EOF or on another header.
// An unknown type counts when it meets that boundary. A known type counts on
// its own: the size field is then someone else's problem.
func headerMeets(r io.ReaderAt, off, end int64) bool {
	// A zeroed type whose size lands on the next header is still a box.
	// An honest neighbor must not swallow it.
	if _, ok := zeroTypeMedia(r, off, end); ok {
		return true
	}
	h, ok := readHeader(r, off, end)
	if !ok {
		return false
	}
	if _, known := knownExplicit[h.four]; known {
		return true
	}
	if h.over || h.size < int64(h.hdr) {
		return false
	}
	next := off + h.size
	if next == end {
		return true
	}
	return next < end && knownAt(r, next, end)
}

func plausibleHeader(r io.ReaderAt, off, end int64, h header) bool {
	if _, ok := knownExplicit[h.four]; !ok || h.size < int64(h.hdr) || h.over {
		return false
	}
	next := off + h.size
	if next > end {
		return false
	}
	if next < end && !knownAt(r, next, end) {
		return false
	}
	if cc(h.four) == "moov" && !hasMvhd(r, off, h) {
		return false
	}
	return true
}

func hasMvhd(r io.ReaderAt, off int64, h header) bool {
	pos := off + int64(h.hdr)
	limit := off + h.size
	for pos+8 <= limit && pos < off+int64(h.hdr)+4096 {
		ch, ok := readHeader(r, pos, limit)
		if !ok || ch.size < int64(ch.hdr) || pos+ch.size > limit {
			return false
		}
		if cc(ch.four) == "mvhd" {
			return true
		}
		pos += ch.size
	}
	return false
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
