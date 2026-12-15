package salvage

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

// TestCollectFragmentUsesTrunFlags fails if the first sample flags are
// used as the field mask. Those flags are the first sample's sample
// flags. The box flags say every sample has a duration and a size.
func TestCollectFragmentUsesTrunFlags(t *testing.T) {
	t.Parallel()
	const flags = mp4io.TRUN_DATA_OFFSET | mp4io.TRUN_FIRST_SAMPLE_FLAGS |
		mp4io.TRUN_SAMPLE_DURATION | mp4io.TRUN_SAMPLE_SIZE
	rest := be32(0)                          // data offset, patched later
	rest = append(rest, be32(0x02000000)...) // first sample flags: sync
	rest = append(rest, be32(10)...)
	rest = append(rest, be32(5)...)
	rest = append(rest, be32(20)...)
	rest = append(rest, be32(6)...)
	payload := append(idr(5), idr(6)...)
	got := collectFragment(t, oneTraf(flags, 0, 2, rest), payload, nil)
	if len(got) != 2 || len(got[0].Data) != 5 || len(got[1].Data) != 6 {
		t.Fatalf("samples %d sizes %v", len(got), sizesOf(got))
	}
	if got[0].Ticks != 10 || got[1].Ticks != 20 {
		t.Fatalf("ticks %d %d", got[0].Ticks, got[1].Ticks)
	}
}

// TestCollectFragmentSignedComposition fails if a version 1 composition
// offset is read as an unsigned value.
func TestCollectFragmentSignedComposition(t *testing.T) {
	t.Parallel()
	const flags = mp4io.TRUN_DATA_OFFSET | mp4io.TRUN_SAMPLE_DURATION |
		mp4io.TRUN_SAMPLE_SIZE | mp4io.TRUN_SAMPLE_CTS
	rest := append(be32(0), be32(40)...)
	rest = append(rest, be32(5)...)
	rest = append(rest, be32(0xfffffffe)...) // -2
	media := collectFragmentMedia(t, oneTraf(flags, 1, 1, rest), idr(5), nil)
	got := videoOf(media)
	if len(got) != 1 || got[0].CttsTicks != -2 {
		t.Fatalf("samples %+v", got)
	}
	if len(media.Tracks) != 1 || !media.Tracks[0].WriteCtts {
		t.Fatal("composition time was not kept")
	}
}

// TestCollectFragmentUnsignedComposition fails if a version 0 composition
// offset with the high bit set is sign-extended.
func TestCollectFragmentUnsignedComposition(t *testing.T) {
	t.Parallel()
	const flags = mp4io.TRUN_DATA_OFFSET | mp4io.TRUN_SAMPLE_DURATION |
		mp4io.TRUN_SAMPLE_SIZE | mp4io.TRUN_SAMPLE_CTS
	rest := append(be32(0), be32(40)...)
	rest = append(rest, be32(5)...)
	rest = append(rest, be32(0x80000000)...)
	got := collectFragment(t, oneTraf(flags, 0, 1, rest), idr(5), nil)
	if len(got) != 1 || got[0].CttsTicks != int64(0x80000000) {
		t.Fatalf("ctts %v", cttsOf(got))
	}
}

// TestCollectFragmentTrexDefaults fails if a run that omits duration and
// size does not take those values from trex.
func TestCollectFragmentTrexDefaults(t *testing.T) {
	t.Parallel()
	trex := &mp4io.TrackExtend{
		TrackId:               1,
		DefaultSampleDescIdx:  1,
		DefaultSampleDuration: 30,
		DefaultSampleSize:     5,
	}
	moof := oneTraf(mp4io.TRUN_DATA_OFFSET, 0, 2, be32(0))
	got := collectFragment(t, moof, append(idr(5), idr(5)...), trex)
	if len(got) != 2 || len(got[0].Data) != 5 || len(got[1].Data) != 5 {
		t.Fatalf("samples %d sizes %v", len(got), sizesOf(got))
	}
	if got[0].Ticks != 30 || got[1].Ticks != 30 {
		t.Fatalf("ticks %d %d", got[0].Ticks, got[1].Ticks)
	}
}

