package scenario

import (
	"bytes"
	"encoding/binary"
	"strconv"
	"strings"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/check"
	"github.com/deepch/mp4-recovery-tools/internal/report"
)

// boxOverlapsMdat widens the free box so its declared end runs into mdat,
// and checks that repair copies the samples that were there before the damage.
func boxOverlapsMdat(t *testing.T, seed []byte) {
	base := trackPayloads(t, seed)
	if len(base) < 2 || len(base[0]) == 0 || len(base[1]) == 0 {
		t.Fatal("seed samples")
	}
	rep, err, out := repairBytes(t, seed)
	if err != nil {
		t.Fatal(err)
	}
	requireOK(t, rep, out, false, false)
	if !samePayloads(base, trackPayloads(t, out)) {
		t.Fatal("a file with no overlap changed the sample bytes")
	}

	for _, n := range []int{75, 120} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			in := overlapMdat(t, seed, n, true)
			rep, err, out := repairBytes(t, in)
			if err != nil {
				t.Fatalf("%v warnings %#v", err, rep.Warnings)
			}
			requireFile(t, rep, out)
			if !samePayloads(base, trackPayloads(t, out)) {
				t.Fatalf("overlap %d copied the wrong sample bytes, warnings %#v", n, rep.Warnings)
			}
			if !report.Has(rep.Warnings, report.WarnBoxSizeWrong) {
				t.Fatalf("warnings %#v", rep.Warnings)
			}
		})
		t.Run(strconv.Itoa(n)+" aligned", func(t *testing.T) {
			in := overlapMdat(t, seed, n, false)
			rep, err, out := repairBytes(t, in)
			if err != nil {
				t.Fatalf("%v warnings %#v", err, rep.Warnings)
			}
			requireFile(t, rep, out)
			if !samePayloads(base, trackPayloads(t, out)) {
				t.Fatalf("aligned overlap %d moved sample bytes, warnings %#v", n, rep.Warnings)
			}
		})
	}

	t.Run("co64", func(t *testing.T) {
		wide, err := stcoToCo64(seed)
		if err != nil {
			t.Fatal(err)
		}
		base64 := trackPayloads(t, wide)
		if !samePayloads(base, base64) {
			t.Fatal("co64 moved the sample bytes")
		}
		in := overlapMdat(t, wide, 40, true)
		if _, ok := findType(in, "co64"); !ok {
			t.Fatal("co64 disappeared")
		}
		rep, err, out := repairBytes(t, in)
		if err != nil {
			t.Fatalf("%v warnings %#v", err, rep.Warnings)
		}
		requireFile(t, rep, out)
		if !samePayloads(base64, trackPayloads(t, out)) {
			t.Fatalf("co64 overlap copied the wrong sample bytes, warnings %#v", rep.Warnings)
		}
	})
}

func requireFile(t *testing.T, rep report.Report, out []byte) {
	t.Helper()
	if err := check.File(bytes.NewReader(out), int64(len(out))); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(report.Format(rep), "fully restored") {
		t.Fatalf("text %q", report.Format(rep))
	}
}

// overlapMdat grows the free box that sits against mdat by n bytes.
// shift adds n to every stco and co64.
func overlapMdat(t *testing.T, b []byte, n int, shift bool) []byte {
	t.Helper()
	free, ok := findType(b, "free")
	mdat, mok := findType(b, "mdat")
	if !ok || !mok || free.hdr != 8 || free.off+free.size != mdat.off {
		t.Fatalf("free %+v mdat %+v", free, mdat)
	}
	before := firstChunk(t, b)
	out, err := setTopSize(b, "free", uint32(free.size+n))
	if err != nil {
		t.Fatal(err)
	}
	if shift {
		addAbs(out, 0, int64(n))
		if got := firstChunk(t, out); got != before+int64(n) {
			t.Fatalf("chunk offset %d, want %d", got, before+int64(n))
		}
	} else if firstChunk(t, out) != before {
		t.Fatal("aligned file moved a chunk offset")
	}
	if int(binary.BigEndian.Uint32(out[free.off:])) != free.size+n {
		t.Fatal("free size was not widened")
	}
	if string(out[mdat.off+4:mdat.off+8]) != "mdat" {
		t.Fatal("mdat header moved")
	}
	return out
}

func firstChunk(t *testing.T, b []byte) int64 {
	t.Helper()
	for _, h := range scanBoxes(b) {
		if h.typ != "stco" && h.typ != "co64" || h.size < 16 {
			continue
		}
		if binary.BigEndian.Uint32(b[h.off+12:]) < 1 {
			continue
		}
		if h.typ == "co64" {
			return int64(binary.BigEndian.Uint64(b[h.off+16:]))
		}
		return int64(binary.BigEndian.Uint32(b[h.off+16:]))
	}
	t.Fatal("no chunk offset")
	return 0
}

func samePayloads(a, b [][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !bytes.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

func trackPayloads(t *testing.T, b []byte) [][]byte {
	t.Helper()
	var out [][]byte
	for _, h := range scanBoxes(b) {
		if h.typ != "trak" || h.parent != "moov" {
			continue
		}
		samples, ok := samplesIn(b, h)
		if !ok {
			t.Fatalf("trak at %d has no samples", h.off)
		}
		var cat []byte
		for _, s := range samples {
			cat = append(cat, s...)
		}
		out = append(out, cat)
	}
	if len(out) == 0 {
		t.Fatal("no trak")
	}
	return out
}

func samplesIn(b []byte, trak hit) ([][]byte, bool) {
	stbl, ok := boxInside(b, trak, "stbl")
	if !ok {
		return nil, false
	}
	if _, cok := boxInside(b, trak, "co64"); cok {
		return co64Samples(b, stbl)
	}
	samples, err := trackSamples(b, stbl)
	return samples, err == nil && len(samples) > 0
}

func co64Samples(b []byte, stbl hit) ([][]byte, bool) {
	stsz, ok := boxInside(b, stbl, "stsz")
	stsc, scOK := boxInside(b, stbl, "stsc")
	co, cok := boxInside(b, stbl, "co64")
	if !ok || !scOK || !cok {
		return nil, false
	}
	sizes := sampleSizes(b, stsz)
	chunks := co64ChunkList(b, co)
	spc := stscMap(b, stsc)
	if len(sizes) == 0 || len(chunks) == 0 {
		return nil, false
	}
	var out [][]byte
	si := 0
	for i, off := range chunks {
		pos := off
		for n := 0; n < spc(i+1) && si < len(sizes); n++ {
			sz := sizes[si]
			if sz < 1 || pos < 0 || pos+sz > len(b) {
				return nil, false
			}
			out = append(out, append([]byte(nil), b[pos:pos+sz]...))
			pos += sz
			si++
		}
	}
	if si != len(sizes) {
		return nil, false
	}
	return out, true
}

func boxInside(b []byte, parent hit, typ string) (hit, bool) {
	for _, h := range scanBoxes(b) {
		if h.typ == typ && h.off >= parent.off && h.off+h.size <= parent.off+parent.size {
			return h, true
		}
	}
	return hit{}, false
}

func co64ChunkList(b []byte, h hit) []int {
	if h.off+16 > len(b) {
		return nil
	}
	n := int(binary.BigEndian.Uint32(b[h.off+12:]))
	if n < 1 || h.off+16+8*n > len(b) {
		return nil
	}
	out := make([]int, n)
	for i := range out {
		out[i] = int(binary.BigEndian.Uint64(b[h.off+16+8*i:]))
	}
	return out
}
