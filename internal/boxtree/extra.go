package boxtree

import (
	"fmt"
	"io"
	"strings"

	"github.com/deepch/mp4-recovery-tools/internal/report"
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
		t.Warnings = append(t.Warnings, report.Warning{Code: report.WarnMoovMissing})
		return
	}
	var good []moovCand
	for _, n := range nodes {
		if !complete(n) {
			continue
		}
		b, err := readSpan(r, n.Offset, n.Actual)
		if err != nil {
			continue
		}
		m := &mp4io.Movie{}
		if _, err := m.Unmarshal(b, int(n.Offset)); err != nil {
			continue
		}
		usable, promised, mono := scoreMoov(m, t.Mdat)
		good = append(good, moovCand{n: n, m: m, usable: usable, promised: promised, mono: mono})
	}
	if len(good) == 0 {
		t.Moov = nodes[0]
		t.Warnings = append(t.Warnings, report.Warning{Code: report.WarnMoovTruncated, Offset: nodes[0].Offset})
		return
	}
	best := 0
	for i := 1; i < len(good); i++ {
		if preferMoov(good[i], good[best]) {
			best = i
		}
	}
	t.Moov = good[best].n
	t.Movie = good[best].m
	if len(good) < 2 {
		return
	}
	for i, c := range good {
		if i == best {
			continue
		}
		t.Warnings = append(t.Warnings, report.Warning{
			Code:   report.WarnMoovDuplicate,
			Offset: c.n.Offset,
			Detail: fmt.Sprintf("dropped moov at %d, samples %d", c.n.Offset, c.promised),
		})
	}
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
		return
	}
	brands := []string{string(payload[:4])}
	if len(payload) > 8 {
		compat := payload[8:]
		for len(compat) >= 4 {
			if printable(fourBytes(compat[:4])) && !allZero(compat[:4]) {
				brands = append(brands, string(compat[:4]))
			}
			compat = compat[4:]
		}
	}
	t.Warnings = append(t.Warnings, report.Warning{
		Code:   report.WarnBrandTruncated,
		Detail: "brands " + strings.Join(brands, " "),
	})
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