// TestCollectFragmentTfhdBeforeTrex fails if a track fragment header
// default loses to trex.
func TestCollectFragmentTfhdBeforeTrex(t *testing.T) {
	t.Parallel()
	trex := &mp4io.TrackExtend{
		TrackId:               1,
		DefaultSampleDescIdx:  1,
		DefaultSampleDuration: 99,
		DefaultSampleSize:     99,
	}
	tfhd := tfhdBox(mp4io.TFHD_DEFAULT_BASE_IS_MOOF|
		mp4io.TFHD_DEFAULT_DURATION|mp4io.TFHD_DEFAULT_SIZE, 1,
		append(be32(11), be32(5)...))
	trun := trunBox(0, mp4io.TRUN_DATA_OFFSET, 1, be32(0))
	moof := moofBox(mfhdBox(1), trafBox(tfhd, trun))
	pointAtMdat(t, moof)
	got := collectFragment(t, moof, idr(5), trex)
	if len(got) != 1 || len(got[0].Data) != 5 || got[0].Ticks != 11 {
		t.Fatalf("samples %+v", got)
	}
}

// TestCollectFragmentCutTrunKeepsSamples fails if a trun that ends before
// its sample count drops the samples already built.
func TestCollectFragmentCutTrunKeepsSamples(t *testing.T) {
	t.Parallel()
	const flags = mp4io.TRUN_DATA_OFFSET | mp4io.TRUN_SAMPLE_DURATION | mp4io.TRUN_SAMPLE_SIZE
	// sample_count is 2. The box holds one sample.
	rest := append(be32(0), be32(10)...)
	rest = append(rest, be32(5)...)
	got := collectFragment(t, oneTraf(flags, 0, 2, rest), idr(5), nil)
	if len(got) != 1 || len(got[0].Data) != 5 || got[0].Ticks != 10 {
		t.Fatalf("samples %d sizes %v ticks %v", len(got), sizesOf(got), ticksOf(got))
	}
}

func collectFragment(t *testing.T, moof, payload []byte, trex *mp4io.TrackExtend) []Sample {
	t.Helper()
	return videoOf(collectFragmentMedia(t, moof, payload, trex))
}

