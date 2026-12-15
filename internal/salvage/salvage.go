// Package salvage copies samples that still lie inside an mdat.
package salvage

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/codec/aacparser"
	"github.com/deepch/vdk/codec/h264parser"
	"github.com/deepch/vdk/codec/h265parser"
	"github.com/deepch/vdk/format/mp4"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

// Sample is one kept access unit or audio frame.
// Ticks and Timescale are the original values when TimeKnown is set.
// Duration is filled for callers; the writer uses Ticks so the count round-trips.
type Sample struct {
	Track          int
	DecodeTime     time.Duration
	CompositionOff time.Duration
	Duration       time.Duration
	Keyframe       bool
	TimeKnown      bool
	Data           []byte
	Ticks          int64
	Timescale      int32
	CttsTicks      int64
	CttsFixed      bool
}

// Track is one playable track. FourCC is the fourcc that will be written.
type Track struct {
	Kind       string
	Codec      av.CodecData
	FourCC     string
	Samples    []Sample
	Dropped    int
	Timescale  int
	FrameTicks int64
	WriteCtts  bool
}

// Media is the salvage result. EncryptedOnly is set when every track was encrypted.
// Refusal is the reason when no sample was kept. UUIDs are top-level uuid
// boxes that do not overlap mdat, kept byte for byte.
type Media struct {
	Tracks        []Track
	Warnings      []report.Warning
	EncryptedOnly bool
	Refusal       string
	UUIDs         [][]byte
	Major         string
	Brands        []string
}

// Collect reads sample bytes for the boxes tree walked.
func Collect(r io.ReaderAt, size int64, tree *boxtree.Tree) Media {
	c := &collector{r: r, size: size, tree: tree}
	if tree == nil {
		return Media{}
	}
	c.collect()
	c.out.UUIDs = tree.UUIDs
	c.out.Major = tree.Major
	if len(tree.Brands) > 0 {
		c.out.Brands = append([]string{}, tree.Brands...)
	}
	return c.out
}

type collector struct {
	r          io.ReaderAt
	size       int64
	tree       *boxtree.Tree
	out        Media
	shift      int64
	shiftFrom  int64
	nudge      int64
	videoCodec av.CodecData
	videoFour  string
}

func (c *collector) warn(code string, detail string) {
	c.out.Warnings = append(c.out.Warnings, report.Warning{Code: code, Detail: detail})
}

func (c *collector) removed(kind string) {
	switch kind {
	case "audio", "video":
		c.warn(report.WarnTrackRemoved, "removed "+kind)
	}
}

func (c *collector) collect() {
	if c.hasPSSH() {
		c.warn(report.WarnEncrypted, "pssh")
		c.out.EncryptedOnly = true
		return
	}
	c.prepareShift()
	switch {
	case c.tree.Movie != nil && !c.tablesEmpty() && c.parsedFrags() == 0:
		c.fromMovie()
	case c.tree.Movie != nil && c.parsedFrags() > 0 && c.tablesEmpty():
		c.fromMovieHeaders()
		c.fromFragments()
		c.dropEmpty()
		if len(c.out.Tracks) == 0 && c.out.Refusal == "" {
			c.out.Refusal = "the file has only a fragment header, no media"
		}
	case c.tree.Movie != nil:
		c.fromMovie()
	}
	if !c.out.EncryptedOnly {
		c.recoverVideo()
	}
	if c.playable() || c.out.EncryptedOnly {
		return
	}
	c.scanElementary()
}

func (c *collector) playable() bool {
	for _, tr := range c.out.Tracks {
		if len(tr.Samples) > 0 {
			return true
		}
	}
	return false
}

func (c *collector) hasPSSH() bool {
	if c.tree == nil {
		return false
	}
	var walk func(*boxtree.Node) bool
	walk = func(n *boxtree.Node) bool {
		if n == nil {
			return false
		}
		if string(n.FourCC[:]) == "pssh" {
			return true
		}
		for _, ch := range n.Children {
			if walk(ch) {
				return true
			}
		}
		return false
	}
	for _, n := range c.tree.Root {
		if walk(n) {
			return true
		}
	}
	return false
}

func (c *collector) parsedFrags() int {
	n := 0
	for _, fr := range c.tree.Frags {
		if fr.Movie != nil && fr.Err == nil {
			n++
		}
	}
	return n
}

func (c *collector) tablesEmpty() bool {
	if c.tree.Movie == nil {
		return true
	}
	for _, tr := range c.tree.Movie.Tracks {
		st := sampleTable(tr)
		if st != nil && st.ChunkOffset != nil && len(st.ChunkOffset.Entries) > 0 {
			return false
		}
	}
	return true
}

func (c *collector) fromMovie() {
	traks := trakNodes(c.tree.Moov)
	enc := 0
	seen := 0
	external := 0
	empty := 0
	for i, tr := range c.tree.Movie.Tracks {
		seen++
		var node *boxtree.Node
		if i < len(traks) {
			node = traks[i]
		}
		info, ok := c.inspect(tr, node)
		if !ok {
			continue
		}
		if info.encrypted {
			enc++
			c.warn(report.WarnEncrypted, info.detail)
			continue
		}
		if info.external {
			external++
			c.warn(report.WarnExternalData, "samples live in another file")
			continue
		}
		if info.unsupported {
			c.warn(report.WarnCodecUnsupported, info.detail)
			c.removed(info.kind)
			continue
		}
		if n, known := c.sampleCount(tr, node); known && n == 0 {
			empty++
			c.warn(report.WarnTrackRemoved, trackNote(tr))
			continue
		}
		samples, dropped, inconsistent, writeCtts := c.tableSamples(tr, node, info)
		if inconsistent {
			c.warn(report.WarnSampleTableInconsistent, info.fourcc)
		}
		if dropped > 0 {
			c.warn(report.WarnSampleOutOfRange, info.fourcc)
		}
		if info.recoverAVCC {
			cd, built := avcFromSamples(samples)
			if !built {
				c.warn(report.WarnParamSetsMissing, "avcC")
				continue
			}
			info.codec = cd
			c.warn(report.WarnAVCCBuilt, "avcC was built from the bitstream")
		}
		if info.recoverHVCC {
			cd, built := hevcFromSamples(samples)
			if !built {
				c.warn(report.WarnParamSetsMissing, "hvcC")
				continue
			}
			info.codec = cd
			info.fourcc = "hvc1"
			c.warn(report.WarnHVCCBuilt, "hvcC was built from the bitstream")
		}
		if info.kind == "video" && info.codec != nil {
			c.videoCodec = info.codec
			c.videoFour = info.fourcc
		}
		if info.kind == "video" && len(samples) > 0 && !anyKey(samples) {
			c.warn(report.WarnNoKeyframe, info.fourcc)
			dropped += len(samples)
			samples = nil
			// These samples chained. Dropping them for a missing keyframe
			// is not a broken index, so the media scan must not put them back.
			c.videoCodec = nil
			c.videoFour = ""
		}
		if len(samples) == 0 {
			c.removed(info.kind)
			continue
		}
		if info.kind == "video" && lengthPrefixed(info.fourcc) {
			info.codec = preferParameters(info.codec, samples, info.fourcc)
			c.videoCodec = info.codec
			c.videoFour = info.fourcc
		}
		if c.noteEdit(tr, node, info.kind) {
			c.removed(info.kind)
			if info.kind == "video" {
				c.videoCodec = nil
				c.videoFour = ""
			}
			continue
		}
		c.out.Tracks = append(c.out.Tracks, Track{
			Kind:       info.kind,
			Codec:      info.codec,
			FourCC:     info.fourcc,
			Samples:    samples,
			Dropped:    dropped,
			Timescale:  int(info.timescale),
			FrameTicks: info.frameTicks,
			WriteCtts:  writeCtts,
		})
	}
	c.out.EncryptedOnly = seen > 0 && enc == seen
	if len(c.out.Tracks) == 0 && external > 0 && external+enc == seen {
		c.out.Refusal = "samples live in another file"
	}
	if len(c.out.Tracks) == 0 && empty > 0 && empty+enc == seen {
		c.out.Refusal = "the file has no samples"
	}
}

