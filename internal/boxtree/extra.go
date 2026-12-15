package boxtree

import (
	"encoding/hex"
	"fmt"
	"io"
	"strings"

	"github.com/deepch/mp4-recovery-tools/internal/identify"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/vdk/format/mp4"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

func (t *Tree) chooseMoov(r io.ReaderAt) {
	var nodes []*Node
	for _, n := range t.Root {
		if cc(n.FourCC) == "moov" {
			nodes = append(nodes, n)
		}
	}
	if len(nodes) == 0 {
		if brand := t.stillImage(); brand != "" {
			t.ImageBrand = brand
			return
		}
		if report.Has(t.Warnings, report.WarnBoxTooDeep) {
			return
		}
	}
	var good []moovCand
	for _, n := range nodes {
		if n.Actual < 8 || n.Actual > maxTypedBox {
			continue
		}
		if !complete(n) && !n.Truncated {
			continue
		}
		b, err := boxBytes(r, n)
		if err != nil {
			continue
		}
		m := readMovie(b, int(n.Offset))
		if m == nil {
			continue
		}
		usable, promised, mono := scoreMoov(m, t.Mdat)
		good = append(good, moovCand{n: n, m: m, usable: usable, promised: promised, mono: mono})
	}
	// A copy with a parameter set and chaining pictures wins. A real moov
	// wins a tie. A free or skip body is the movie when it is that copy,
	// or when no real moov yields samples. A parsed moov that could not be
	// scored, such as one whose chunk offsets are 64-bit, is still the movie.
	hidden := t.disguisedMovies(r)
	if len(hidden) > 0 || len(good) > 1 {
		if best, ok := t.pickDescribed(r, good, hidden); ok {
			t.installDescribed(best, good, hidden)
			return
		}
	}
	if best, ok := pickUsable(good); ok {
		t.useMoov(best, good)
		return
	}
	if best, ok := pickUsable(hidden); ok {
		t.Moov = best.n
		t.Movie = best.m
		t.Kind = identify.KindProgressive
		return
	}
	if len(good) > 0 {
		best := good[0]
		for i := 1; i < len(good); i++ {
			if preferMoov(good[i], best) {
				best = good[i]
			}
		}
		t.useMoov(best, good)
		return
	}
	if len(nodes) == 0 {
		if brand := t.stillImage(); brand != "" {
			t.ImageBrand = brand
			return
		}
		if report.Has(t.Warnings, report.WarnBoxTooDeep) {
			return
		}
		t.Warnings = append(t.Warnings, report.Warning{Code: report.WarnMoovMissing})
		return
	}
	t.Moov = nodes[0]
	t.Warnings = append(t.Warnings, report.Warning{Code: report.WarnMoovTruncated, Offset: nodes[0].Offset})
}

func (t *Tree) useMoov(best moovCand, all []moovCand) {
	t.Moov = best.n
	t.Movie = best.m
	if best.n.Truncated {
		t.Warnings = append(t.Warnings, report.Warning{
			Code:   report.WarnMoovTruncated,
			Offset: best.n.Offset,
		})
	}
	if len(all) < 2 {
		return
	}
	for _, c := range all {
		if c.n == best.n {
			continue
		}
		t.Warnings = append(t.Warnings, report.Warning{
			Code:   report.WarnMoovDuplicate,
			Offset: c.n.Offset,
			Detail: fmt.Sprintf("dropped moov at %d, samples %d", c.n.Offset, c.promised),
		})
	}
}

func pickUsable(good []moovCand) (moovCand, bool) {
	if len(good) == 0 {
		return moovCand{}, false
	}
	best := 0
	for i := 1; i < len(good); i++ {
		if preferMoov(good[i], good[best]) {
			best = i
		}
	}
	if good[best].usable < 1 {
		return moovCand{}, false
	}
	return good[best], true
}

// disguisedMovies is a free or skip box whose body starts with mvhd and
// contains a trak. It is not considered while a real moov yields samples.
func (t *Tree) disguisedMovies(r io.ReaderAt) []moovCand {
	var out []moovCand
	for _, n := range t.Root {
		if n == nil || (cc(n.FourCC) != "free" && cc(n.FourCC) != "skip") || !movieShaped(n) {
			continue
		}
		if n.Actual < 8 || n.Actual > maxTypedBox {
			continue
		}
		b, err := boxBytes(r, n)
		if err != nil {
			continue
		}
		m := readMovie(b, int(n.Offset))
		if m == nil {
			continue
		}
		usable, promised, mono := scoreMoov(m, t.Mdat)
		out = append(out, moovCand{n: n, m: m, usable: usable, promised: promised, mono: mono})
	}
	return out
}

func movieShaped(n *Node) bool {
	if n == nil || len(n.Children) == 0 || n.Children[0] == nil {
		return false
	}
	if n.Children[0].Offset != n.Offset+int64(n.HeaderLen) || cc(n.Children[0].FourCC) != "mvhd" {
		return false
	}
	for _, c := range n.Children {
		if c != nil && cc(c.FourCC) == "trak" {
			return true
		}
	}
	return false
}

type moovCand struct {
	n                *Node
	m                *mp4io.Movie
	usable, promised int
	mono             bool
}

func preferMoov(a, b moovCand) bool {
	if a.usable != b.usable {
		return a.usable > b.usable
	}
	if a.mono != b.mono {
		return a.mono
	}
	return a.n.Offset > b.n.Offset
}

func scoreMoov(m *mp4io.Movie, mdats []*Node) (usable, promised int, mono bool) {
	mono = true
	if m == nil {
		return 0, 0, false
	}
	for _, tr := range m.Tracks {
		st := trackTable(tr)
		if st == nil || st.SampleSize == nil || st.SampleSize.SampleSize != 0 {
			continue
		}
		sizes := st.SampleSize.Entries
		promised += len(sizes)
		if st.ChunkOffset == nil || st.SampleToChunk == nil || len(st.ChunkOffset.Entries) == 0 {
			if len(sizes) > 0 {
				mono = false
			}
			continue
		}
		locs := locateSamples(st.ChunkOffset.Entries, st.SampleToChunk.Entries, sizes)
		var prev int64 = -1
		hit := 0
		for _, loc := range locs {
			if !inMdat(mdats, loc.off, int64(loc.size)) {
				mono = false
				continue
			}
			if prev >= 0 && loc.off < prev {
				mono = false
			}
			prev = loc.off
			hit++
		}
		if hit != len(sizes) {
			mono = false
		}
		usable += hit
	}
	return usable, promised, mono
}

func trackTable(tr *mp4io.Track) *mp4io.SampleTable {
	if tr == nil || tr.Media == nil || tr.Media.Info == nil {
		return nil
	}
	return tr.Media.Info.Sample
}

type sampleLoc struct {
	off  int64
	size uint32
}

func locateSamples(chunks []uint32, entries []mp4io.SampleToChunkEntry, sizes []uint32) []sampleLoc {
	if len(entries) == 0 || len(chunks) == 0 {
		return nil
	}
	for _, e := range entries {
		if e.FirstChunk < 1 {
			return nil
		}
	}
	if libraryChunkTable(entries) {
		offsets := make([]int64, len(chunks))
		for i, c := range chunks {
			offsets[i] = int64(c)
		}
		got, err := mp4.SamplesFromTable(
			&mp4io.SampleToChunk{Entries: entries},
			&mp4io.SampleSize{Entries: sizes},
			offsets,
		)
		if err == nil {
			out := make([]sampleLoc, len(got))
			for i, s := range got {
				out[i] = sampleLoc{off: s.Offset, size: s.Size}
			}
			return out
		}
	}
	return locateSamplesWalk(chunks, entries, sizes)
}

// libraryChunkTable is true when SamplesFromTable walks the same chunks as
// the local fallback: the first chunk is 1 and later rows move forward.
func libraryChunkTable(entries []mp4io.SampleToChunkEntry) bool {
	if len(entries) == 0 || entries[0].FirstChunk != 1 {
		return false
	}
	prev := entries[0].FirstChunk
	for _, e := range entries[1:] {
		if e.FirstChunk <= prev {
			return false
		}
		prev = e.FirstChunk
	}
	return true
}

func locateSamplesWalk(chunks []uint32, entries []mp4io.SampleToChunkEntry, sizes []uint32) []sampleLoc {
	spc := make([]uint32, len(chunks))
	for i, e := range entries {
		if e.FirstChunk < 1 {
			return nil
		}
		end := len(chunks) + 1
		if i+1 < len(entries) {
			end = int(entries[i+1].FirstChunk)
		}
		for c := int(e.FirstChunk); c < end && c <= len(chunks); c++ {
			spc[c-1] = e.SamplesPerChunk
		}
	}
	var out []sampleLoc
	si := 0
	for ci, off := range chunks {
		pos := int64(off)
		n := int(spc[ci])
		for k := 0; k < n; k++ {
			if si >= len(sizes) {
				return out
			}
			out = append(out, sampleLoc{off: pos, size: sizes[si]})
			pos += int64(sizes[si])
			si++
		}
	}
	return out
}

func inMdat(mdats []*Node, start, size int64) bool {
	if size <= 0 || start < 0 {
		return false
	}
	end := start + size
	for _, m := range mdats {
		p0 := m.Offset + int64(m.HeaderLen)
		p1 := m.Offset + m.Actual
		if start >= p0 && end <= p1 {
			return true
		}
	}
	return false
}

func (t *Tree) noteBrand(r io.ReaderAt) {
	if t.Movie == nil {
		return
	}
	t.captureBrands(r)
	var f *Node
	for _, n := range t.Root {
		if cc(n.FourCC) == "ftyp" && n.Actual >= 8 {
			f = n
			break
		}
	}
	if f == nil {
		t.Warnings = append(t.Warnings, report.Warning{
			Code:   report.WarnBrandMissing,
			Detail: "there was no brand, wrote isom",
		})
		return
	}
	b, err := readSpan(r, f.Offset, f.Actual)
	if err != nil || len(b) < 8 {
		t.Warnings = append(t.Warnings, report.Warning{
			Code:   report.WarnBrandMissing,
			Detail: "there was no brand, wrote isom",
		})
		return
	}
	payload := b[f.HeaderLen:]
	if len(payload) >= 4 && allZero(payload[:4]) {
		t.Warnings = append(t.Warnings, report.Warning{
			Code:   report.WarnBrandSubstituted,
			Detail: "substituted brand isom",
		})
		return
	}
	if len(payload) < 4 || !printable(fourBytes(payload[:4])) {
		t.Warnings = append(t.Warnings, report.Warning{
			Code:   report.WarnBrandMissing,
			Detail: "there was no brand, wrote isom",
		})
		return
	}
	if len(payload) >= 8 && (len(payload)-8)%4 == 0 {
		t.noteFragmentBrand()
		return
	}
	t.Warnings = append(t.Warnings, report.Warning{
		Code:   report.WarnBrandTruncated,
		Detail: "brands " + strings.Join(listedBrands(b, f.HeaderLen, int(f.Offset), payload), " "),
	})
}

func listedBrands(b []byte, headerLen, offset int, payload []byte) []string {
	if _, brands, ok := brandsFrom(b, headerLen, offset); ok && len(brands) > 0 {
		return brands
	}
	brands := []string{string(payload[:4])}
	if len(payload) <= 8 {
		return brands
	}
	compat := payload[8:]
	for len(compat) >= 4 {
		if printable(fourBytes(compat[:4])) && !allZero(compat[:4]) {
			brands = append(brands, string(compat[:4]))
		}
		compat = compat[4:]
	}
	return brands
}

func (t *Tree) noteFree() {
	if t.Movie == nil {
		return
	}
	var n int64
	var walk func(*Node)
	walk = func(node *Node) {
		if node == nil {
			return
		}
		switch cc(node.FourCC) {
		case "free", "skip":
			if node == t.Moov {
				for _, c := range node.Children {
					walk(c)
				}
				return
			}
			body := node.Actual - int64(node.HeaderLen)
			if body > 0 {
				n += body
			}
		}
		for _, c := range node.Children {
			walk(c)
		}
	}
	for _, node := range t.Root {
		walk(node)
	}
	if n <= 0 {
		return
	}
	t.Warnings = append(t.Warnings, report.Warning{
		Code:   report.WarnFreeSkip,
		Detail: fmt.Sprintf("dropped %d free/skip bytes", n),
	})
}

func (t *Tree) noteTail(r io.ReaderAt, size int64) {
	if t.TailTruncated || len(t.Root) == 0 || size <= 0 {
		return
	}
	last := t.Root[len(t.Root)-1]
	pos := last.Offset + last.Actual
	if pos >= size {
		return
	}
	n := size - pos
	want := n
	if want > 16 {
		want = 16
	}
	buf := make([]byte, want)
	_, _ = r.ReadAt(buf, pos)
	t.Warnings = append(t.Warnings, report.Warning{
		Code:   report.WarnTailExtra,
		Offset: pos,
		Detail: fmt.Sprintf("tail %d bytes, %x", n, buf),
	})
}

func (t *Tree) noteUUID(r io.ReaderAt) {
	var ids []string
	var keep [][]byte
	for _, n := range t.Root {
		if n == nil || cc(n.FourCC) != "uuid" || n.UUID == nil {
			continue
		}
		ids = append(ids, hex.EncodeToString(n.UUID[:]))
		if overlapsMdat(n, t.Mdat) {
			continue
		}
		raw, err := readSpan(r, n.Offset, n.Actual)
		if err != nil {
			continue
		}
		keep = append(keep, raw)
	}
	if len(ids) == 0 {
		return
	}
	t.UUIDs = keep
	t.Warnings = append(t.Warnings, report.Warning{
		Code:   report.WarnUUID,
		Detail: strings.Join(ids, " "),
	})
}

func (t *Tree) noteUnknown() {
	var parts []string
	for _, n := range t.Root {
		if n == nil || knownTop(n.FourCC) {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s %d", cc(n.FourCC), n.Actual))
	}
	if len(parts) == 0 {
		return
	}
	t.Warnings = append(t.Warnings, report.Warning{
		Code:   report.WarnUnknownBox,
		Detail: "skipped " + strings.Join(parts, ", "),
	})
}

func (t *Tree) noteDuration() {
	m := t.Movie
	if m == nil || m.Header == nil || m.Header.TimeScale <= 0 {
		return
	}
	movieScale := int64(m.Header.TimeScale)
	oldMs := ticksToMs(int64(m.Header.Duration), movieScale)
	var maxMs int64
	mismatch := false
	for _, tr := range m.Tracks {
		sum, step, scale, ok := trackTiming(tr)
		if !ok || step <= 0 || scale <= 0 {
			continue
		}
		sampleMs := ticksToMs(sum, scale)
		oneMs := ticksToMs(step, scale)
		if sampleMs > maxMs {
			maxMs = sampleMs
		}
		if widerThan(oldMs, sampleMs, oneMs) {
			mismatch = true
		}
		if tr.Header != nil && widerThan(ticksToMs(int64(tr.Header.Duration), movieScale), sampleMs, oneMs) {
			mismatch = true
		}
		if tr.Media != nil && tr.Media.Header != nil && tr.Media.Header.TimeScale > 0 {
			md := ticksToMs(int64(tr.Media.Header.Duration), int64(tr.Media.Header.TimeScale))
			if widerThan(md, sampleMs, oneMs) {
				mismatch = true
			}
		}
	}
	if !mismatch {
		return
	}
	t.Warnings = append(t.Warnings, report.Warning{
		Code:   report.WarnDurationMismatch,
		Detail: fmt.Sprintf("old %d ms, new %d ms", oldMs, maxMs),
	})
}

func trackTiming(tr *mp4io.Track) (sum, step, scale int64, ok bool) {
	if tr == nil || tr.Media == nil || tr.Media.Header == nil || tr.Media.Info == nil || tr.Media.Info.Sample == nil {
		return 0, 0, 0, false
	}
	stts := tr.Media.Info.Sample.TimeToSample
	if stts == nil || len(stts.Entries) == 0 {
		return 0, 0, 0, false
	}
	for _, e := range stts.Entries {
		sum += int64(e.Count) * int64(e.Duration)
		if int64(e.Duration) > step {
			step = int64(e.Duration)
		}
	}
	return sum, step, int64(tr.Media.Header.TimeScale), true
}

func ticksToMs(ticks, scale int64) int64 {
	if scale <= 0 || ticks <= 0 {
		return 0
	}
	return ticks * 1000 / scale
}

func widerThan(a, b, one int64) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d > one
}

func overlapsMdat(n *Node, mdats []*Node) bool {
	a0 := n.Offset
	a1 := n.Offset + n.Actual
	for _, m := range mdats {
		if m == nil {
			continue
		}
		b0 := m.Offset
		b1 := m.Offset + m.Actual
		if a0 < b1 && b0 < a1 {
			return true
		}
	}
	return false
}

func knownTop(b [4]byte) bool {
	switch cc(b) {
	case "ftyp", "moov", "mdat", "moof", "free", "skip", "uuid", "sidx", "mfra", "styp", "wide":
		return true
	default:
		return false
	}
}

func fourBytes(b []byte) [4]byte {
	var out [4]byte
	copy(out[:], b)
	return out
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

func (t *Tree) captureBrands(r io.ReaderAt) {
	if t.Major != "" || len(t.Brands) > 0 {
		return
	}
	var f *Node
	for _, n := range t.Root {
		if cc(n.FourCC) == "ftyp" && n.Actual >= int64(n.HeaderLen)+8 {
			f = n
			break
		}
	}
	if f == nil {
		return
	}
	b, err := readSpan(r, f.Offset, f.Actual)
	if err != nil || len(b) < f.HeaderLen+8 {
		return
	}
	major, brands, ok := brandsFrom(b, f.HeaderLen, int(f.Offset))
	if !ok {
		return
	}
	t.Major = major
	t.Brands = brands
}

func (t *Tree) noteFragmentBrand() {
	var old []string
	seen := map[string]bool{}
	add := func(b string) {
		if !fragmentBrand(b) || seen[b] {
			return
		}
		seen[b] = true
		old = append(old, b)
	}
	add(t.Major)
	for _, b := range t.Brands {
		add(b)
	}
	if len(old) == 0 {
		return
	}
	t.Warnings = append(t.Warnings, report.Warning{
		Code:   report.WarnBrandSubstituted,
		Detail: "brand changed from " + strings.Join(old, " ") + " to isom",
	})
}

func fragmentBrand(b string) bool {
	switch b {
	case "iso5", "iso6", "dash":
		return true
	default:
		return false
	}
}

func (t *Tree) stillImage() string {
	if !t.hasTop("meta") {
		return ""
	}
	if stillBrand(t.Major) {
		return t.Major
	}
	for _, b := range t.Brands {
		if stillBrand(b) {
			return b
		}
	}
	return ""
}

func (t *Tree) hasTop(name string) bool {
	for _, n := range t.Root {
		if cc(n.FourCC) == name {
			return true
		}
	}
	return false
}

func stillBrand(b string) bool {
	switch b {
	case "heic", "avif", "mif1", "msf1":
		return true
	default:
		return false
	}
}
