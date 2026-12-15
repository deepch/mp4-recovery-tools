package scenario

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/report"
)

// A duration count that claims more entries than the box holds still keeps
// the entries that fit, and the samples those entries describe.
func TestSttsCountPastBoxKeepsSamples(t *testing.T) {
	seed := readSeed(t)
	in := append([]byte{}, seed...)
	h, ok := videoBox(in, "stts")
	if !ok || h.size < 24 {
		t.Fatal("no video stts")
	}
	fit := (h.size - 16) / 8
	if fit < 1 {
		t.Fatal("stts holds no entry")
	}
	binary.BigEndian.PutUint32(in[h.off+12:], uint32(fit+30))
	if int(binary.BigEndian.Uint32(in[h.off+12:]))*(8)+16 <= h.size {
		t.Fatal("count still fits")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	if rep.DurationEstimated {
		t.Fatalf("durations were estimated, warnings %#v", rep.Warnings)
	}
	if videoKept(rep) != videoKept(base) || audioKept(rep) != audioKept(base) {
		t.Fatalf("video %d audio %d", videoKept(rep), audioKept(rep))
	}
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) || !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("sample bytes changed")
	}
}

// A real movie whose pictures no longer chain must not hide a copy that
// still has a parameter set and chaining samples.
func TestRealMoovWithoutPicturesYieldsToCopy(t *testing.T) {
	seed := readSeed(t)
	in := freeCopyWithBlindReal(t, seed)
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	if rep.DurationEstimated {
		t.Fatalf("durations were estimated, warnings %#v", rep.Warnings)
	}
	if videoKept(rep) != videoKept(base) || audioKept(rep) != audioKept(base) {
		t.Fatalf("video %d audio %d, base video %d audio %d", videoKept(rep), audioKept(rep), videoKept(base), audioKept(base))
	}
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) || !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("kept a different copy of the samples")
	}
	if !report.Has(rep.Warnings, report.WarnMoovDuplicate) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
}

// A flipped byte in the sample-entry fourcc must not drop pictures when
// avcC still parses.
func TestFlippedEntryFourCCKeepsPictures(t *testing.T) {
	seed := readSeed(t)
	in := append([]byte{}, seed...)
	h, ok := videoBox(in, "avc1")
	if !ok || h.off+8 > len(in) || string(in[h.off+4:h.off+8]) != "avc1" {
		t.Fatal("no avc1")
	}
	in[h.off+4] ^= 0x9c
	if string(in[h.off+4:h.off+8]) == "avc1" {
		t.Fatal("fourcc did not change")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	if videoKept(rep) != videoKept(base) || audioKept(rep) != audioKept(base) {
		t.Fatalf("video %d audio %d", videoKept(rep), audioKept(rep))
	}
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) || !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("sample bytes changed")
	}
	if report.Has(rep.Warnings, report.WarnCodecUnsupported) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
}

// Pictures that sit past 64 KiB of noise are kept when avcC is present,
// even if the media no longer carries a parameter set of its own.
func TestAvcCWalksPastLongNoise(t *testing.T) {
	seed := readSeed(t)
	samples := listedVideo(t, seed)
	if len(samples) < 2 {
		t.Fatal("seed video")
	}
	picture := samples[len(samples)-1]
	in := append([]byte{}, seed...)
	mdat, ok := findType(in, "mdat")
	if !ok || mdat.hdr != 8 {
		t.Fatal("mdat")
	}
	noise := bytes.Repeat([]byte{0xA5}, 64<<10+64)
	in = prefixMdat(in, mdat.off, noise)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	if videoKept(rep) < 1 {
		t.Fatalf("picture after the noise was dropped, warnings %#v", rep.Warnings)
	}
	if !bytes.Contains(videoPayload(out), picture) {
		t.Fatal("the picture after the noise is not in the output")
	}
	raw, ok := findPayload(out, "avcC")
	if !ok {
		t.Fatal("output has no avcC")
	}
	sps, _, errSPS := spsPPS(raw)
	if errSPS != nil || len(sps) < 4 || sps[0]&0x1f != 7 {
		t.Fatalf("avcC sps %x %v", sps, errSPS)
	}
}

