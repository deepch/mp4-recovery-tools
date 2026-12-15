package salvage

import (
	"encoding/binary"
	"io"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/vdk/format/mp4"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

// probeChunks is how many leading chunks are checked for a length prefix.
const probeChunks = 4

// nearbyWindow is the farthest a shared chunk delta may sit from the stored offset.
const nearbyWindow = 4096

// sampleAt is one sample whose file offset may move with a candidate shift.
// base is the stored file offset the shift applies to. For a chunk it is the
// chunk offset. For an absolute fragment base it is that base, and off is the
// sample. A negative base does not move.
type sampleAt struct {
	off  int64
	size uint32
	base int64
}

type shift struct {
	at     int64
	amount int64
}

func (s shift) adjust(p sampleAt) int64 {
	if s.amount <= 0 || p.base < s.at || p.base < s.amount {
		return p.off
	}
	return p.off - s.amount
}

// prepareShift moves sample file offsets when the stored ones miss the
// samples. An overlap is subtracted first. Offsets that already name the
// samples stay where they are. A single nearby delta is applied only when
// the length prefixes agree and the delta is within nearbyWindow.
func (c *collector) prepareShift() {
	if c == nil || c.tree == nil {
		return
	}
	c.prepareOverlap()
	if c.shift != 0 {
		return
	}
	c.prepareNearby()
}

func (c *collector) prepareOverlap() {
	if c == nil || c.tree == nil || len(c.tree.Overlaps) == 0 {
		return
	}
	media := c.firstMedia()
	if media < 0 {
		return
	}
	var overs []boxtree.Overlap
	for _, o := range c.tree.Overlaps {
		if o.Amount > 0 && o.Next <= media {
			overs = append(overs, o)
		}
	}
	if len(overs) == 0 {
		return
	}
	cands := candidateShifts(overs)
	probes := c.lengthProbes()
	if len(probes) > 0 {
		if c.lengthsMatch(probes, shift{}) {
			return
		}
		var hit []shift
		for _, s := range uniqueShifts(cands, probes) {
			if c.lengthsMatch(probes, s) {
				hit = append(hit, s)
			}
		}
		if len(hit) == 1 {
			c.shift = hit[0].amount
			c.shiftFrom = hit[0].at
		}
		return
	}
	locs := c.keptLocations()
	if len(locs) == 0 || c.allInside(locs, shift{}) {
		return
	}
	var hit []shift
	for _, s := range uniqueShifts(cands, locs) {
		if c.allInside(locs, s) {
			hit = append(hit, s)
		}
	}
	if len(hit) == 1 {
		c.shift = hit[0].amount
		c.shiftFrom = hit[0].at
	}
}

func candidateShifts(overs []boxtree.Overlap) []shift {
	var out []shift
	var sum int64
	overflow := false
	earliest := overs[0].Offset
	for _, o := range overs {
		out = append(out, shift{at: o.Offset, amount: o.Amount})
		if o.Offset < earliest {
			earliest = o.Offset
		}
		next := sum + o.Amount
		if next < sum {
			overflow = true
			continue
		}
		sum = next
	}
	if len(overs) > 1 && sum > 0 && !overflow {
		out = append(out, shift{at: earliest, amount: sum})
	}
	return out
}

func uniqueShifts(cands []shift, samples []sampleAt) []shift {
	var out []shift
	for _, c := range cands {
		if c.amount <= 0 {
			continue
		}
		dup := false
		for _, have := range out {
			if sameAdjust(have, c, samples) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, c)
		}
	}
	return out
}

func sameAdjust(a, b shift, samples []sampleAt) bool {
	if len(samples) == 0 {
		return a.at == b.at && a.amount == b.amount
	}
	for _, p := range samples {
		if a.adjust(p) != b.adjust(p) {
			return false
		}
	}
	return true
}