// fromMovieHeaders records encryption and unsupported codecs when samples
// come from fragments rather than sample tables.
func (c *collector) fromMovieHeaders() {
	traks := trakNodes(c.tree.Moov)
	enc := 0
	seen := 0
	for i, tr := range c.tree.Movie.Tracks {
		seen++
		var node *boxtree.Node
		if i < len(traks) {
			node = traks[i]
		}
		info, ok := c.inspect(tr, node)
		if !ok {
			continue
		}
		if info.encrypted {
			enc++
			c.warn(report.WarnEncrypted, info.detail)
			c.out.Tracks = append(c.out.Tracks, Track{Kind: info.kind, FourCC: info.fourcc})
			continue
		}
		if info.external {
			c.warn(report.WarnExternalData, "samples live in another file")
			c.out.Tracks = append(c.out.Tracks, Track{})
			continue
		}
		if info.unsupported {
			c.warn(report.WarnCodecUnsupported, info.detail)
			c.out.Tracks = append(c.out.Tracks, Track{})
			continue
		}
		c.out.Tracks = append(c.out.Tracks, Track{
			Kind:       info.kind,
			Codec:      info.codec,
			FourCC:     info.fourcc,
			Timescale:  int(info.timescale),
			FrameTicks: info.frameTicks,
		})
	}
	c.out.EncryptedOnly = seen > 0 && enc == seen
	_ = traks
}

func (c *collector) dropEmpty() {
	var keep []Track
	for _, tr := range c.out.Tracks {
		if tr.Kind == "video" && len(tr.Samples) > 0 && !anyKey(tr.Samples) {
			c.warn(report.WarnNoKeyframe, tr.FourCC)
			continue
		}
		if len(tr.Samples) == 0 {
			continue
		}
		keep = append(keep, tr)
	}
	c.out.Tracks = keep
}

type entryInfo struct {
	kind        string
	fourcc      string
	codec       av.CodecData
	encrypted   bool
	external    bool
	unsupported bool
	detail      string
	timescale   int32
	frameTicks  int64
	syncEntries []uint32
	hasSync     bool
	recoverAVCC bool
	recoverHVCC bool
}

func (c *collector) inspect(tr *mp4io.Track, node *boxtree.Node) (entryInfo, bool) {
	info := entryInfo{timescale: timescaleOf(tr), frameTicks: 1024}
	if externalTrack(tr) || urlNamesFile(c.trakBytes(node)) {
		info.external = true
		info.detail = "samples live in another file"
		return info, true
	}
	raw := c.trakBytes(node)
	if encryptedTrack(tr, raw) {
		info.encrypted = true
		info.detail = frmaDetail(tr, raw)
		return info, true
	}
	codec, fourcc, kind, err := codecOf(tr)
	if err != nil {
		if errors.Is(err, mp4.ErrEncrypted) {
			info.encrypted = true
			info.fourcc = fourcc
			info.kind = kind
			info.detail = frmaDetail(tr, raw)
			return info, true
		}
		var ce *report.CodeError
		if errors.As(err, &ce) && ce.Code == report.WarnParamSetsMissing && (fourcc == "avc1" || fourcc == "hvc1") {
			info.fourcc = fourcc
			info.kind = kind
			if fourcc == "hvc1" {
				info.recoverHVCC = true
			} else {
				info.recoverAVCC = true
			}
		} else {
			if fourcc == "" {
				fourcc = "unknown"
			}
			info.fourcc = fourcc
			info.kind = kind
			info.unsupported = true
			info.detail = fourcc
			return info, true
		}
	} else {
		info.codec = codec
		info.fourcc = fourcc
		info.kind = kind
	}
	if info.fourcc == "ulaw" || info.fourcc == "alaw" {
		info.frameTicks = 1
	}
	if info.fourcc == "Opus" {
		info.frameTicks = 960
	}
	if st := sampleTable(tr); st != nil && st.SyncSample != nil {
		info.hasSync = true
		info.syncEntries = append([]uint32{}, st.SyncSample.Entries...)
	}
	return info, true
}

func (c *collector) tableSamples(tr *mp4io.Track, node *boxtree.Node, info entryInfo) ([]Sample, int, bool, bool) {
	st := sampleTable(tr)
	if st == nil || st.SampleToChunk == nil || len(st.SampleToChunk.Entries) == 0 {
		return nil, 0, true, false
	}
	sizes, ok := c.sizes(st, node)
	if !ok || len(sizes) == 0 {
		return nil, 0, true, false
	}
	chunks, ok := c.chunks(st, node)
	if !ok || len(chunks) == 0 {
		return nil, 0, true, false
	}
	if c.constantFalse(st, chunks) && (info.fourcc == "avc1" || info.fourcc == "hvc1") {
		if neu, ok := c.sizesFromNAL(chunks, info.fourcc); ok {
			c.warn(report.WarnStszBad, fmt.Sprintf("rewrote %d sizes", len(neu)))
			sizes = neu
		}
	}
	locs, inconsistent := c.place(chunks, st.SampleToChunk.Entries, sizes)
	if len(locs) == 0 {
		return nil, 0, true, false
	}
	if !c.prefixInside(locs) {
		if off, ok := c.rawAudioLayout(info.fourcc, st, sizes); ok {
			chunks = []int64{off}
			locs, inconsistent = c.place(chunks, st.SampleToChunk.Entries, sizes)
			c.warn(report.WarnSampleOutOfRange, info.fourcc)
		}
	}
	lengthDropped := 0
	if lengthPrefixed(info.fourcc) {
		locs, lengthDropped = c.dropBadLengths(locs, info.fourcc)
	}
	durs := c.repairStts(info, expandStts(st.TimeToSample, len(sizes)), len(sizes))
	ctts, writeCtts, cttsFixed := c.repairCtts(st.CompositionOffset, len(sizes), mediaDuration(info, durs, len(sizes)))
	useNAL := !info.hasSync
	syncMap := map[int]bool{}
	if info.hasSync {
		fixed, rebuild := normalizeSync(info.syncEntries, len(sizes))
		if rebuild {
			c.warn(report.WarnStssBad, "rebuilt from nal types")
			useNAL = true
		} else {
			syncMap = fixed
			if syncDirty(info.syncEntries) {
				c.warn(report.WarnStssBad, "sorted sync samples")
			}
		}
	}
	var samples []Sample
	dropped := 0
	var clock int64
	for _, loc := range locs {
		if loc.size == 0 {
			dropped++
			continue
		}
		limit, ok := clipLimit(c.tree, loc.off, c.size)
		if !ok {
			dropped++
			continue
		}
		buf, full := readSample(c.r, loc.off, loc.size, limit)
		if !full {
			dropped++
			continue
		}
		buf = normalize(buf, info.kind, info.fourcc)
		s := Sample{Data: buf, Timescale: info.timescale}
		if !useNAL {
			s.Keyframe = syncMap[loc.index+1]
		} else if info.kind == "video" {
			s.Keyframe = keyframeNAL(buf, info.fourcc)
		}
		if loc.index < len(durs) && info.timescale > 0 {
			s.TimeKnown = true
			s.Ticks = int64(durs[loc.index])
			s.Duration = ticksToDur(s.Ticks, int64(info.timescale))
			s.DecodeTime = ticksToDur(clock, int64(info.timescale))
			clock += s.Ticks
		}
		if writeCtts && loc.index < len(ctts) {
			s.CttsTicks = ctts[loc.index]
			s.CttsFixed = cttsFixed
			if info.timescale > 0 {
				s.CompositionOff = ticksToDur(s.CttsTicks, int64(info.timescale))
			}
		}
		samples = append(samples, s)
	}
	if len(locs) != len(sizes) {
		inconsistent = true
	}
	return samples, dropped + lengthDropped, inconsistent, writeCtts
}