func freeCopyWithBlindReal(t *testing.T, seed []byte) []byte {
	t.Helper()
	moov, ok := findType(seed, "moov")
	ftyp, fok := findType(seed, "ftyp")
	if !ok || !fok {
		t.Fatal("seed boxes")
	}
	free := append([]byte{}, seed[moov.off:moov.off+moov.size]...)
	copy(free[4:8], "free")
	at := ftyp.off + ftyp.size
	// Splice after ftyp. insertAt would treat that boundary as inside ftyp.
	out := make([]byte, 0, len(seed)+len(free))
	out = append(out, seed[:at]...)
	out = append(out, free...)
	out = append(out, seed[at:]...)
	addAbs(out, int64(at), int64(len(free)))
	freeHit, ok := boxAt(out, at, "free")
	if !ok {
		t.Fatalf("free missing at %d", at)
	}
	addAbsRange(out, freeHit.off+freeHit.hdr, freeHit.off+freeHit.size, int64(at), int64(len(free)))
	real, ok := findType(out, "moov")
	if !ok {
		t.Fatal("real moov disappeared")
	}
	blindVideoStco(t, out, real)
	return out
}

func blindVideoStco(t *testing.T, b []byte, root hit) {
	t.Helper()
	var trak hit
	found := false
	for _, h := range scanBoxes(b) {
		if h.typ != "trak" || h.off < root.off || h.off >= root.off+root.size {
			continue
		}
		if _, ok := boxIn(b, h, "avc1"); ok {
			trak = h
			found = true
			break
		}
	}
	if !found {
		t.Fatal("real video track")
	}
	stco, ok := boxIn(b, trak, "stco")
	if !ok || stco.size < 16 {
		t.Fatal("real stco")
	}
	n := int(binary.BigEndian.Uint32(b[stco.off+12:]))
	if n < 1 {
		t.Fatal("real stco is empty")
	}
	for i := 0; i < n; i++ {
		at := stco.off + 16 + 4*i
		if at+4 > stco.off+stco.size {
			t.Fatal("stco entry")
		}
		binary.BigEndian.PutUint32(b[at:], 0)
	}
}

func prefixMdat(b []byte, mdatOff int, noise []byte) []byte {
	at := mdatOff + 8
	out := make([]byte, 0, len(b)+len(noise))
	out = append(out, b[:at]...)
	out = append(out, noise...)
	out = append(out, b[at:]...)
	size := binary.BigEndian.Uint32(out[mdatOff:])
	binary.BigEndian.PutUint32(out[mdatOff:], size+uint32(len(noise)))
	return out
}

func addAbsRange(b []byte, start, end int, min, delta int64) {
	pos := start
	for pos+8 <= end {
		sz := int(binary.BigEndian.Uint32(b[pos:]))
		if sz < 8 || pos+sz > end {
			return
		}
		typ := string(b[pos+4 : pos+8])
		switch typ {
		case "stco":
			shiftStco(b[pos:pos+sz], min, delta, 4)
		case "co64":
			shiftStco(b[pos:pos+sz], min, delta, 8)
		case "moov", "trak", "mdia", "minf", "stbl", "free", "skip":
			addAbsRange(b, pos+8, pos+sz, min, delta)
		}
		pos += sz
	}
}

func shiftStco(box []byte, min, delta int64, width int) {
	if len(box) < 16 {
		return
	}
	n := int(binary.BigEndian.Uint32(box[12:]))
	for i := 0; i < n; i++ {
		at := 16 + width*i
		if at+width > len(box) {
			return
		}
		if width == 8 {
			v := int64(binary.BigEndian.Uint64(box[at:]))
			if v >= min {
				binary.BigEndian.PutUint64(box[at:], uint64(v+delta))
			}
			continue
		}
		v := int64(binary.BigEndian.Uint32(box[at:]))
		if v >= min {
			binary.BigEndian.PutUint32(box[at:], uint32(v+delta))
		}
	}
}