func (c *collector) firstMedia() int64 {
	at := int64(-1)
	if c.tree == nil {
		return at
	}
	for _, m := range c.tree.Mdat {
		if m == nil {
			continue
		}
		p := m.Offset + int64(m.HeaderLen)
		if at < 0 || p < at {
			at = p
		}
	}
	return at
}

func (c *collector) lengthProbes() []sampleAt {
	var out []sampleAt
	out = append(out, c.chunkProbes()...)
	out = append(out, c.fragProbes()...)
	return out
}

func (c *collector) chunkProbes() []sampleAt {
	if c.tree == nil || c.tree.Movie == nil || c.tree.Moov == nil {
		return nil
	}
	traks := trakNodes(c.tree.Moov)
	var out []sampleAt
	for i, tr := range c.tree.Movie.Tracks {
		fourcc, kind := sampleEntry(tr)
		if kind != "video" || !lengthPrefixed(fourcc) {
			continue
		}
		var node *boxtree.Node
		if i < len(traks) {
			node = traks[i]
		}
		out = append(out, c.leadingChunks(tr, node)...)
	}
	return out
}

func (c *collector) leadingChunks(tr *mp4io.Track, node *boxtree.Node) []sampleAt {
	st := sampleTable(tr)
	if st == nil || st.SampleToChunk == nil {
		return nil
	}
	sizes, ok := c.sizes(st, node)
	if !ok || len(sizes) == 0 {
		return nil
	}
	chunks, ok := c.rawChunks(st, node)
	if !ok || len(chunks) == 0 {
		return nil
	}
	idx := firstSampleIndex(st.SampleToChunk.Entries, len(chunks), len(sizes))
	n := probeChunks
	if n > len(chunks) {
		n = len(chunks)
	}
	var out []sampleAt
	for ci := 0; ci < n; ci++ {
		si := idx[ci]
		if si < 0 || si >= len(sizes) || sizes[si] < 5 {
			continue
		}
		out = append(out, sampleAt{off: chunks[ci], size: sizes[si], base: chunks[ci]})
	}
	return out
}

func firstSampleIndex(entries []mp4io.SampleToChunkEntry, nChunks, nSizes int) []int {
	idx := make([]int, nChunks)
	for i := range idx {
		idx[i] = -1
	}
	if nChunks == 0 || len(entries) == 0 || entries[0].FirstChunk != 1 {
		return idx
	}
	sample := 0
	for i, e := range entries {
		if e.FirstChunk < 1 || e.SamplesPerChunk == 0 {
			return idx
		}
		end := nChunks + 1
		if i+1 < len(entries) {
			next := int(entries[i+1].FirstChunk)
			if next <= int(e.FirstChunk) {
				return idx
			}
			end = next
		}
		for c := int(e.FirstChunk); c < end && c <= nChunks; c++ {
			if sample < nSizes {
				idx[c-1] = sample
			}
			next := sample + int(e.SamplesPerChunk)
			if next < sample {
				return idx
			}
			sample = next
		}
	}
	return idx
}

func (c *collector) fragProbes() []sampleAt {
	var out []sampleAt
	c.eachRun(func(refs []mp4.SampleRef, base int64, absolute bool, id uint32) {
		if len(out) >= probeChunks || !absolute || len(refs) == 0 || refs[0].Size < 5 {
			return
		}
		if !c.lengthPrefixedID(id) {
			return
		}
		out = append(out, sampleAt{off: refs[0].Offset, size: refs[0].Size, base: base})
	})
	return out
}

func (c *collector) lengthPrefixedID(id uint32) bool {
	if c.tree == nil || c.tree.Movie == nil || id == 0 {
		return false
	}
	for _, tr := range c.tree.Movie.Tracks {
		if tr == nil || tr.Header == nil || uint32(tr.Header.TrackId) != id {
			continue
		}
		fourcc, _ := sampleEntry(tr)
		return lengthPrefixed(fourcc)
	}
	return false
}

