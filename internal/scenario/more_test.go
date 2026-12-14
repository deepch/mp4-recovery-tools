package scenario

import (
	"bytes"
	"encoding/binary"
	"strconv"
	"strings"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/report"
)

func boxSizeWrong(t *testing.T, seed []byte) {
	moved, err := moovLast(seed)
	if err != nil {
		t.Fatal(err)
	}
	mdat, ok := findType(moved, "mdat")
	moov, mok := findType(moved, "moov")
	if !ok || !mok || moov.off != mdat.off+mdat.size {
		t.Fatalf("mdat %+v moov %+v", mdat, moov)
	}
	in, err := setTopSize(moved, "mdat", 16)
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint32(in[mdat.off:]) != 16 || string(in[mdat.off+4:mdat.off+8]) != "mdat" {
		t.Fatal("mdat size was not 16")
	}
	if moov.off+8 > len(in) || string(in[moov.off+4:moov.off+8]) != "moov" {
		t.Fatal("moov moved")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	want := "declared 16, found " + strconv.Itoa(moov.off-mdat.off)
	if detail(rep, report.WarnBoxSizeWrong) != want {
		t.Fatalf("warnings %#v, want %q", rep.Warnings, want)
	}
}

func boxSizeZero(t *testing.T, seed []byte) {
	h, ok := findType(seed, "moov")
	if !ok || h.off+h.size >= len(seed) {
		t.Fatal("moov is last")
	}
	in, err := setTopSize(seed, "moov", 0)
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint32(in[h.off:]) != 0 || string(in[h.off+4:h.off+8]) != "moov" {
		t.Fatal("moov size was not zero")
	}
	if _, ok := findType(in, "mdat"); ok {
		t.Fatal("zero moov still left a separate mdat to the scanner")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	want := "declared 0, found " + strconv.Itoa(h.size)
	if detail(rep, report.WarnBoxSizeZero) != want {
		t.Fatalf("warnings %#v, want %q", rep.Warnings, want)
	}
}

func cttsBad(t *testing.T, seed []byte) {
	h, ok := videoBox(seed, "ctts")
	if !ok {
		t.Fatal("seed has no ctts")
	}
	samples := int(binary.BigEndian.Uint32(seed[h.off+16:]))
	if samples < 2 || binary.BigEndian.Uint32(seed[h.off+20:])&0x80000000 != 0 {
		t.Fatalf("ctts samples %d", samples)
	}
	base := repairOK(t, seed)

	high, err := patchVideoCtts(seed, uint32(samples), 0xFFFFFFFF)
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint32(high[h.off+20:]) != 0xFFFFFFFF || high[h.off+8] != 0 {
		t.Fatal("high bit was not set on version 0")
	}
	rep, err, out := repairBytes(t, high)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	ct, ok := videoBox(out, "ctts")
	if !ok || ct.size < 24 || out[ct.off+8] != 1 {
		t.Fatalf("ctts %+v", ct)
	}
	if binary.BigEndian.Uint32(out[ct.off+12:]) != 1 {
		t.Fatalf("ctts entries %d", binary.BigEndian.Uint32(out[ct.off+12:]))
	}
	if got := int32(binary.BigEndian.Uint32(out[ct.off+20:])); got != -1 {
		t.Fatalf("offset %d", got)
	}
	if binary.BigEndian.Uint32(out[ct.off+16:]) != uint32(videoKept(rep)) {
		t.Fatalf("ctts count %d video %d", binary.BigEndian.Uint32(out[ct.off+16:]), videoKept(rep))
	}

	broken, err := patchVideoCtts(seed, uint32(samples+5), 0)
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint32(broken[h.off+16:]) != uint32(samples+5) {
		t.Fatal("count was not broken")
	}
	rep, err, out = repairBytes(t, broken)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if _, ok := videoBox(out, "ctts"); ok {
		t.Fatal("ctts was kept")
	}
	if !strings.Contains(detail(rep, report.WarnCttsBad), "picture order") {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
}

func stscBad(t *testing.T, seed []byte) {
	in, err := patchFirstVideoStsc(seed)
	if err != nil {
		t.Fatal(err)
	}
	h, ok := videoBox(in, "stsc")
	if !ok {
		t.Fatal("no video stsc")
	}
	first := binary.BigEndian.Uint32(in[h.off+16:])
	per := binary.BigEndian.Uint32(in[h.off+20:])
	desc := binary.BigEndian.Uint32(in[h.off+24:])
	if first != 5 || per != 0 || desc != 0 {
		t.Fatal("first stsc row was not replaced")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if detail(rep, report.WarnStscBad) != "stsc was rebuilt" {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) {
		t.Fatal("video sample bytes changed")
	}
}

func stssBad(t *testing.T, seed []byte) {
	h, ok := videoBox(seed, "stss")
	if !ok || binary.BigEndian.Uint32(seed[h.off+12:]) != 1 || binary.BigEndian.Uint32(seed[h.off+16:]) != 1 {
		t.Fatal("seed video stss is not the single entry 1")
	}
	stsz, ok := videoBox(seed, "stsz")
	if !ok {
		t.Fatal("no stsz")
	}
	count := binary.BigEndian.Uint32(seed[stsz.off+16:])
	base := repairOK(t, seed)
	for _, v := range []uint32{0, count + 5} {
		in, err := setVideoStss(seed, v)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := videoBox(in, "stss")
		if !ok || binary.BigEndian.Uint32(in[got.off+16:]) != v {
			t.Fatalf("stss entry %d", v)
		}
		rep, err, out := repairBytes(t, in)
		if err != nil {
			t.Fatalf("entry %d: %v warnings %#v", v, err, rep.Warnings)
		}
		requireOK(t, rep, out, false, false)
		sameMedia(t, rep, base)
		if !report.Has(rep.Warnings, report.WarnStssBad) {
			t.Fatalf("entry %d warnings %#v", v, rep.Warnings)
		}
		sync, ok := videoBox(out, "stss")
		if !ok || binary.BigEndian.Uint32(out[sync.off+16:]) != 1 {
			t.Fatalf("entry %d first sync %+v", v, sync)
		}
	}
}

func stszBad(t *testing.T, seed []byte) {
	h, ok := videoBox(seed, "stsz")
	if !ok || binary.BigEndian.Uint32(seed[h.off+12:]) != 0 {
		t.Fatal("video stsz is not a table")
	}
	count := binary.BigEndian.Uint32(seed[h.off+16:])
	first := binary.BigEndian.Uint32(seed[h.off+20:])
	if count < 2 || first < 8 {
		t.Fatalf("count %d first %d", count, first)
	}
	in, err := constantVideoStsz(seed)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := videoBox(in, "stsz")
	sampleSize := binary.BigEndian.Uint32(in[got.off+12:])
	sampleCount := binary.BigEndian.Uint32(in[got.off+16:])
	if !ok || got.size != 20 || sampleSize != 1 || sampleCount != count {
		t.Fatalf("stsz %+v", got)
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if !strings.Contains(detail(rep, report.WarnStszBad), "rewrote") {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	outSz, ok := videoBox(out, "stsz")
	if !ok || binary.BigEndian.Uint32(out[outSz.off+20:]) != first {
		t.Fatal("first sample size was not recovered")
	}
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) {
		t.Fatal("video sample bytes changed")
	}
}

func mdatMissing(t *testing.T, seed []byte) {
	in, err := dropMdat(seed)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findType(in, "mdat"); ok {
		t.Fatal("mdat still present")
	}
	if _, ok := findType(in, "moov"); !ok {
		t.Fatal("moov was removed")
	}
	rep, err, out := repairBytes(t, in)
	if codeOf(err) != report.ErrNothingKept || len(out) != 0 {
		t.Fatalf("err %v out %d warnings %#v", err, len(out), rep.Warnings)
	}
	if err == nil || !strings.Contains(err.Error(), "there is no mdat box") {
		t.Fatalf("err %v", err)
	}
}

func moovBeforeMdat(t *testing.T, seed []byte) {
	moov, ok := findType(seed, "moov")
	mdat, mok := findType(seed, "mdat")
	if !ok || !mok || moov.off+moov.size > mdat.off {
		t.Fatalf("moov %+v mdat %+v", moov, mdat)
	}
	rep, err, out := repairBytes(t, seed)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	for _, tr := range rep.Tracks {
		if tr.SamplesDropped != 0 {
			t.Fatalf("dropped %+v", rep.Tracks)
		}
	}
	if videoKept(rep) < 1 || audioKept(rep) < 1 {
		t.Fatalf("video %d audio %d", videoKept(rep), audioKept(rep))
	}
	if rep.DurationEstimateMs == 0 || rep.DurationEstimated || rep.Truncated {
		t.Fatalf("duration %d estimated %v truncated %v", rep.DurationEstimateMs, rep.DurationEstimated, rep.Truncated)
	}
	text := report.Format(rep)
	if !strings.HasPrefix(text, "Saved\n") || strings.Contains(text, "fully restored") {
		t.Fatalf("text %q", text)
	}
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) || !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("sample bytes changed")
	}
}

func videoPayload(b []byte) []byte {
	return trackPayload(b, true)
}

func audioPayload(b []byte) []byte {
	return trackPayload(b, false)
}

func trackPayload(b []byte, video bool) []byte {
	var trak hit
	var ok bool
	if video {
		trak, ok = videoTrak(b)
	} else {
		trak, ok = audioTrak(b)
	}
	if !ok {
		return nil
	}
	stco, scOK := boxIn(b, trak, "stco")
	stsz, szOK := boxIn(b, trak, "stsz")
	stsc, spOK := boxIn(b, trak, "stsc")
	if !scOK || !szOK || !spOK {
		return nil
	}
	if binary.BigEndian.Uint32(b[stsz.off+12:]) != 0 {
		return nil
	}
	count := int(binary.BigEndian.Uint32(b[stsz.off+16:]))
	sizes := make([]uint32, count)
	for i := range sizes {
		at := stsz.off + 20 + 4*i
		if at+4 > stsz.off+stsz.size {
			return nil
		}
		sizes[i] = binary.BigEndian.Uint32(b[at:])
	}
	nchunks := int(binary.BigEndian.Uint32(b[stco.off+12:]))
	chunks := make([]int, nchunks)
	for i := range chunks {
		at := stco.off + 16 + 4*i
		if at+4 > len(b) {
			return nil
		}
		chunks[i] = int(binary.BigEndian.Uint32(b[at:]))
	}
	rows := int(binary.BigEndian.Uint32(b[stsc.off+12:]))
	type row struct{ first, spc int }
	entries := make([]row, rows)
	for i := range entries {
		at := stsc.off + 16 + 12*i
		if at+8 > stsc.off+stsc.size {
			return nil
		}
		entries[i] = row{int(binary.BigEndian.Uint32(b[at:])), int(binary.BigEndian.Uint32(b[at+4:]))}
	}
	var out []byte
	si := 0
	for ci, off := range chunks {
		spc := 0
		for i, e := range entries {
			end := nchunks + 1
			if i+1 < len(entries) {
				end = entries[i+1].first
			}
			if ci+1 >= e.first && ci+1 < end {
				spc = e.spc
			}
		}
		pos := off
		for k := 0; k < spc && si < len(sizes); k++ {
			sz := int(sizes[si])
			if pos < 0 || pos+sz > len(b) {
				return nil
			}
			out = append(out, b[pos:pos+sz]...)
			pos += sz
			si++
		}
	}
	return out
}

func audioTrak(b []byte) (hit, bool) {
	for _, h := range scanBoxes(b) {
		if h.typ != "trak" {
			continue
		}
		for _, c := range scanBoxes(b) {
			if c.typ == "smhd" && c.off >= h.off && c.off < h.off+h.size {
				return h, true
			}
		}
	}
	return hit{}, false
}

func boxIn(b []byte, parent hit, typ string) (hit, bool) {
	for _, h := range scanBoxes(b) {
		if h.typ == typ && h.off >= parent.off && h.off < parent.off+parent.size {
			return h, true
		}
	}
	return hit{}, false
}
