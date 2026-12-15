package boxtree

import (
	"encoding/binary"
	"os"
	"testing"

	"github.com/deepch/vdk/format/mp4/mp4io"
)

func TestDecodeFileTypeCompleteAndTruncated(t *testing.T) {
	full := mp4io.FileType{
		MajorBrand:       binary.BigEndian.Uint32([]byte("isom")),
		MinorVersion:     1,
		CompatibleBrands: []uint32{binary.BigEndian.Uint32([]byte("mp42"))},
	}
	raw := make([]byte, full.Len())
	full.Marshal(raw)

	got, ok := decodeFileType(raw, 0)
	if !ok || fourccString(got.MajorBrand) != "isom" || len(got.CompatibleBrands) != 1 {
		t.Fatalf("complete ftyp %+v ok %v", got, ok)
	}
	var strict mp4io.FileType
	if _, err := strict.Unmarshal(raw, 0); err != nil {
		t.Fatal(err)
	}
	if got.MajorBrand != strict.MajorBrand || got.MinorVersion != strict.MinorVersion || len(got.CompatibleBrands) != len(strict.CompatibleBrands) {
		t.Fatalf("complete path %+v strict %+v", got, strict)
	}

	short := append([]byte(nil), raw[:12]...)
	binary.BigEndian.PutUint32(short[:4], 12)
	if _, ok := decodeFileType(short, 0); ok {
		t.Fatal("a complete ftyp shorter than the fixed header was accepted")
	}

	cut := append([]byte(nil), raw[:12]...)
	binary.BigEndian.PutUint32(cut[:4], uint32(len(raw)+8))
	got, ok = decodeFileType(cut, 4)
	if !ok || fourccString(got.MajorBrand) != "isom" || len(got.CompatibleBrands) != 0 {
		t.Fatalf("truncated ftyp %+v ok %v", got, ok)
	}
}

func TestCompleteMovieKeepsStrictCompositionOffset(t *testing.T) {
	moov := moovBytes(t)
	off, size, ok := findBox(moov, "ctts")
	if !ok || size < 24 {
		t.Fatal("seed moov has no ctts")
	}
	moov[off+8] = 1
	binary.BigEndian.PutUint32(moov[off+20:], 0xFFFFFFE2)

	m := readMovie(moov, 40)
	st := firstCTTS(t, m)
	if st.Version != 1 || len(st.Entries) == 0 {
		t.Fatalf("ctts %+v", st)
	}
	if st.Entries[0].OffsetS != 0 || st.Entries[0].Offset != 0xFFFFFFE2 {
		t.Fatalf("strict offset %+v", st.Entries[0])
	}
}

func TestTruncatedCTTSKeepsSignedPrefix(t *testing.T) {
	moov := moovBytes(t)
	off, size, ok := findBox(moov, "ctts")
	if !ok || size < 24 {
		t.Fatal("seed moov has no ctts")
	}
	moov[off+8] = 1
	binary.BigEndian.PutUint32(moov[off+20:], 0xFFFFFFE2)
	binary.BigEndian.PutUint32(moov[off:], uint32(size+32))
	cut := append([]byte(nil), moov[:off+size]...)

	m := readMovie(cut, 40)
	st := firstCTTS(t, m)
	if st.Version != 1 || len(st.Entries) == 0 {
		t.Fatalf("prefix ctts %+v movie %#v", st, m)
	}
	if st.Entries[0].OffsetS != -30 {
		t.Fatalf("signed offset %d entry %+v", st.Entries[0].OffsetS, st.Entries[0])
	}
}

func TestTruncatedSTTSKeepsFittingEntries(t *testing.T) {
	moov := moovBytes(t)
	off, size, ok := findBoxLongerThan(moov, "stts", 24)
	if !ok || size < 32 {
		t.Fatal("seed moov has no stts long enough to cut")
	}
	var strict mp4io.TimeToSample
	if _, err := strict.Unmarshal(moov[off:off+size], 0); err != nil || len(strict.Entries) < 1 {
		t.Fatalf("strict stts %v entries %d", err, len(strict.Entries))
	}
	// Keep the header and the first entry, and drop the rest of the box.
	keep := 16 + 8
	if keep >= size {
		t.Fatal("stts has no second entry to cut")
	}
	binary.BigEndian.PutUint32(moov[off:], uint32(size))
	cut := append([]byte(nil), moov[:off+keep]...)
	binary.BigEndian.PutUint32(cut[off:], uint32(size))

	m := readMovie(cut, 0)
	if m == nil || len(m.Tracks) == 0 {
		t.Fatal("truncated stts did not decode")
	}
	var found bool
	for _, tr := range m.Tracks {
		st := trackTable(tr)
		if st == nil || st.TimeToSample == nil || len(st.TimeToSample.Entries) != 1 {
			continue
		}
		if st.TimeToSample.Entries[0] == strict.Entries[0] {
			found = true
		}
	}
	if !found {
		t.Fatal("the one fitting stts entry was not kept")
	}
}

func moovBytes(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../testdata/seed/minimal.mp4")
	if err != nil {
		t.Fatal(err)
	}
	off, size, ok := findBox(b, "moov")
	if !ok || off+size > len(b) {
		t.Fatal("seed has no moov")
	}
	return append([]byte(nil), b[off:off+size]...)
}

