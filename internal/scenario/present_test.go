package scenario

import (
	"bytes"
	"encoding/binary"
	"strconv"
	"testing"
)

// moovRenamedFree treats a free box whose body is a movie as the movie when
// no real moov yields samples, and keeps a real moov when its samples match.
func moovRenamedFree(t *testing.T, seed []byte) {
	base := trackPayloads(t, seed)
	renamed := append([]byte{}, seed...)
	h, ok := findType(renamed, "moov")
	if !ok {
		t.Fatal("no moov")
	}
	copy(renamed[h.off+4:h.off+8], "free")
	if _, still := findType(renamed, "moov"); still {
		t.Fatal("moov fourcc was not overwritten")
	}
	rep, err, out := repairBytes(t, renamed)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireFile(t, rep, out)
	if !samePayloads(base, trackPayloads(t, out)) {
		t.Fatalf("renamed movie lost samples, warnings %#v", rep.Warnings)
	}

	t.Run("real moov stays", func(t *testing.T) {
		in := freeBesideMoov(t, seed)
		if _, ok := findType(in, "moov"); !ok {
			t.Fatal("real moov disappeared")
		}
		rep, err, out := repairBytes(t, in)
		if err != nil {
			t.Fatalf("%v warnings %#v", err, rep.Warnings)
		}
		requireFile(t, rep, out)
		if !samePayloads(base, trackPayloads(t, out)) {
			t.Fatalf("real moov was not kept, warnings %#v", rep.Warnings)
		}
	})
}

// moovSizeShort reads moov children that a short size field hides, and a
// size that runs past the file is clamped to the bytes that exist.
func moovSizeShort(t *testing.T, seed []byte) {
	base := trackPayloads(t, seed)
	short := append([]byte{}, seed...)
	h, ok := findType(short, "moov")
	if !ok || h.size < 64 {
		t.Fatal("moov")
	}
	binary.BigEndian.PutUint32(short[h.off:], 20)
	rep, err, out := repairBytes(t, short)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireFile(t, rep, out)
	if !samePayloads(base, trackPayloads(t, out)) {
		t.Fatalf("short moov lost samples, warnings %#v", rep.Warnings)
	}

	t.Run("huge", func(t *testing.T) {
		huge := append([]byte{}, seed...)
		h, ok := findType(huge, "moov")
		if !ok {
			t.Fatal("moov")
		}
		binary.BigEndian.PutUint32(huge[h.off:], 0x00FF0000)
		rep, err, out := repairBytes(t, huge)
		if err != nil {
			t.Fatalf("%v warnings %#v", err, rep.Warnings)
		}
		requireFile(t, rep, out)
		if !samePayloads(base, trackPayloads(t, out)) {
			t.Fatalf("huge moov lost samples, warnings %#v", rep.Warnings)
		}
	})
}

// stcoNearbyShift applies one delta shared by the first chunk starts when it
// is within 4096 bytes, and leaves a larger delta or a matching file alone.
func stcoNearbyShift(t *testing.T, seed []byte) {
	base := trackPayloads(t, seed)
	rep, err, out := repairBytes(t, seed)
	if err != nil {
		t.Fatal(err)
	}
	requireFile(t, rep, out)
	if !samePayloads(base, trackPayloads(t, out)) {
		t.Fatal("offsets that already match were moved")
	}

	for _, delta := range []int64{32, -8, 4096} {
		t.Run(strconv.FormatInt(delta, 10), func(t *testing.T) {
			in := append([]byte{}, seed...)
			addAbs(in, 0, delta)
			if firstChunk(t, in) == firstChunk(t, seed) {
				t.Fatal("chunk offset did not move")
			}
			rep, err, out := repairBytes(t, in)
			if err != nil {
				t.Fatalf("delta %d: %v warnings %#v", delta, err, rep.Warnings)
			}
			requireFile(t, rep, out)
			if !samePayloads(base, trackPayloads(t, out)) {
				t.Fatalf("delta %d was not corrected, warnings %#v", delta, rep.Warnings)
			}
		})
	}

	t.Run("past window", func(t *testing.T) {
		in := append([]byte{}, seed...)
		addAbs(in, 0, 4097)
		rep, err, out := repairBytes(t, in)
		if err != nil {
			return
		}
		requireFile(t, rep, out)
		if samePayloads(base, trackPayloads(t, out)) {
			t.Fatal("a shift past 4096 was guessed")
		}
	})

	t.Run("ftyp zeroed in place", func(t *testing.T) {
		in := append([]byte{}, seed...)
		h, ok := findType(in, "ftyp")
		if !ok || h.size < 8 {
			t.Fatal("ftyp")
		}
		for i := 0; i < h.size; i++ {
			in[h.off+i] = 0
		}
		rep, err, out := repairBytes(t, in)
		if err != nil {
			t.Fatalf("%v warnings %#v", err, rep.Warnings)
		}
		requireFile(t, rep, out)
		if !samePayloads(base, trackPayloads(t, out)) {
			t.Fatalf("resync moved sample reads, warnings %#v", rep.Warnings)
		}
	})
}