func collectFragmentMedia(t *testing.T, moof, payload []byte, trex *mp4io.TrackExtend) Media {
	t.Helper()
	file := append(append(ftypOf(t), fragmentMovie(t, trex)...), moof...)
	file = append(file, mdatBox(payload)...)
	tree, err := boxtree.Walk(bytes.NewReader(file), int64(len(file)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return Collect(bytes.NewReader(file), int64(len(file)), tree)
}

func videoOf(m Media) []Sample {
	for _, tr := range m.Tracks {
		if tr.Kind == "video" {
			return tr.Samples
		}
	}
	return nil
}

func fragmentMovie(t *testing.T, trex *mp4io.TrackExtend) []byte {
	t.Helper()
	seed := readSeed(t)
	tree, err := boxtree.Walk(bytes.NewReader(seed), int64(len(seed)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if tree.Movie == nil {
		t.Fatal("seed has no movie")
	}
	raw := make([]byte, tree.Movie.Len())
	tree.Movie.Marshal(raw)
	cp := &mp4io.Movie{}
	if _, err := cp.Unmarshal(raw, 0); err != nil {
		t.Fatal(err)
	}
	for _, tr := range cp.Tracks {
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
	if trex != nil {
		cp.MovieExtend = &mp4io.MovieExtend{Tracks: []*mp4io.TrackExtend{trex}}
	}
	out := make([]byte, cp.Len())
	cp.Marshal(out)
	return out
}

func ftypOf(t *testing.T) []byte {
	t.Helper()
	seed := readSeed(t)
	if len(seed) < 8 || string(seed[4:8]) != "ftyp" {
		t.Fatal("seed has no ftyp")
	}
	n := int(binary.BigEndian.Uint32(seed[:4]))
	if n < 8 || n > len(seed) {
		t.Fatal("bad ftyp")
	}
	return append([]byte{}, seed[:n]...)
}

func oneTraf(flags uint32, version byte, count uint32, rest []byte) []byte {
	moof := moofBox(mfhdBox(1), trafBox(
		tfhdBox(mp4io.TFHD_DEFAULT_BASE_IS_MOOF, 1, nil),
		trunBox(version, flags, count, rest),
	))
	pointAtMdat(nil, moof)
	return moof
}

func pointAtMdat(t *testing.T, moof []byte) {
	if t != nil {
		t.Helper()
	}
	off := findBox(moof, "trun")
	if off < 0 || off+20 > len(moof) {
		if t != nil {
			t.Fatal("trun")
		}
		return
	}
	binary.BigEndian.PutUint32(moof[off+16:], uint32(len(moof)+8))
}

func idr(n int) []byte {
	b := bytes.Repeat([]byte{0}, n)
	if n > 4 {
		binary.BigEndian.PutUint32(b[:4], uint32(n-4))
		b[4] = 0x65
	}
	return b
}

func mdatBox(payload []byte) []byte {
	return box("mdat", payload)
}

func moofBox(children ...[]byte) []byte {
	return box("moof", bytes.Join(children, nil))
}

func trafBox(children ...[]byte) []byte {
	return box("traf", bytes.Join(children, nil))
}

func mfhdBox(seq uint32) []byte {
	body := make([]byte, 8)
	binary.BigEndian.PutUint32(body[4:], seq)
	return box("mfhd", body)
}

func tfhdBox(flags, trackID uint32, extra []byte) []byte {
	body := make([]byte, 8+len(extra))
	body[1] = byte(flags >> 16)
	body[2] = byte(flags >> 8)
	body[3] = byte(flags)
	binary.BigEndian.PutUint32(body[4:], trackID)
	copy(body[8:], extra)
	return box("tfhd", body)
}

func trunBox(version byte, flags, count uint32, rest []byte) []byte {
	body := make([]byte, 8+len(rest))
	body[0] = version
	body[1] = byte(flags >> 16)
	body[2] = byte(flags >> 8)
	body[3] = byte(flags)
	binary.BigEndian.PutUint32(body[4:], count)
	copy(body[8:], rest)
	return box("trun", body)
}

func box(tag string, body []byte) []byte {
	b := make([]byte, 8+len(body))
	binary.BigEndian.PutUint32(b[:4], uint32(len(b)))
	copy(b[4:8], tag)
	copy(b[8:], body)
	return b
}

func be32(v uint32) []byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	return b[:]
}

func findBox(b []byte, tag string) int {
	if len(b) < 8 {
		return -1
	}
	pos := 8
	if string(b[4:8]) == tag {
		return 0
	}
	end := len(b)
	for pos+8 <= end {
		sz := int(binary.BigEndian.Uint32(b[pos:]))
		if sz < 8 || pos+sz > end {
			return -1
		}
		if string(b[pos+4:pos+8]) == tag {
			return pos
		}
		if string(b[pos+4:pos+8]) == "traf" || string(b[pos+4:pos+8]) == "moof" {
			if inner := findBox(b[pos:pos+sz], tag); inner >= 0 {
				return pos + inner
			}
		}
		pos += sz
	}
	return -1
}

func sizesOf(s []Sample) []int {
	out := make([]int, len(s))
	for i := range s {
		out[i] = len(s[i].Data)
	}
	return out
}

func ticksOf(s []Sample) []int64 {
	out := make([]int64, len(s))
	for i := range s {
		out[i] = s[i].Ticks
	}
	return out
}

func cttsOf(s []Sample) []int64 {
	out := make([]int64, len(s))
	for i := range s {
		out[i] = s[i].CttsTicks
	}
	return out
}