// dropBadLengths keeps an AVC or HEVC sample only when every length prefix
// in it chains. A sample that does not chain is dropped, and so is every
// later sample until the next IDR. Zero chaining samples drop the track.
func (c *collector) dropBadLengths(locs []located, fourcc string) ([]located, int) {
	if len(locs) == 0 {
		return locs, 0
	}
	type judged struct {
		loc located
		ok  bool
		idr bool
	}
	rows := make([]judged, len(locs))
	for i, loc := range locs {
		ok, idr := c.sampleChains(loc.off, loc.size, fourcc)
		rows[i] = judged{loc: loc, ok: ok, idr: idr}
	}
	kept := make([]located, 0, len(locs))
	dropped := 0
	skip := false
	for _, row := range rows {
		if !row.ok || (skip && !row.idr) {
			dropped++
			skip = true
			continue
		}
		skip = false
		kept = append(kept, row.loc)
	}
	return kept, dropped
}

func (c *collector) place(chunks []int64, entries []mp4io.SampleToChunkEntry, sizes []uint32) ([]located, bool) {
	if stscAgrees(entries, len(chunks), len(sizes)) {
		if locs, ok := rangesFromTable(chunks, entries, sizes); ok {
			return locs, len(locs) != len(sizes)
		}
		return locate(chunks, entries, sizes)
	}
	if locs, ok := c.packSizes(chunks, sizes); ok {
		c.warn(report.WarnStscBad, "stsc was rebuilt")
		return locs, false
	}
	locs, _ := locate(chunks, entries, sizes)
	return locs, true
}

func stscAgrees(entries []mp4io.SampleToChunkEntry, nChunks, nSizes int) bool {
	if len(entries) == 0 || nChunks == 0 || entries[0].FirstChunk != 1 {
		return false
	}
	covered := 0
	sum := 0
	var prev uint32
	for i, e := range entries {
		if e.FirstChunk < 1 || e.SamplesPerChunk == 0 || e.SampleDescId == 0 {
			return false
		}
		if i > 0 && e.FirstChunk <= prev {
			return false
		}
		end := nChunks + 1
		if i+1 < len(entries) {
			end = int(entries[i+1].FirstChunk)
		}
		if end <= int(e.FirstChunk) {
			return false
		}
		for c := int(e.FirstChunk); c < end && c <= nChunks; c++ {
			covered++
			sum += int(e.SamplesPerChunk)
		}
		prev = e.FirstChunk
	}
	return covered == nChunks && sum == nSizes
}

func (c *collector) packSizes(chunks []int64, sizes []uint32) ([]located, bool) {
	bounds := c.chunkBounds(chunks)
	var out []located
	si := 0
	for _, off := range chunks {
		end := nextAbove(bounds, off)
		if end <= off {
			return nil, false
		}
		remain := end - off
		pos := off
		for remain > 0 {
			if si >= len(sizes) {
				return nil, false
			}
			sz := int64(sizes[si])
			if sz <= 0 || sz > remain {
				return nil, false
			}
			out = append(out, located{off: pos, size: sizes[si], index: si})
			pos += sz
			remain -= sz
			si++
		}
	}
	if si != len(sizes) {
		return nil, false
	}
	return out, true
}

func (c *collector) chunkBounds(chunks []int64) []int64 {
	var bounds []int64
	if c.tree != nil && c.tree.Movie != nil {
		for _, tr := range c.tree.Movie.Tracks {
			st := sampleTable(tr)
			if st == nil || st.ChunkOffset == nil {
				continue
			}
			for _, off := range st.ChunkOffset.Entries {
				bounds = append(bounds, c.moved(int64(off)))
			}
		}
	}
	bounds = append(bounds, chunks...)
	if c.tree != nil {
		for _, m := range c.tree.Mdat {
			bounds = append(bounds, m.Offset+m.Actual)
		}
	}
	sort.Slice(bounds, func(i, j int) bool { return bounds[i] < bounds[j] })
	return bounds
}

func nextAbove(bounds []int64, off int64) int64 {
	next := int64(-1)
	for _, b := range bounds {
		if b > off && (next < 0 || b < next) {
			next = b
		}
	}
	return next
}

func (c *collector) constantFalse(st *mp4io.SampleTable, chunks []int64) bool {
	if st == nil || st.SampleSize == nil || st.SampleSize.SampleSize == 0 {
		return false
	}
	if st.SampleSize.SampleSize < 8 || len(chunks) == 0 {
		return true
	}
	var buf [4]byte
	if _, err := c.r.ReadAt(buf[:], chunks[0]); err != nil {
		return true
	}
	n := binary.BigEndian.Uint32(buf[:])
	return n+4 != st.SampleSize.SampleSize
}

func (c *collector) sizesFromNAL(chunks []int64, fourcc string) ([]uint32, bool) {
	bounds := c.chunkBounds(chunks)
	var sizes []uint32
	for _, off := range chunks {
		end := nextAbove(bounds, off)
		if end <= off {
			return nil, false
		}
		body, err := readExact(c.r, off, end-off)
		if err != nil {
			return nil, false
		}
		part, ok := accessUnits(body, fourcc)
		if !ok {
			return nil, false
		}
		sizes = append(sizes, part...)
	}
	if len(sizes) == 0 {
		return nil, false
	}
	return sizes, true
}

func accessUnits(body []byte, fourcc string) ([]uint32, bool) {
	nals := splitLenPrefixed(body, 4)
	if len(nals) == 0 {
		return nil, false
	}
	var sizes []uint32
	var cur uint32
	var sum uint32
	for _, nal := range nals {
		sz := uint32(len(nal) + 4)
		cur += sz
		sum += sz
		if vclNAL(nal, fourcc) {
			sizes = append(sizes, cur)
			cur = 0
		}
	}
	if cur != 0 {
		if len(sizes) == 0 {
			return nil, false
		}
		sizes[len(sizes)-1] += cur
	}
	if len(sizes) == 0 || sum != uint32(len(body)) {
		return nil, false
	}
	return sizes, true
}

func vclNAL(nal []byte, fourcc string) bool {
	if len(nal) == 0 {
		return false
	}
	if fourcc == "hvc1" || fourcc == "hev1" {
		t := (nal[0] >> 1) & 0x3f
		return t <= 31
	}
	t := nal[0] & 0x1f
	return t >= 1 && t <= 5
}