// mdatHole zeros one non-IDR picture. That picture is dropped, and so is
// every later picture until the next IDR. Pictures before the hole stay.
// This seed has a single leading IDR, so the tail does not come back.
func mdatHole(t *testing.T, seed []byte) {
	spans := videoSpans(t, seed)
	if len(spans) < 5 {
		t.Fatalf("video samples %d", len(spans))
	}
	broken := 2
	in := append([]byte{}, seed...)
	for i := spans[broken].off; i < spans[broken].off+spans[broken].size; i++ {
		in[i] = 0
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireFile(t, rep, out)
	got := videoSampleList(t, out)
	var want [][]byte
	for i, sp := range spans {
		if i >= broken {
			continue
		}
		want = append(want, seed[sp.off:sp.off+sp.size])
	}
	if len(got) != len(want) {
		t.Fatalf("kept %d video samples, want %d, warnings %#v", len(got), len(want), rep.Warnings)
	}
	for i := range want {
		if !bytes.Equal(got[i], want[i]) {
			t.Fatalf("sample %d changed", i)
		}
	}
	if len(audioPayload(seed)) > 0 && !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("audio samples changed")
	}
}

type sampleSpan struct {
	off, size int
}

func videoSpans(t *testing.T, b []byte) []sampleSpan {
	t.Helper()
	trak, ok := videoTrak(b)
	if !ok {
		t.Fatal("no video trak")
	}
	stbl, ok := boxInside(b, trak, "stbl")
	if !ok {
		t.Fatal("no stbl")
	}
	stsz, ok := boxInside(b, stbl, "stsz")
	stsc, scOK := boxInside(b, stbl, "stsc")
	stco, cok := boxInside(b, stbl, "stco")
	if !ok || !scOK || !cok {
		t.Fatal("video sample table")
	}
	sizes := sampleSizes(b, stsz)
	chunks := chunkOffsets(b, stco)
	spc := stscMap(b, stsc)
	var out []sampleSpan
	si := 0
	for i, off := range chunks {
		n := spc(i + 1)
		for s := 0; s < n; s++ {
			if si >= len(sizes) {
				t.Fatal("sample size")
			}
			out = append(out, sampleSpan{off: off, size: sizes[si]})
			off += sizes[si]
			si++
		}
	}
	return out
}

func videoSampleList(t *testing.T, b []byte) [][]byte {
	t.Helper()
	trak, ok := videoTrak(b)
	if !ok {
		t.Fatal("output has no video")
	}
	samples, ok := samplesIn(b, trak)
	if !ok {
		t.Fatal("output video has no samples")
	}
	return samples
}

// freeBesideMoov inserts a free box that starts with mvhd and holds a trak,
// with chunk offsets that do not name the samples. The real moov is unchanged
// apart from the insert.
func freeBesideMoov(t *testing.T, seed []byte) []byte {
	t.Helper()
	h, ok := findType(seed, "moov")
	ftyp, fok := findType(seed, "ftyp")
	if !ok || !fok {
		t.Fatal("seed boxes")
	}
	free := append([]byte{}, seed[h.off:h.off+h.size]...)
	copy(free[4:8], "free")
	at := ftyp.off + ftyp.size
	// Splice after ftyp without growing ftyp. insertAt would treat the
	// boundary as inside ftyp and hide the new box.
	out := make([]byte, 0, len(seed)+len(free))
	out = append(out, seed[:at]...)
	out = append(out, free...)
	out = append(out, seed[at:]...)
	addAbs(out, int64(at), int64(len(free)))
	freeHit, ok := findType(out, "free")
	if !ok || freeHit.off != at {
		t.Fatalf("free %+v", freeHit)
	}
	addAbsBetween(out, freeHit.off, freeHit.off+freeHit.size, 3000)
	return out
}

func addAbsBetween(b []byte, from, to int, delta int64) {
	for _, h := range scanBoxes(b) {
		if h.typ != "stco" && h.typ != "co64" {
			continue
		}
		if h.off < from || h.off >= to || h.size < 16 {
			continue
		}
		n := int(binary.BigEndian.Uint32(b[h.off+12:]))
		wide := h.typ == "co64"
		step := 4
		if wide {
			step = 8
		}
		for i := 0; i < n; i++ {
			at := h.off + 16 + step*i
			if at+step > len(b) {
				break
			}
			if wide {
				v := int64(binary.BigEndian.Uint64(b[at:]))
				binary.BigEndian.PutUint64(b[at:], uint64(v+delta))
				continue
			}
			v := int64(binary.BigEndian.Uint32(b[at:]))
			binary.BigEndian.PutUint32(b[at:], uint32(v+delta))
		}
	}
}