func firstCTTS(t *testing.T, m *mp4io.Movie) *mp4io.CompositionOffset {
	t.Helper()
	if m == nil {
		t.Fatal("no movie")
	}
	for _, tr := range m.Tracks {
		st := trackTable(tr)
		if st != nil && st.CompositionOffset != nil {
			return st.CompositionOffset
		}
	}
	t.Fatal("no ctts")
	return nil
}

func findBoxLongerThan(b []byte, typ string, min int) (off, size int, ok bool) {
	var walk func(start, end int) bool
	walk = func(start, end int) bool {
		pos := start
		for pos+8 <= end {
			sz := int(binary.BigEndian.Uint32(b[pos:]))
			if sz < 8 || pos+sz > end {
				return false
			}
			if string(b[pos+4:pos+8]) == typ && sz > min {
				off, size, ok = pos, sz, true
				return true
			}
			if walk(pos+8, pos+sz) {
				return true
			}
			pos += sz
		}
		return false
	}
	walk(0, len(b))
	return off, size, ok
}

func findBox(b []byte, typ string) (off, size int, ok bool) {
	var walk func(start, end int) bool
	walk = func(start, end int) bool {
		pos := start
		for pos+8 <= end {
			sz := int(binary.BigEndian.Uint32(b[pos:]))
			if sz < 8 || pos+sz > end {
				return false
			}
			if string(b[pos+4:pos+8]) == typ {
				off, size, ok = pos, sz, true
				return true
			}
			if walk(pos+8, pos+sz) {
				return true
			}
			pos += sz
		}
		return false
	}
	walk(0, len(b))
	return off, size, ok
}

func TestPrefixKeepsOneEntryOfEachTable(t *testing.T) {
	stts := mp4io.TimeToSample{Entries: []mp4io.TimeToSampleEntry{
		{Count: 2, Duration: 3},
		{Count: 4, Duration: 5},
	}}
	stsc := mp4io.SampleToChunk{Entries: []mp4io.SampleToChunkEntry{
		{FirstChunk: 1, SamplesPerChunk: 2, SampleDescId: 1},
		{FirstChunk: 3, SamplesPerChunk: 1, SampleDescId: 1},
	}}
	stsz := mp4io.SampleSize{Entries: []uint32{9, 8}}
	stco := mp4io.ChunkOffset{Entries: []uint32{100, 200}}
	stss := mp4io.SyncSample{Entries: []uint32{1, 4}}
	ctts := mp4io.CompositionOffset{
		Version: 1,
		Entries: []mp4io.CompositionOffsetEntry{
			{Count: 2, Offset: 0xFFFFFFE2},
			{Count: 1, Offset: 4},
		},
	}
	checks := []struct {
		typ  string
		raw  []byte
		keep int
	}{
		{"stts", mustMarshal(stts), 16 + 8},
		{"stsc", mustMarshal(stsc), 16 + 12},
		{"stsz", mustMarshal(stsz), 20 + 4},
		{"stco", mustMarshal(stco), 16 + 4},
		{"stss", mustMarshal(stss), 16 + 4},
		{"ctts", mustMarshal(ctts), 16 + 8},
	}
	for _, tc := range checks {
		if tc.keep >= len(tc.raw) {
			t.Fatalf("%s keep %d len %d", tc.typ, tc.keep, len(tc.raw))
		}
		cut := append([]byte(nil), tc.raw[:tc.keep]...)
		binary.BigEndian.PutUint32(cut[:4], uint32(len(tc.raw)+8))
		neu, entries, isCTTS, ok := prefixMarshal(tc.typ, cut, 0)
		if !ok {
			t.Fatalf("%s prefix failed", tc.typ)
		}
		if binary.BigEndian.Uint32(neu) != uint32(len(neu)) || string(neu[4:8]) != tc.typ {
			t.Fatalf("%s box %q", tc.typ, neu[:8])
		}
		if tc.typ == "ctts" {
			if !isCTTS || len(entries) != 1 || entries[0].OffsetS != -30 {
				t.Fatalf("ctts signs %+v", entries)
			}
		}
	}
}

func mustMarshal(atom interface {
	Len() int
	Marshal([]byte) int
}) []byte {
	buf := make([]byte, atom.Len())
	atom.Marshal(buf)
	return buf
}

func TestLocateSamplesUsesTable(t *testing.T) {
	chunks := []uint32{100, 130}
	entries := []mp4io.SampleToChunkEntry{{
		FirstChunk: 1, SamplesPerChunk: 2, SampleDescId: 1,
	}}
	sizes := []uint32{10, 20, 5, 7}
	got := locateSamples(chunks, entries, sizes)
	wantOff := []int64{100, 110, 130, 135}
	wantSize := []uint32{10, 20, 5, 7}
	if len(got) != len(wantOff) {
		t.Fatalf("ranges %d", len(got))
	}
	for i := range got {
		if got[i].off != wantOff[i] || got[i].size != wantSize[i] {
			t.Fatalf("range %d %+v", i, got[i])
		}
	}
	if locateSamples([]uint32{1}, []mp4io.SampleToChunkEntry{{FirstChunk: 0, SamplesPerChunk: 1, SampleDescId: 1}}, []uint32{1}) != nil {
		t.Fatal("first chunk 0 produced ranges")
	}
}