func (c *collector) repairCtts(st *mp4io.CompositionOffset, n int, media int64) ([]int64, bool, bool) {
	if st == nil || n == 0 {
		return nil, false, false
	}
	var sum uint64
	high := false
	for _, e := range st.Entries {
		sum += uint64(e.Count)
		if e.Offset&0x80000000 != 0 {
			high = true
		}
	}
	if sum != uint64(n) {
		c.warn(report.WarnCttsBad, "ctts was dropped, picture order follows decode order")
		return nil, false, false
	}
	fixed := st.Version == 0 && high
	var out []int64
	for _, e := range st.Entries {
		off := int64(e.Offset)
		if st.Version == 1 && e.OffsetS != 0 {
			off = int64(e.OffsetS)
		} else if fixed {
			off = int64(int32(e.Offset))
		}
		for i := uint32(0); i < e.Count && len(out) < n; i++ {
			out = append(out, off)
		}
	}
	if len(out) != n {
		c.warn(report.WarnCttsBad, "ctts was dropped, picture order follows decode order")
		return nil, false, false
	}
	if fixed {
		c.warn(report.WarnCttsBad, "version 1")
	}
	past := false
	if media > 0 {
		for i, off := range out {
			if abs64(off) > media {
				out[i] = 0
				past = true
			}
		}
	}
	if past {
		c.warn(report.WarnCttsBad, "samples follow decode order")
	}
	return out, true, fixed
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func normalizeSync(entries []uint32, n int) (map[int]bool, bool) {
	if len(entries) == 0 {
		return map[int]bool{}, false
	}
	for _, e := range entries {
		if e < 1 || int(e) > n {
			return nil, true
		}
	}
	sorted := append([]uint32{}, entries...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	out := map[int]bool{}
	var prev uint32
	for i, e := range sorted {
		if i > 0 && e == prev {
			continue
		}
		out[int(e)] = true
		prev = e
	}
	return out, false
}

func syncDirty(entries []uint32) bool {
	seen := map[uint32]bool{}
	var prev uint32
	for i, e := range entries {
		if seen[e] || (i > 0 && e <= prev) {
			return true
		}
		seen[e] = true
		prev = e
	}
	return false
}

func ticksToDur(ticks, scale int64) time.Duration {
	if scale <= 0 {
		return 0
	}
	return time.Duration(ticks) * time.Second / time.Duration(scale)
}

func anyKey(ss []Sample) bool {
	for _, s := range ss {
		if s.Keyframe {
			return true
		}
	}
	return false
}

type located struct {
	off   int64
	size  uint32
	index int
}

func locate(chunks []int64, entries []mp4io.SampleToChunkEntry, sizes []uint32) ([]located, bool) {
	if len(entries) == 0 {
		return nil, true
	}
	spc := make([]uint32, len(chunks))
	inconsistent := false
	for i, e := range entries {
		if e.FirstChunk < 1 {
			return nil, true
		}
		end := len(chunks) + 1
		if i+1 < len(entries) {
			end = int(entries[i+1].FirstChunk)
		}
		for c := int(e.FirstChunk); c < end && c <= len(chunks); c++ {
			spc[c-1] = e.SamplesPerChunk
		}
	}
	var out []located
	si := 0
	for ci, off := range chunks {
		pos := off
		n := int(spc[ci])
		if n == 0 {
			inconsistent = true
			continue
		}
		for k := 0; k < n; k++ {
			if si >= len(sizes) {
				return out, true
			}
			out = append(out, located{off: pos, size: sizes[si], index: si})
			pos += int64(sizes[si])
			si++
		}
	}
	if si != len(sizes) {
		inconsistent = true
	}
	return out, inconsistent
}

// A lone zero on the last sample is not damage. Every video duration
// being zero is: restore the frame length from the parameter sets, or
// leave zeros so the rebuild step uses 3000 ticks at timescale 90000.
// One huge duration is replaced with the median of the other positive
// durations. A table shorter than the sample count keeps those samples
// and fills the missing tail with that median.
func (c *collector) repairStts(info entryInfo, durs []uint32, n int) []uint32 {
	if n < 2 || len(durs) == 0 {
		return durs
	}
	durs = append([]uint32(nil), durs...)
	if info.kind == "video" && allZero(durs) {
		for len(durs) < n {
			durs = append(durs, 0)
		}
		neu := frameTicks(info)
		var sum uint64
		if neu > 0 {
			for i := range durs {
				durs[i] = neu
				sum += uint64(neu)
			}
		} else {
			sum = uint64(len(durs)) * 3000
		}
		c.warn(report.WarnSttsBad, fmt.Sprintf("old sum %d, new sum %d", 0, sum))
		return durs
	}
	if len(durs) == n && loneLastZero(durs) {
		return durs
	}
	old := sumU32(durs)
	changed := false
	fallback := durationFallback(info)
	huge := hugePositions(durs, fallback)
	if len(huge) > 0 {
		skip := map[int]bool{}
		for _, i := range huge {
			skip[i] = true
		}
		repl := positiveMedian(durs, skip)
		if repl == 0 {
			repl = fallback
		}
		if repl > 0 {
			for _, i := range huge {
				durs[i] = repl
			}
			changed = true
		}
	}
	if len(durs) < n {
		fill := positiveMedian(durs, nil)
		if fill == 0 {
			fill = fallback
		}
		if fill > 0 {
			for len(durs) < n {
				durs = append(durs, fill)
			}
			changed = true
		}
	}
	if changed {
		c.warn(report.WarnSttsBad, fmt.Sprintf("old sum %d, new sum %d", old, sumU32(durs)))
	}
	return durs
}

func allZero(durs []uint32) bool {
	for _, d := range durs {
		if d != 0 {
			return false
		}
	}
	return len(durs) > 0
}

func loneLastZero(durs []uint32) bool {
	if len(durs) < 2 || durs[len(durs)-1] != 0 {
		return false
	}
	for _, d := range durs[:len(durs)-1] {
		if d == 0 {
			return false
		}
	}
	return true
}

func sumU32(durs []uint32) uint64 {
	var n uint64
	for _, d := range durs {
		n += uint64(d)
	}
	return n
}

// hugePositions marks a positive duration that is larger than the sum of the
// other positive durations and larger than eight times their median.
// With no other positive duration, it marks one absurd value, above 64 times
// the fallback. Zeros are not huge. The check uses the original values.
func hugePositions(durs []uint32, fallback uint32) []int {
	var idx []int
	var sum uint64
	for i, d := range durs {
		if d == 0 {
			continue
		}
		idx = append(idx, i)
		sum += uint64(d)
	}
	if len(idx) == 0 {
		return nil
	}
	if len(idx) == 1 {
		if fallback == 0 || uint64(durs[idx[0]]) <= 64*uint64(fallback) {
			return nil
		}
		return idx
	}
	var huge []int
	for _, i := range idx {
		others := sum - uint64(durs[i])
		med := medianExcept(durs, idx, i)
		if med > 0 && uint64(durs[i]) > others && uint64(durs[i]) > 8*uint64(med) {
			huge = append(huge, i)
		}
	}
	return huge
}

func medianExcept(durs []uint32, idx []int, skip int) uint32 {
	var v []uint32
	for _, i := range idx {
		if i == skip {
			continue
		}
		v = append(v, durs[i])
	}
	return medianU32(v)
}

func positiveMedian(durs []uint32, skip map[int]bool) uint32 {
	var v []uint32
	for i, d := range durs {
		if d == 0 || skip[i] {
			continue
		}
		v = append(v, d)
	}
	return medianU32(v)
}

func medianU32(v []uint32) uint32 {
	if len(v) == 0 {
		return 0
	}
	s := append([]uint32(nil), v...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[len(s)/2]
}

// durationFallback is the frame length from the parameter sets.
// Video with no frame length uses 3000 ticks, which the rebuild step
// places at timescale 90000. It is not used for an all-zero video table.
func durationFallback(info entryInfo) uint32 {
	if t := frameTicks(info); t > 0 {
		return t
	}
	if info.kind == "video" {
		return 3000
	}
	if info.frameTicks > 0 && info.frameTicks <= int64(^uint32(0)) {
		return uint32(info.frameTicks)
	}
	return 0
}

// mediaDuration is the sum of repaired durations. A zero sum, which is what
// an all-zero video table leaves behind, uses the fallback step so a small
// composition offset is not cleared.
func mediaDuration(info entryInfo, durs []uint32, n int) int64 {
	var sum int64
	for _, d := range durs {
		sum += int64(d)
	}
	if sum == 0 && n > 0 {
		if step := int64(durationFallback(info)); step > 0 {
			sum = step * int64(n)
		}
	}
	return sum
}

func frameTicks(info entryInfo) uint32 {
	type fpsSource interface {
		FPS() int
	}
	src, ok := info.codec.(fpsSource)
	if !ok || info.timescale <= 0 || src.FPS() <= 1 {
		return 0
	}
	ticks := uint32(info.timescale) / uint32(src.FPS())
	if ticks == 0 {
		return 0
	}
	return ticks
}

func avcFromSamples(samples []Sample) (av.CodecData, bool) {
	var sps, pps []byte
	for _, s := range samples {
		for _, n := range nalUnits(s.Data) {
			if len(n) < 4 {
				continue
			}
			switch n[0] & 0x1f {
			case 7:
				if sps == nil {
					if _, err := h264parser.ParseSPS(n); err == nil {
						sps = append([]byte{}, n...)
					}
				}
			case 8:
				if pps == nil {
					pps = append([]byte{}, n...)
				}
			}
		}
		if sps != nil && pps != nil {
			break
		}
	}
	if sps == nil || pps == nil {
		return nil, false
	}
	cd, err := h264parser.NewCodecDataFromSPSAndPPS(sps, pps)
	if err != nil {
		return nil, false
	}
	return cd, true
}

func hevcFromSamples(samples []Sample) (av.CodecData, bool) {
	var vps, sps, pps []byte
	for _, s := range samples {
		for _, n := range nalUnits(s.Data) {
			if len(n) < 2 {
				continue
			}
			switch (n[0] >> 1) & 0x3f {
			case 32:
				if vps == nil {
					vps = append([]byte{}, n...)
				}
			case 33:
				if sps == nil {
					if _, err := h265parser.ParseSPS(n); err == nil {
						sps = append([]byte{}, n...)
					}
				}
			case 34:
				if pps == nil {
					pps = append([]byte{}, n...)
				}
			}
		}
		if vps != nil && sps != nil && pps != nil {
			break
		}
	}
	if vps == nil || sps == nil || pps == nil {
		return nil, false
	}
	cd, err := h265parser.NewCodecDataFromVPSAndSPSAndPPS(vps, sps, pps)
	if err != nil {
		return nil, false
	}
	return cd, true
}

func (c *collector) sampleCount(tr *mp4io.Track, node *boxtree.Node) (int, bool) {
	st := sampleTable(tr)
	if st == nil || st.SampleSize == nil {
		return 0, false
	}
	if st.SampleSize.SampleSize == 0 {
		return len(st.SampleSize.Entries), true
	}
	box := findFour(node, "stsz")
	if box == nil {
		return 0, false
	}
	b, err := readExact(c.r, box.Offset, box.Actual)
	if err != nil || len(b) < 20 {
		return 0, false
	}
	return int(binary.BigEndian.Uint32(b[16:20])), true
}

func trackNote(tr *mp4io.Track) string {
	id := 0
	if tr != nil && tr.Header != nil {
		id = int(tr.Header.TrackId)
	}
	kind := "vide"
	if tr != nil && tr.Media != nil && tr.Media.Handler != nil {
		kind = string(tr.Media.Handler.SubType[:])
	}
	return fmt.Sprintf("removed %d %s", id, kind)
}

// parsedEdits is one elst box. present is false when the track has no elst.
type parsedEdits struct {
	present bool
	version uint8
	edits   []mp4io.Edit
}

func readEditList(raw []byte) (parsedEdits, error) {
	box := elstBox(raw)
	if box == nil {
		return parsedEdits{}, nil
	}
	version, edits, err := mp4io.ParseEditList(box)
	if err != nil {
		return parsedEdits{present: true, version: version}, err
	}
	return parsedEdits{present: true, version: version, edits: edits}, nil
}

// elstBox returns the elst bytes inside raw, including the size and type.
// A whole box wins. When the only match is shorter than its declared size,
// those bytes are returned so the parser can report the missing fields.
func elstBox(raw []byte) []byte {
	var short []byte
	for i := 0; i+8 <= len(raw); i++ {
		if string(raw[i+4:i+8]) != "elst" {
			continue
		}
		sz := int(binary.BigEndian.Uint32(raw[i:]))
		if sz >= 8 && i+sz <= len(raw) {
			return raw[i : i+sz]
		}
		// A declared size past the buffer is a short box. A size below
		// 8 is not a box. Keep scanning for a whole elst after either.
		if short == nil && sz > len(raw)-i {
			short = raw[i:]
		}
	}
	return short
}

// noteEdit reports whether the track is dropped.
// An empty edit list drops the track.
// A media time of -1 is a dwell and drops no media by itself.
// A media rate other than 1 is ignored, so the sample timeline stays.
// An edit that starts past the end of the media removes the list.
// Those samples stay. elst-bad keeps them.
func (c *collector) noteEdit(tr *mp4io.Track, node *boxtree.Node, kind string) bool {
	list, err := readEditList(c.trakBytes(node))
	if err != nil || !list.present {
		return false
	}
	if len(list.edits) == 0 {
		return true
	}
	// A short audio priming skip is a normal edit. The samples stay.
	first := list.edits[0]
	if kind == "audio" && first.MediaTime > 0 && first.MediaTime <= 2112 {
		return false
	}
	media := mediaTicks(tr)
	for _, e := range list.edits {
		pastEnd := e.MediaTime >= 0 && media > 0 && e.MediaTime >= media
		if pastEnd {
			c.warn(report.WarnEditList, "edit list removed")
			return false
		}
	}
	return false
}

func mediaTicks(tr *mp4io.Track) int64 {
	st := sampleTable(tr)
	if st == nil || st.TimeToSample == nil {
		return 0
	}
	var n int64
	for _, e := range st.TimeToSample.Entries {
		n += int64(e.Count) * int64(e.Duration)
	}
	return n
}

func nalUnits(b []byte) [][]byte {
	for _, n := range []int{4, 2, 1} {
		if u := splitLenPrefixed(b, n); len(u) > 0 {
			return u
		}
	}
	return nil
}

func splitLenPrefixed(b []byte, n int) [][]byte {
	var out [][]byte
	for len(b) >= n {
		var sz int
		switch n {
		case 4:
			sz = int(binary.BigEndian.Uint32(b[:4]))
		case 2:
			sz = int(binary.BigEndian.Uint16(b[:2]))
		default:
			sz = int(b[0])
		}
		if sz < 1 || n+sz > len(b) {
			return nil
		}
		out = append(out, b[n:n+sz])
		b = b[n+sz:]
	}
	if len(b) != 0 {
		return nil
	}
	return out
}

func expandStts(st *mp4io.TimeToSample, n int) []uint32 {
	if st == nil {
		return nil
	}
	var d []uint32
	for _, e := range st.Entries {
		for i := uint32(0); i < e.Count && len(d) < n; i++ {
			d = append(d, e.Duration)
		}
	}
	return d
}

func (c *collector) sizes(st *mp4io.SampleTable, trak *boxtree.Node) ([]uint32, bool) {
	if st.SampleSize == nil {
		return nil, false
	}
	if st.SampleSize.SampleSize == 0 {
		return append([]uint32{}, st.SampleSize.Entries...), true
	}
	node := findFour(trak, "stsz")
	if node == nil {
		return nil, false
	}
	b, err := readExact(c.r, node.Offset, node.Actual)
	if err != nil || len(b) < 20 {
		return nil, false
	}
	count := binary.BigEndian.Uint32(b[16:20])
	if count > 10_000_000 {
		return nil, false
	}
	out := make([]uint32, count)
	for i := range out {
		out[i] = st.SampleSize.SampleSize
	}
	return out, true
}

func (c *collector) chunks(st *mp4io.SampleTable, trak *boxtree.Node) ([]int64, bool) {
	out, ok := c.rawChunks(st, trak)
	if !ok {
		return nil, false
	}
	for i, off := range out {
		out[i] = c.moved(off)
	}
	return out, true
}

func (c *collector) rawChunks(st *mp4io.SampleTable, trak *boxtree.Node) ([]int64, bool) {
	if st.ChunkOffset != nil && len(st.ChunkOffset.Entries) > 0 {
		out := make([]int64, len(st.ChunkOffset.Entries))
		for i, v := range st.ChunkOffset.Entries {
			out[i] = int64(v)
		}
		return out, true
	}
	node := findFour(trak, "co64")
	if node == nil {
		return nil, false
	}
	b, err := readExact(c.r, node.Offset, node.Actual)
	if err != nil || len(b) < 16 {
		return nil, false
	}
	var co mp4io.ChunkOffset64
	if _, err := co.Unmarshal(b, int(node.Offset)); err != nil || len(co.Entries) > 10_000_000 {
		return nil, false
	}
	out := make([]int64, len(co.Entries))
	for i, v := range co.Entries {
		out[i] = int64(v)
	}
	return out, true
}

func (c *collector) moved(off int64) int64 {
	if c == nil {
		return off
	}
	if c.shift > 0 && off >= c.shiftFrom && off >= c.shift {
		off -= c.shift
	}
	if c.nudge == 0 {
		return off
	}
	next := off + c.nudge
	if c.nudge > 0 && next < off {
		return off
	}
	if c.nudge < 0 && next > off {
		return off
	}
	return next
}

func rangesFromTable(chunks []int64, entries []mp4io.SampleToChunkEntry, sizes []uint32) ([]located, bool) {
	if len(entries) == 0 || len(chunks) == 0 || entries[0].FirstChunk != 1 {
		return nil, false
	}
	for _, e := range entries {
		if e.FirstChunk < 1 {
			return nil, false
		}
	}
	got, err := mp4.SamplesFromTable(
		&mp4io.SampleToChunk{Entries: entries},
		&mp4io.SampleSize{Entries: sizes},
		chunks,
	)
	if err != nil {
		return nil, false
	}
	out := make([]located, len(got))
	for i, s := range got {
		out[i] = located{off: s.Offset, size: s.Size, index: i}
	}
	return out, true
}

func readSample(r io.ReaderAt, off int64, size uint32, mdatEnd int64) ([]byte, bool) {
	data, short, err := mp4.ReadClipped(r, mp4.Sample{Offset: off, Size: size}, mdatEnd)
	if err != nil || short || uint32(len(data)) != size {
		return data, false
	}
	return data, true
}

func clipLimit(tree *boxtree.Tree, start, fileSize int64) (int64, bool) {
	if tree == nil || start < 0 || start >= fileSize {
		return 0, false
	}
	for _, m := range tree.Mdat {
		p0 := m.Offset + int64(m.HeaderLen)
		p1 := m.Offset + m.Actual
		if p1 > fileSize {
			p1 = fileSize
		}
		if start >= p0 && start < p1 {
			return p1, true
		}
	}
	return 0, false
}

func inside(tree *boxtree.Tree, start, size, fileSize int64) bool {
	if size < 0 || start < 0 || start+size > fileSize {
		return false
	}
	end := start + size
	for _, m := range tree.Mdat {
		p0 := m.Offset + int64(m.HeaderLen)
		p1 := m.Offset + m.Actual
		if start >= p0 && end <= p1 {
			return true
		}
	}
	return false
}

func normalize(b []byte, kind, fourcc string) []byte {
	if kind == "audio" {
		if fourcc == "ulaw" || fourcc == "alaw" {
			return b
		}
		return stripADTS(b)
	}
	if kind != "video" {
		return b
	}
	return toAVCC(b)
}

func stripADTS(b []byte) []byte {
	if len(b) < 7 || b[0] != 0xff || b[1]&0xf6 != 0xf0 {
		return b
	}
	_, hdr, frame, _, err := aacparser.ParseADTSHeader(b)
	if err != nil || hdr <= 0 || hdr > len(b) || frame > len(b) {
		return b
	}
	return append([]byte{}, b[hdr:frame]...)
}

func toAVCC(b []byte) []byte {
	nalus, typ := h264parser.SplitNALUs(b)
	if typ != h264parser.NALU_ANNEXB {
		nalus, typ = h265parser.SplitNALUs(b)
		if typ != h265parser.NALU_ANNEXB {
			return b
		}
	}
	var out []byte
	for _, n := range nalus {
		var l [4]byte
		binary.BigEndian.PutUint32(l[:], uint32(len(n)))
		out = append(out, l[:]...)
		out = append(out, n...)
	}
	if len(out) == 0 {
		return b
	}
	return out
}

func keyframeNAL(b []byte, fourcc string) bool {
	if fourcc == "hvc1" {
		return hevcIRAP(b)
	}
	nalus, typ := h264parser.SplitNALUs(b)
	if typ == h264parser.NALU_RAW && len(b) > 4 {
		return b[4]&0x1f == 5
	}
	for _, n := range nalus {
		if len(n) > 0 && n[0]&0x1f == 5 {
			return true
		}
	}
	return false
}

func hevcIRAP(b []byte) bool {
	nalus, _ := h265parser.SplitNALUs(b)
	for _, n := range nalus {
		if len(n) == 0 {
			continue
		}
		t := (n[0] >> 1) & 0x3f
		if t >= 16 && t <= 21 {
			return true
		}
	}
	return false
}

func sampleTable(tr *mp4io.Track) *mp4io.SampleTable {
	if tr == nil || tr.Media == nil || tr.Media.Info == nil {
		return nil
	}
	return tr.Media.Info.Sample
}

func timescaleOf(tr *mp4io.Track) int32 {
	if tr != nil && tr.Media != nil && tr.Media.Header != nil && tr.Media.Header.TimeScale > 0 {
		return tr.Media.Header.TimeScale
	}
	return 0
}

func externalTrack(tr *mp4io.Track) bool {
	if tr == nil || tr.Media == nil || tr.Media.Info == nil || tr.Media.Info.Data == nil {
		return false
	}
	ref := tr.Media.Info.Data.Refer
	if ref == nil || ref.Url == nil {
		return false
	}
	return ref.Url.Flags&0x1 == 0
}

// urlNamesFile reports a track whose url entries all name another file.
func urlNamesFile(raw []byte) bool {
	if len(raw) < 12 {
		return false
	}
	saw := false
	self := false
	for i := 0; i+12 <= len(raw); i++ {
		if string(raw[i+4:i+8]) != "url " {
			continue
		}
		sz := int(binary.BigEndian.Uint32(raw[i:]))
		if sz < 12 || i+sz > len(raw) {
			continue
		}
		saw = true
		flags := binary.BigEndian.Uint32(raw[i+8:i+12]) & 0xffffff
		named := sz > 12
		for _, c := range raw[i+12 : i+sz] {
			if c != 0 {
				named = true
				break
			}
		}
		if flags&1 != 0 && !named {
			self = true
		}
	}
	return saw && !self
}

func encryptedTrack(tr *mp4io.Track, raw []byte) bool {
	if hasBox(raw, "senc") || hasBox(raw, "sinf") {
		return true
	}
	st := sampleTable(tr)
	if st == nil || st.SampleDesc == nil {
		return false
	}
	sd := st.SampleDesc
	for _, u := range sd.Unknowns {
		d, ok := u.(*mp4io.Dummy)
		if !ok {
			continue
		}
		tag := tagString(d.Tag_)
		if tag == "encv" || tag == "enca" || hasBox(d.Data, "sinf") || hasBox(d.Data, "senc") {
			return true
		}
	}
	return false
}

func frmaDetail(tr *mp4io.Track, raw []byte) string {
	if s := frmaPayload(raw); s != "" {
		return s
	}
	st := sampleTable(tr)
	if st == nil || st.SampleDesc == nil {
		return "encv"
	}
	for _, u := range st.SampleDesc.Unknowns {
		d, ok := u.(*mp4io.Dummy)
		if !ok {
			continue
		}
		if s := frmaPayload(d.Data); s != "" {
			return s
		}
		tag := tagString(d.Tag_)
		if tag == "encv" || tag == "enca" {
			return tag
		}
	}
	return "encv"
}

func (c *collector) trakBytes(n *boxtree.Node) []byte {
	if n == nil || n.Actual <= 0 || n.Actual > 2<<20 {
		return nil
	}
	b, err := readExact(c.r, n.Offset, n.Actual)
	if err != nil {
		return nil
	}
	return b
}

func codecOf(tr *mp4io.Track) (av.CodecData, string, string, error) {
	fourcc, kind := sampleEntry(tr)
	if fourcc == "" {
		return nil, "", "", report.Errorf(report.WarnCodecUnsupported, "no sample entry")
	}
	cd, err := mp4.CodecDataFromTrack(tr)
	if err == nil {
		return cd, writtenFourCC(fourcc), kind, nil
	}
	if errors.Is(err, mp4.ErrInBandConfig) {
		return nil, "avc1", "video", report.Errorf(report.WarnParamSetsMissing, "avcC")
	}
	if errors.Is(err, mp4.ErrEncrypted) {
		return nil, fourcc, kind, err
	}
	if errors.Is(err, mp4.ErrUnsupportedSample) {
		if kept, name, audioKind, ok := uniformG711(tr); ok {
			return kept, name, audioKind, nil
		}
		// The entry fourcc can be a flipped byte. avcC is the parameter set.
		if cd, ok := codecFromAVCC(tr); ok {
			return cd, "avc1", "video", nil
		}
		return nil, fourcc, kind, report.Errorf(report.WarnCodecUnsupported, "%s", fourcc)
	}
	if detail, out, ok := missingParameterSets(tr); ok {
		return nil, out, "video", report.Errorf(report.WarnParamSetsMissing, "%s", detail)
	}
	return nil, writtenFourCC(fourcc), kind, err
}

func sampleEntry(tr *mp4io.Track) (string, string) {
	st := sampleTable(tr)
	if st == nil || st.SampleDesc == nil {
		return "", ""
	}
	sd := st.SampleDesc
	switch {
	case sd.AVC1Desc != nil:
		return "avc1", "video"
	case sd.HV1Desc != nil:
		if sd.HV1Desc.Format == mp4io.HEV1InBand {
			return "hev1", "video"
		}
		return "hvc1", "video"
	case sd.MP4ADesc != nil:
		return "mp4a", "audio"
	case sd.G711Desc != nil:
		switch sd.G711Desc.Format {
		case mp4io.ALAW:
			return "alaw", "audio"
		case mp4io.ULAW:
			return "ulaw", "audio"
		default:
			return "g711", "audio"
		}
	}
	if len(sd.Unknowns) == 0 {
		return "", ""
	}
	d, ok := sd.Unknowns[0].(*mp4io.Dummy)
	if !ok {
		return "", ""
	}
	tag := tagString(d.Tag_)
	switch tag {
	case "avc1", "avc3", "hvc1", "hev1":
		return tag, "video"
	case "mp4a", "alaw", "ulaw", "Opus":
		return tag, "audio"
	default:
		return tag, ""
	}
}

// codecFromAVCC reads a parameter set from an avcC child of a sample entry
// whose fourcc byte is no longer a character. A renamed entry such as av01
// is still four characters and stays unsupported. The set has to parse.
// Nothing is invented.
func codecFromAVCC(tr *mp4io.Track) (av.CodecData, bool) {
	st := sampleTable(tr)
	if st == nil || st.SampleDesc == nil {
		return nil, false
	}
	for _, u := range st.SampleDesc.Unknowns {
		d, ok := u.(*mp4io.Dummy)
		if !ok || !damagedFourCC(d.Tag_) {
			continue
		}
		raw, ok := visualChild(d.Data, "avcC")
		if !ok {
			continue
		}
		sps, pps, ok := avcRecord(raw)
		if !ok || len(sps) < 4 || len(pps) < 1 || sps[0]&0x1f != 7 {
			continue
		}
		if _, err := h264parser.ParseSPS(sps); err != nil {
			continue
		}
		cd, err := h264parser.NewCodecDataFromSPSAndPPS(sps, pps)
		if err != nil {
			continue
		}
		return cd, true
	}
	return nil, false
}

// visualChild returns the payload of a child box in a visual sample entry.
// Children start after the 78-byte visual header.
func visualChild(entry []byte, typ string) ([]byte, bool) {
	const childAt = 86
	if len(entry) < childAt+8 {
		return nil, false
	}
	pos := childAt
	for pos+8 <= len(entry) {
		sz := int(binary.BigEndian.Uint32(entry[pos:]))
		if sz < 8 || pos+sz > len(entry) {
			return nil, false
		}
		if string(entry[pos+4:pos+8]) == typ {
			return entry[pos+8 : pos+sz], true
		}
		pos += sz
	}
	return nil, false
}

func avcRecord(raw []byte) (sps, pps []byte, ok bool) {
	if len(raw) < 7 {
		return nil, nil, false
	}
	nSPS := int(raw[5] & 0x1f)
	if nSPS < 1 {
		return nil, nil, false
	}
	o := 6
	sps, o, ok = takeRecordNAL(raw, o)
	if !ok {
		return nil, nil, false
	}
	for i := 1; i < nSPS; i++ {
		_, o, ok = takeRecordNAL(raw, o)
		if !ok {
			return nil, nil, false
		}
	}
	if o >= len(raw) {
		return nil, nil, false
	}
	nPPS := int(raw[o])
	o++
	if nPPS < 1 {
		return nil, nil, false
	}
	pps, _, ok = takeRecordNAL(raw, o)
	if !ok {
		return nil, nil, false
	}
	return sps, pps, true
}

func takeRecordNAL(b []byte, o int) ([]byte, int, bool) {
	if o+2 > len(b) {
		return nil, o, false
	}
	n := int(binary.BigEndian.Uint16(b[o:]))
	o += 2
	if n < 1 || o+n > len(b) {
		return nil, o, false
	}
	return b[o : o+n], o + n, true
}

// damagedFourCC is a sample-entry tag with a byte outside the printable range.
func damagedFourCC(tag mp4io.Tag) bool {
	b := [4]byte{byte(tag >> 24), byte(tag >> 16), byte(tag >> 8), byte(tag)}
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			return true
		}
	}
	return false
}

func writtenFourCC(fourcc string) string {
	switch fourcc {
	case "avc3":
		return "avc1"
	case "hev1":
		return "hvc1"
	default:
		return fourcc
	}
}

// uniformG711 keeps a G.711 track CodecDataFromTrack refuses.
// The library reads only 8 kHz mono with one size per sample.
// A constant stsz is still one byte per sample, and those tracks stay.
func uniformG711(tr *mp4io.Track) (av.CodecData, string, string, bool) {
	st := sampleTable(tr)
	if st == nil || st.SampleDesc == nil || st.SampleDesc.G711Desc == nil {
		return nil, "", "", false
	}
	cd, name, kind, err := g711Codec(st.SampleDesc.G711Desc)
	if err != nil {
		return nil, "", "", false
	}
	return cd, name, kind, true
}

func missingParameterSets(tr *mp4io.Track) (string, string, bool) {
	st := sampleTable(tr)
	if st == nil || st.SampleDesc == nil {
		return "", "", false
	}
	sd := st.SampleDesc
	if sd.AVC1Desc != nil && (sd.AVC1Desc.Conf == nil || len(sd.AVC1Desc.Conf.Data) == 0) {
		return "avcC", "avc1", true
	}
	if sd.HV1Desc != nil && (sd.HV1Desc.Conf == nil || len(sd.HV1Desc.Conf.Data) == 0) {
		return "hvcC", "hvc1", true
	}
	return "", "", false
}

func g711Codec(d *mp4io.G711Desc) (av.CodecData, string, string, error) {
	if d == nil {
		return nil, "g711", "audio", report.Errorf(report.WarnCodecUnsupported, "g711")
	}
	law := av.PCM_MULAW
	name := "ulaw"
	switch d.Format {
	case mp4io.ULAW:
		law = av.PCM_MULAW
		name = "ulaw"
	case mp4io.ALAW:
		law = av.PCM_ALAW
		name = "alaw"
	default:
		return nil, "g711", "audio", report.Errorf(report.WarnCodecUnsupported, "g711")
	}
	rate := int(d.SampleRate)
	if rate <= 0 {
		rate = 8000
	}
	ch := int(d.NumberOfChannels)
	if ch <= 0 {
		ch = 1
	}
	return g711Audio{law: law, rate: rate, ch: ch}, name, "audio", nil
}

type g711Audio struct {
	law  av.CodecType
	rate int
	ch   int
}

func (g g711Audio) Type() av.CodecType { return g.law }

func (g g711Audio) SampleFormat() av.SampleFormat { return av.U8 }

func (g g711Audio) SampleRate() int {
	if g.rate > 0 {
		return g.rate
	}
	return 8000
}

func (g g711Audio) ChannelLayout() av.ChannelLayout {
	if g.ch >= 2 {
		return av.CH_STEREO
	}
	return av.CH_MONO
}

func (g g711Audio) PacketDuration(b []byte) (time.Duration, error) {
	rate := g.SampleRate()
	if len(b) == 0 || rate <= 0 {
		return 0, nil
	}
	return time.Second * time.Duration(len(b)) / time.Duration(rate), nil
}

// prefixInside is a leading run of samples that land in mdat, with the tail outside.
// A hole or a hit after a miss is not a prefix, so the offsets are not a clipped tail.
func (c *collector) prefixInside(locs []located) bool {
	seenIn := false
	seenOut := false
	for _, loc := range locs {
		in := loc.size > 0 && inside(c.tree, loc.off, int64(loc.size), c.size)
		if in {
			if seenOut {
				return false
			}
			seenIn = true
			continue
		}
		seenOut = true
	}
	return seenIn
}

// rawAudioLayout places a single ulaw or alaw chunk at the start of the
// only mdat when every listed offset misses that payload.
func (c *collector) rawAudioLayout(fourcc string, st *mp4io.SampleTable, sizes []uint32) (int64, bool) {
	if fourcc != "ulaw" && fourcc != "alaw" {
		return 0, false
	}
	if c.tree == nil || c.tree.Movie == nil || len(c.tree.Movie.Tracks) != 1 || len(c.tree.Mdat) != 1 {
		return 0, false
	}
	if st == nil || st.SampleToChunk == nil || len(st.SampleToChunk.Entries) != 1 || len(sizes) == 0 {
		return 0, false
	}
	e := st.SampleToChunk.Entries[0]
	if e.FirstChunk != 1 || e.SamplesPerChunk != uint32(len(sizes)) {
		return 0, false
	}
	var sum int64
	for _, s := range sizes {
		sum += int64(s)
	}
	m := c.tree.Mdat[0]
	payload := m.Actual - int64(m.HeaderLen)
	if sum <= 0 || sum > payload {
		return 0, false
	}
	return m.Offset + int64(m.HeaderLen), true
}

func tagString(t mp4io.Tag) string {
	b := [4]byte{byte(t >> 24), byte(t >> 16), byte(t >> 8), byte(t)}
	return string(b[:])
}

func trakNodes(moov *boxtree.Node) []*boxtree.Node {
	if moov == nil {
		return nil
	}
	var out []*boxtree.Node
	for _, c := range moov.Children {
		if string(c.FourCC[:]) == "trak" {
			out = append(out, c)
		}
	}
	return out
}

func findFour(n *boxtree.Node, want string) *boxtree.Node {
	if n == nil {
		return nil
	}
	if string(n.FourCC[:]) == want {
		return n
	}
	for _, c := range n.Children {
		if x := findFour(c, want); x != nil {
			return x
		}
	}
	return nil
}

func readExact(r io.ReaderAt, off, n int64) ([]byte, error) {
	if n <= 0 || n > 32<<20 {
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

func hasBox(b []byte, typ string) bool {
	_, ok := boxPayload(b, typ)
	return ok
}

func frmaPayload(b []byte) string {
	p, ok := boxPayload(b, "frma")
	if !ok || len(p) < 4 {
		return ""
	}
	return string(p[:4])
}

func boxPayload(b []byte, typ string) ([]byte, bool) {
	for i := 0; i+8 <= len(b); i++ {
		if string(b[i+4:i+8]) != typ {
			continue
		}
		sz := int(binary.BigEndian.Uint32(b[i:]))
		if sz < 8 || i+sz > len(b) {
			continue
		}
		return b[i+8 : i+sz], true
	}
	return nil, false
}
