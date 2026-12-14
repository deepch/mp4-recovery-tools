package scenario

import (
	"bytes"
	"encoding/binary"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/salvage"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

// fragmentedTruncated builds two moof+mdat pairs from the seed and cuts the
// second mdat so its samples no longer fit. The first fragment stays.
func fragmentedTruncated(seed []byte) ([]byte, error) {
	tree, err := boxtree.Walk(bytes.NewReader(seed), int64(len(seed)), boxtree.Options{})
	if err != nil {
		return nil, err
	}
	if tree.Movie == nil {
		return nil, errMissing("movie")
	}
	media := salvage.Collect(bytes.NewReader(seed), int64(len(seed)), tree)
	if len(media.Tracks) < 2 {
		return nil, errMissing("tracks")
	}
	video := media.Tracks[0].Samples
	audio := media.Tracks[1].Samples
	if len(video) < 6 || len(audio) < 21 {
		return nil, errMissing("samples")
	}
	moov, err := strippedMoov(tree.Movie)
	if err != nil {
		return nil, err
	}
	ftyp := boxSlice(seed, "ftyp")
	if ftyp == nil {
		return nil, errMissing("ftyp")
	}
	moof1, mdat1, err := fragment(1, video[:5], audio[:20])
	if err != nil {
		return nil, err
	}
	moof2, mdat2, err := fragment(2, video[5:], audio[20:])
	if err != nil {
		return nil, err
	}
	if len(mdat2) < 18 {
		return nil, errMissing("mdat")
	}
	var file []byte
	file = append(file, ftyp...)
	file = append(file, moov...)
	file = append(file, moof1...)
	file = append(file, mdat1...)
	file = append(file, moof2...)
	// Leave the original mdat size field and keep ten payload bytes.
	file = append(file, mdat2[:18]...)
	return file, nil
}

func strippedMoov(m *mp4io.Movie) ([]byte, error) {
	raw := make([]byte, m.Len())
	m.Marshal(raw)
	cp := &mp4io.Movie{}
	if _, err := cp.Unmarshal(raw, 0); err != nil {
		return nil, err
	}
	for _, tr := range cp.Tracks {
		if tr.Media == nil || tr.Media.Info == nil || tr.Media.Info.Sample == nil {
			return nil, errMissing("sample table")
		}
		st := tr.Media.Info.Sample
		st.TimeToSample = nil
		st.SampleSize = nil
		st.ChunkOffset = nil
		st.SyncSample = nil
		st.CompositionOffset = nil
		st.SampleToChunk = &mp4io.SampleToChunk{
			Entries: []mp4io.SampleToChunkEntry{{
				FirstChunk:      1,
				SamplesPerChunk: 1,
				SampleDescId:    1,
			}},
		}
	}
	out := make([]byte, cp.Len())
	cp.Marshal(out)
	return out, nil
}

func fragment(seq uint32, video, audio []salvage.Sample) ([]byte, []byte, error) {
	mf := &mp4io.MovieFrag{
		Header: &mp4io.MovieFragHeader{Seqnum: seq},
		Tracks: []*mp4io.TrackFrag{traf(video), traf(audio)},
	}
	// The value does not change Len once the data-offset flag is set.
	// The first traf starts at the mdat payload. The second follows it.
	mf.Tracks[0].Run.DataOffset = uint32(mf.Len() + 8)
	mb := make([]byte, mf.Len())
	mf.Marshal(mb)
	var payload []byte
	for _, s := range video {
		payload = append(payload, s.Data...)
	}
	for _, s := range audio {
		payload = append(payload, s.Data...)
	}
	mdat := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(mdat[:4], uint32(len(mdat)))
	copy(mdat[4:8], "mdat")
	copy(mdat[8:], payload)
	return mb, mdat, nil
}

// fragmentedFile is a complete init plus two moof+mdat pairs.
// withMFRA appends an empty mfra after the last mdat.
func fragmentedFile(seed []byte, withMFRA bool) ([]byte, error) {
	tree, err := boxtree.Walk(bytes.NewReader(seed), int64(len(seed)), boxtree.Options{})
	if err != nil {
		return nil, err
	}
	if tree.Movie == nil {
		return nil, errMissing("movie")
	}
	media := salvage.Collect(bytes.NewReader(seed), int64(len(seed)), tree)
	if len(media.Tracks) < 2 {
		return nil, errMissing("tracks")
	}
	video := media.Tracks[0].Samples
	audio := media.Tracks[1].Samples
	if len(video) < 6 || len(audio) < 21 {
		return nil, errMissing("samples")
	}
	moov, err := strippedMoov(tree.Movie)
	if err != nil {
		return nil, err
	}
	moov, err = withMvex(moov)
	if err != nil {
		return nil, err
	}
	ftyp := boxSlice(seed, "ftyp")
	if ftyp == nil {
		return nil, errMissing("ftyp")
	}
	moof1, mdat1, err := fragment(1, video[:5], audio[:20])
	if err != nil {
		return nil, err
	}
	moof2, mdat2, err := fragment(2, video[5:], audio[20:])
	if err != nil {
		return nil, err
	}
	var file []byte
	file = append(file, ftyp...)
	file = append(file, moov...)
	file = append(file, moof1...)
	file = append(file, mdat1...)
	file = append(file, moof2...)
	file = append(file, mdat2...)
	if withMFRA {
		file = append(file, box("mfra", nil)...)
	}
	return file, nil
}

func withMvex(moov []byte) ([]byte, error) {
	h, ok := findType(moov, "mvhd")
	if !ok {
		return nil, errMissing("mvhd")
	}
	return insertGap(moov, h.off+h.size, mvexBox()), nil
}

func mvexBox() []byte {
	mx := &mp4io.MovieExtend{Tracks: []*mp4io.TrackExtend{
		{TrackId: 1, DefaultSampleDescIdx: 1},
		{TrackId: 2, DefaultSampleDescIdx: 1},
	}}
	b := make([]byte, mx.Len())
	mx.Marshal(b)
	return b
}

func traf(samples []salvage.Sample) *mp4io.TrackFrag {
	entries := make([]mp4io.TrackFragRunEntry, len(samples))
	for i, s := range samples {
		entries[i] = mp4io.TrackFragRunEntry{
			Duration: uint32(s.Ticks),
			Size:     uint32(len(s.Data)),
		}
	}
	return &mp4io.TrackFrag{
		Header: &mp4io.TrackFragHeader{},
		Run: &mp4io.TrackFragRun{
			Flags:            mp4io.TRUN_DATA_OFFSET | mp4io.TRUN_FIRST_SAMPLE_FLAGS | mp4io.TRUN_SAMPLE_DURATION | mp4io.TRUN_SAMPLE_SIZE,
			FirstSampleFlags: mp4io.TRUN_SAMPLE_DURATION | mp4io.TRUN_SAMPLE_SIZE,
			Entries:          entries,
		},
	}
}
