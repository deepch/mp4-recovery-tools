package boxtree

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/deepch/mp4-recovery-tools/internal/identify"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/vdk/codec/h264parser"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

const pictureReadMax = 8 << 20

// pickDescribed chooses the movie whose parameter set parses and whose
// pictures still chain. A real moov wins when the counts match.
func (t *Tree) pickDescribed(r io.ReaderAt, good, hidden []moovCand) (moovCand, bool) {
	var best described
	found := false
	consider := func(c moovCand, real bool) {
		chains, param := t.pictureScore(r, c.m)
		if !param || chains < 1 {
			return
		}
		d := described{cand: c, chains: chains, real: real}
		if !found || betterDescribed(d, best) {
			best = d
			found = true
		}
	}
	for _, c := range good {
		consider(c, true)
	}
	for _, c := range hidden {
		consider(c, false)
	}
	if !found {
		return moovCand{}, false
	}
	return best.cand, true
}

type described struct {
	cand   moovCand
	chains int
	real   bool
}

func betterDescribed(a, b described) bool {
	if a.chains != b.chains {
		return a.chains > b.chains
	}
	if a.real != b.real {
		return a.real
	}
	return preferMoov(a.cand, b.cand)
}

func (t *Tree) installDescribed(best moovCand, good, hidden []moovCand) {
	if listed(good, best.n) {
		t.useMoov(best, good)
		return
	}
	t.Moov = best.n
	t.Movie = best.m
	t.Kind = identify.KindProgressive
	for _, c := range good {
		t.warnDropped(c)
	}
	for _, c := range hidden {
		if c.n == best.n {
			continue
		}
		t.warnDropped(c)
	}
}

func listed(cands []moovCand, n *Node) bool {
	for _, c := range cands {
		if c.n == n {
			return true
		}
	}
	return false
}

func (t *Tree) warnDropped(c moovCand) {
	if c.n == nil {
		return
	}
	t.Warnings = append(t.Warnings, report.Warning{
		Code:   report.WarnMoovDuplicate,
		Offset: c.n.Offset,
		Detail: fmt.Sprintf("dropped moov at %d, samples %d", c.n.Offset, c.promised),
	})
}

// pictureScore counts video samples whose length prefixes chain, and reports
// whether a parameter set in avcC parses.
func (t *Tree) pictureScore(r io.ReaderAt, m *mp4io.Movie) (chains int, param bool) {
	if m == nil || r == nil {
		return 0, false
	}
	for _, tr := range m.Tracks {
		st := trackTable(tr)
		if st == nil || st.SampleDesc == nil {
			continue
		}
		if !trackParameterSet(st) {
			continue
		}
		param = true
		if st.SampleSize == nil || st.SampleSize.SampleSize != 0 || st.ChunkOffset == nil || st.SampleToChunk == nil {
			continue
		}
		locs := locateSamples(st.ChunkOffset.Entries, st.SampleToChunk.Entries, st.SampleSize.Entries)
		for _, loc := range locs {
			if loc.size < 5 || int64(loc.size) > pictureReadMax {
				continue
			}
			if !inMdat(t.Mdat, loc.off, int64(loc.size)) {
				continue
			}
			buf, err := readSpan(r, loc.off, int64(loc.size))
			if err != nil {
				continue
			}
			if avcChain(buf) {
				chains++
			}
		}
	}
	return chains, param
}

func trackParameterSet(st *mp4io.SampleTable) bool {
	raw := entryAVCC(st)
	sps, pps := avcRecord(raw)
	if len(sps) < 4 || len(pps) < 1 || sps[0]&0x1f != 7 {
		return false
	}
	_, err := h264parser.ParseSPS(sps)
	return err == nil
}

func entryAVCC(st *mp4io.SampleTable) []byte {
	if st == nil || st.SampleDesc == nil {
		return nil
	}
	if d := st.SampleDesc.AVC1Desc; d != nil && d.Conf != nil {
		return d.Conf.Data
	}
	for _, u := range st.SampleDesc.Unknowns {
		d, ok := u.(*mp4io.Dummy)
		if !ok || !damagedFourCC(d.Tag_) {
			continue
		}
		if raw, ok := visualChild(d.Data, "avcC"); ok {
			return raw
		}
	}
	return nil
}

// damagedFourCC is a sample-entry tag with a byte outside the printable range.
// A renamed tag such as av01 stays a normal unsupported entry.
func damagedFourCC(tag mp4io.Tag) bool {
	b := [4]byte{byte(tag >> 24), byte(tag >> 16), byte(tag >> 8), byte(tag)}
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			return true
		}
	}
	return false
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

func avcRecord(raw []byte) (sps, pps []byte) {
	if len(raw) < 7 {
		return nil, nil
	}
	nSPS := int(raw[5] & 0x1f)
	if nSPS < 1 {
		return nil, nil
	}
	o := 6
	var ok bool
	sps, o, ok = takeNAL(raw, o)
	if !ok {
		return nil, nil
	}
	for i := 1; i < nSPS; i++ {
		_, o, ok = takeNAL(raw, o)
		if !ok {
			return nil, nil
		}
	}
	if o >= len(raw) {
		return nil, nil
	}
	nPPS := int(raw[o])
	o++
	if nPPS < 1 {
		return nil, nil
	}
	pps, _, ok = takeNAL(raw, o)
	if !ok {
		return nil, nil
	}
	return sps, pps
}

func takeNAL(b []byte, o int) ([]byte, int, bool) {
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

func avcChain(sample []byte) bool {
	if len(sample) < 5 {
		return false
	}
	pos := 0
	for pos < len(sample) {
		if pos+4 > len(sample) {
			return false
		}
		n := int(binary.BigEndian.Uint32(sample[pos:]))
		if n < 1 || n > 2<<20 || pos+4+n > len(sample) {
			return false
		}
		nal := sample[pos+4]
		if nal&0x80 != 0 {
			return false
		}
		switch nal & 0x1f {
		case 1, 5, 6, 7, 8, 9:
		default:
			return false
		}
		pos += 4 + n
	}
	return true
}