// prepareNearby adds one delta shared by the first chunk starts.
// The search stays inside nearbyWindow and does not look for a box type.
func (c *collector) prepareNearby() {
	probes := c.chunkProbes()
	if len(probes) == 0 || c.lengthsMatch(probes, shift{}) {
		return
	}
	delta, ok := c.oneDelta(probes)
	if !ok {
		return
	}
	c.nudge = delta
}

func (c *collector) oneDelta(probes []sampleAt) (int64, bool) {
	found := 0
	var hit int64
	for d := int64(-nearbyWindow); d <= nearbyWindow; d++ {
		if d == 0 || !c.deltaMatches(probes, d) {
			continue
		}
		found++
		hit = d
		if found > 1 {
			return 0, false
		}
	}
	if found != 1 {
		return 0, false
	}
	return hit, true
}

func (c *collector) deltaMatches(probes []sampleAt, d int64) bool {
	for _, p := range probes {
		off := p.off + d
		if d < 0 && off > p.off {
			return false
		}
		if d > 0 && off < p.off {
			return false
		}
		if !c.lengthOK(off, p.size) {
			return false
		}
	}
	return len(probes) > 0
}

// SampleOffsetsMatch reports whether the movie's stored AVC or HEVC chunk
// offsets already name length-prefixed samples in r.
func SampleOffsetsMatch(r io.ReaderAt, size int64, tree *boxtree.Tree) bool {
	if r == nil || tree == nil || tree.Movie == nil || tree.Moov == nil {
		return false
	}
	c := &collector{r: r, size: size, tree: tree}
	probes := c.chunkProbes()
	if len(probes) == 0 {
		return false
	}
	return c.lengthsMatch(probes, shift{})
}

func (c *collector) lengthsMatch(probes []sampleAt, s shift) bool {
	if len(probes) == 0 {
		return false
	}
	for _, p := range probes {
		if !c.lengthOK(s.adjust(p), p.size) {
			return false
		}
	}
	return true
}

// lengthOK is an AVC or HEVC sample. The first big-endian length fits in
// the sample and the forbidden bit is clear.
func (c *collector) lengthOK(off int64, size uint32) bool {
	if size < 5 || off < 0 || c.tree == nil {
		return false
	}
	if !inside(c.tree, off, int64(size), c.size) {
		return false
	}
	var buf [5]byte
	if _, err := c.r.ReadAt(buf[:], off); err != nil {
		return false
	}
	n := binary.BigEndian.Uint32(buf[:4])
	if n < 1 || uint32(n) > size-4 {
		return false
	}
	return buf[4]&0x80 == 0
}

func lengthPrefixed(fourcc string) bool {
	switch fourcc {
	case "avc1", "avc3", "hvc1", "hev1":
		return true
	default:
		return false
	}
}

func (c *collector) keptLocations() []sampleAt {
	var out []sampleAt
	if c.tree != nil && c.tree.Movie != nil && c.tree.Moov != nil {
		traks := trakNodes(c.tree.Moov)
		for i, tr := range c.tree.Movie.Tracks {
			var node *boxtree.Node
			if i < len(traks) {
				node = traks[i]
			}
			out = append(out, c.trackLocations(tr, node)...)
		}
	}
	c.eachRun(func(refs []mp4.SampleRef, base int64, absolute bool, _ uint32) {
		for _, ref := range refs {
			if ref.Size == 0 || ref.Offset < 0 {
				continue
			}
			p := sampleAt{off: ref.Offset, size: ref.Size, base: -1}
			if absolute {
				p.base = base
			}
			out = append(out, p)
		}
	})
	return out
}

