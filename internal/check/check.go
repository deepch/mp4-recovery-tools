// Package check re-reads a file this program just wrote.
package check

import (
	"io"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

// File accepts one progressive MP4. A bad size, a gap in mdat, or a last
// sample stored with duration 0 is inconsistent_output.
func File(r io.ReaderAt, size int64) error {
	if r == nil || size <= 0 {
		return report.Errorf(report.ErrInconsistent, "empty output")
	}
	tree, err := boxtree.Walk(r, size, boxtree.Options{Strict: true})
	if err != nil {
		return report.Errorf(report.ErrInconsistent, "box tree: %v", err)
	}
	if tree == nil || report.Has(tree.Warnings, report.WarnBadBoxSize) || report.Has(tree.Warnings, report.WarnResync) {
		return report.Errorf(report.ErrInconsistent, "box tree")
	}
	if len(tree.Root) == 0 || four(tree.Root[0].FourCC) != "ftyp" {
		return report.Errorf(report.ErrInconsistent, "ftyp is not first")
	}
	if four(tree.Root[len(tree.Root)-1].FourCC) != "moov" {
		return report.Errorf(report.ErrInconsistent, "moov is not last")
	}
	if countFour(tree.Root, "moov") != 1 || tree.Moov == nil || tree.Movie == nil || tree.Movie.Header == nil {
		return report.Errorf(report.ErrInconsistent, "moov")
	}
	if len(tree.Mdat) != 1 || len(tree.Moof) != 0 {
		return report.Errorf(report.ErrInconsistent, "mdat or moof")
	}
	mdat := tree.Mdat[0]
	pay0 := mdat.Offset + int64(mdat.HeaderLen)
	pay1 := mdat.Offset + mdat.Actual
	if pay1 < pay0 || pay1 > size {
		return report.Errorf(report.ErrInconsistent, "mdat span")
	}
	var spans []span
	var maxDur int64
	samples := 0
	mvhd := int64(tree.Movie.Header.TimeScale)
	if mvhd <= 0 {
		return report.Errorf(report.ErrInconsistent, "mvhd timescale")
	}
	for _, tr := range tree.Movie.Tracks {
		off, sz, dur, err := expand(tr)
		if err != nil {
			return err
		}
		if len(dur) == 0 || dur[len(dur)-1] == 0 {
			return report.Errorf(report.ErrInconsistent, "last sample duration is 0")
		}
		if video(tr) {
			st := tr.Media.Info.Sample
			if st.SyncSample == nil || len(st.SyncSample.Entries) == 0 {
				return report.Errorf(report.ErrInconsistent, "video has no sync sample")
			}
			for _, n := range st.SyncSample.Entries {
				if n < 1 || int(n) > len(sz) {
					return report.Errorf(report.ErrInconsistent, "stss")
				}
			}
		}
		var ticks int64
		for i, s := range sz {
			start := off[i]
			end := start + int64(s)
			if start < pay0 || end > pay1 {
				return report.Errorf(report.ErrInconsistent, "sample outside mdat")
			}
			spans = append(spans, span{off: start, size: int64(s)})
			ticks += int64(dur[i])
		}
		ts := int64(tr.Media.Header.TimeScale)
		if ts <= 0 {
			return report.Errorf(report.ErrInconsistent, "mdhd timescale")
		}
		d := rescale(ticks, ts, mvhd)
		if d > maxDur {
			maxDur = d
		}
		samples += len(sz)
	}
	if samples == 0 {
		return report.Errorf(report.ErrInconsistent, "no samples")
	}
	if int64(tree.Movie.Header.Duration) != maxDur {
		return report.Errorf(report.ErrInconsistent, "mvhd duration")
	}
	if !packed(spans, pay0, pay1) {
		return report.Errorf(report.ErrInconsistent, "mdat is not packed")
	}
	return nil
}

type span struct {
	off  int64
	size int64
}

func expand(tr *mp4io.Track) ([]int64, []uint32, []uint32, error) {
	if tr == nil || tr.Media == nil || tr.Media.Header == nil || tr.Media.Info == nil || tr.Media.Info.Sample == nil {
		return nil, nil, nil, report.Errorf(report.ErrInconsistent, "track")
	}
	st := tr.Media.Info.Sample
	if st.ChunkOffset == nil || st.SampleSize == nil || st.SampleToChunk == nil || st.TimeToSample == nil {
		return nil, nil, nil, report.Errorf(report.ErrInconsistent, "sample table")
	}
	if st.SampleSize.SampleSize != 0 || len(st.SampleSize.Entries) == 0 {
		return nil, nil, nil, report.Errorf(report.ErrInconsistent, "stsz")
	}
	chunks := st.ChunkOffset.Entries
	for i := 1; i < len(chunks); i++ {
		if chunks[i] <= chunks[i-1] {
			return nil, nil, nil, report.Errorf(report.ErrInconsistent, "stco is not increasing")
		}
	}
	sz := st.SampleSize.Entries
	spc := make([]uint32, len(chunks))
	entries := st.SampleToChunk.Entries
	if len(entries) == 0 {
		return nil, nil, nil, report.Errorf(report.ErrInconsistent, "stsc")
	}
	for i, e := range entries {
		if e.FirstChunk < 1 || e.SamplesPerChunk == 0 {
			return nil, nil, nil, report.Errorf(report.ErrInconsistent, "stsc")
		}
		end := len(chunks) + 1
		if i+1 < len(entries) {
			end = int(entries[i+1].FirstChunk)
		}
		for c := int(e.FirstChunk); c < end && c <= len(chunks); c++ {
			spc[c-1] = e.SamplesPerChunk
		}
	}
	var offs []int64
	var sizes []uint32
	si := 0
	for ci, ch := range chunks {
		pos := int64(ch)
		n := int(spc[ci])
		if n <= 0 {
			return nil, nil, nil, report.Errorf(report.ErrInconsistent, "stsc")
		}
		for k := 0; k < n; k++ {
			if si >= len(sz) || sz[si] == 0 {
				return nil, nil, nil, report.Errorf(report.ErrInconsistent, "sample size")
			}
			offs = append(offs, pos)
			sizes = append(sizes, sz[si])
			pos += int64(sz[si])
			si++
		}
	}
	if si != len(sz) {
		return nil, nil, nil, report.Errorf(report.ErrInconsistent, "stsc does not cover stsz")
	}
	var durs []uint32
	for _, e := range st.TimeToSample.Entries {
		for i := uint32(0); i < e.Count && len(durs) < len(sz); i++ {
			durs = append(durs, e.Duration)
		}
	}
	if len(durs) != len(sz) {
		return nil, nil, nil, report.Errorf(report.ErrInconsistent, "stts")
	}
	return offs, sizes, durs, nil
}

func video(tr *mp4io.Track) bool {
	if tr.Media.Info.Video != nil {
		return true
	}
	if tr.Media.Handler != nil && string(tr.Media.Handler.SubType[:]) == "vide" {
		return true
	}
	return false
}

func packed(spans []span, pay0, pay1 int64) bool {
	if len(spans) == 0 {
		return false
	}
	sortSpans(spans)
	cursor := pay0
	var sum int64
	for _, s := range spans {
		if s.off != cursor || s.size <= 0 {
			return false
		}
		cursor += s.size
		sum += s.size
	}
	return cursor == pay1 && sum == pay1-pay0
}

func sortSpans(spans []span) {
	for i := 1; i < len(spans); i++ {
		j := i
		for j > 0 && spans[j].off < spans[j-1].off {
			spans[j], spans[j-1] = spans[j-1], spans[j]
			j--
		}
	}
}

func countFour(nodes []*boxtree.Node, typ string) int {
	n := 0
	for _, node := range nodes {
		if four(node.FourCC) == typ {
			n++
		}
	}
	return n
}

func four(b [4]byte) string { return string(b[:]) }

func rescale(v, from, to int64) int64 {
	if from == 0 || v == 0 {
		return 0
	}
	return v/from*to + (v%from)*to/from
}