func (c *collector) trackLocations(tr *mp4io.Track, node *boxtree.Node) []sampleAt {
	st := sampleTable(tr)
	if st == nil || st.SampleToChunk == nil || len(st.SampleToChunk.Entries) == 0 {
		return nil
	}
	sizes, ok := c.sizes(st, node)
	if !ok || len(sizes) == 0 {
		return nil
	}
	chunks, ok := c.rawChunks(st, node)
	if !ok || len(chunks) == 0 {
		return nil
	}
	locs, ok := rangesFromTable(chunks, st.SampleToChunk.Entries, sizes)
	if !ok {
		locs, _ = locate(chunks, st.SampleToChunk.Entries, sizes)
	}
	var out []sampleAt
	for _, loc := range locs {
		if loc.size == 0 || loc.off < 0 {
			continue
		}
		out = append(out, sampleAt{off: loc.off, size: loc.size, base: loc.off})
	}
	return out
}

func (c *collector) allInside(locs []sampleAt, s shift) bool {
	if len(locs) == 0 {
		return false
	}
	for _, p := range locs {
		off := s.adjust(p)
		if off < 0 || !inside(c.tree, off, int64(p.size), c.size) {
			return false
		}
	}
	return true
}

func (c *collector) eachRun(fn func([]mp4.SampleRef, int64, bool, uint32)) {
	if c.tree == nil || c.tree.Movie == nil {
		return
	}
	for _, fr := range c.tree.Frags {
		if !moofUsable(fr.Node) {
			continue
		}
		raw, err := readExact(c.r, fr.Node.Offset, fr.Node.Actual)
		if err != nil {
			continue
		}
		for _, traf := range childBoxes(raw, "traf") {
			fixed := isoTraf(traf)
			base, absolute := tfhdBase(fixed)
			id := tfhdTrackID(fixed)
			trex := trexFor(c.tree.Movie, id)
			refs, _ := mp4.SamplesFromFrag(sizedBox("moof", fixed), fr.Node.Offset, trex)
			if len(refs) == 0 {
				continue
			}
			fn(refs, base, absolute, id)
		}
	}
}

func tfhdBase(traf []byte) (int64, bool) {
	for _, b := range childBoxes(traf, "tfhd") {
		_, header, tag, ok := boxHeader(b)
		if !ok || tag != "tfhd" || header+16 > len(b) {
			return 0, false
		}
		flags := be24(b[header+1 : header+4])
		if flags&mp4io.TFHD_BASE_DATA_OFFSET == 0 {
			return 0, false
		}
		raw := binary.BigEndian.Uint64(b[header+8:])
		if raw > uint64(int64(^uint64(0)>>1)) {
			return 0, false
		}
		return int64(raw), true
	}
	return 0, false
}

// shiftFragBase subtracts the chosen shift from an absolute fragment base
// that lies at or after the overlapped box.
func (c *collector) shiftFragBase(traf []byte) []byte {
	if c == nil || c.shift <= 0 || boxTag(traf) != "traf" {
		return traf
	}
	total, header, _, ok := boxHeader(traf)
	if !ok || header < 8 || header > len(traf) {
		return traf
	}
	out := append([]byte(nil), traf...)
	limit := len(out)
	if total < limit {
		limit = total
	}
	pos := header
	for pos+8 <= limit {
		sz, hdr, tag, ok := boxHeader(out[pos:])
		if !ok || sz < hdr || pos+sz > limit {
			break
		}
		if tag == "tfhd" {
			patchTfhdBase(out[pos:pos+sz], c.shiftFrom, c.shift)
		}
		pos += sz
	}
	return out
}

func patchTfhdBase(box []byte, from, delta int64) {
	_, header, tag, ok := boxHeader(box)
	if !ok || tag != "tfhd" || header+16 > len(box) || delta <= 0 {
		return
	}
	flags := be24(box[header+1 : header+4])
	if flags&mp4io.TFHD_BASE_DATA_OFFSET == 0 {
		return
	}
	at := header + 8
	raw := binary.BigEndian.Uint64(box[at:])
	if raw > uint64(int64(^uint64(0)>>1)) {
		return
	}
	base := int64(raw)
	if base < from || base < delta {
		return
	}
	binary.BigEndian.PutUint64(box[at:], uint64(base-delta))
}
