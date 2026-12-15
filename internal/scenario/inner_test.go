package scenario

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/report"
)

func moovInnerGap(t *testing.T, seed []byte) {
	gap := []byte{0xFE, 0xED, 0xFA, 0xCE, 0xA1}
	if bytes.Contains(seed, gap) {
		t.Fatal("gap pattern is already in the seed")
	}
	in, at, err := gapBeforeVideoTrak(seed, gap)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(in, gap) {
		t.Fatal("gap was not inserted")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) || !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("sample bytes changed")
	}
	if bytes.Contains(out, gap) {
		t.Fatal("gap was copied")
	}
	found := false
	for _, w := range rep.Warnings {
		if w.Code != report.WarnResync {
			continue
		}
		found = true
		if w.Offset != int64(at) || !strings.Contains(w.Detail, "gap 5") || !strings.Contains(w.Detail, "offset ") {
			t.Fatalf("resync %+v", w)
		}
	}
	if !found {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
}

func stblBrokenSize(t *testing.T, seed []byte) {
	h, ok := videoBox(seed, "stts")
	if !ok || h.size < 16 {
		t.Fatal("no video stts")
	}
	in, err := inflateVideoStts(seed, 10)
	if err != nil {
		t.Fatal(err)
	}
	declared := binary.BigEndian.Uint32(in[h.off:])
	if declared != uint32(h.size+10) {
		t.Fatalf("stts size %d", declared)
	}
	if int(declared) >= h.size+10 && h.off+int(declared) < len(in) {
		next := in[h.off+h.size:]
		if len(next) >= 4 && string(next[:4]) == "stts" {
			t.Fatal("inflated size still meets a header")
		}
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) || !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("sample bytes changed")
	}
}

func sttsHuge(t *testing.T, seed []byte) {
	in, err := hugeVideoStts(seed)
	if err != nil {
		t.Fatal(err)
	}
	h, ok := videoBox(in, "stts")
	if !ok || binary.BigEndian.Uint32(in[h.off+12:]) != 2 {
		t.Fatal("video stts was not split")
	}
	if binary.BigEndian.Uint32(in[h.off+28:]) != 0x00100000 {
		t.Fatal("huge duration was not written")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	oldSum, newSum, ok := durationSums(detail(rep, report.WarnSttsBad))
	if !ok || oldSum != 9*1024+0x00100000 || newSum != 10240 {
		t.Fatalf("sums %d %d warnings %#v", oldSum, newSum, rep.Warnings)
	}
	ms, ok := trackDuration(rep, "video")
	if !ok || ms != 1000 || rep.DurationEstimated || videoKept(rep) != videoKept(base) {
		t.Fatalf("duration %d estimated %v video %d", ms, rep.DurationEstimated, videoKept(rep))
	}
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) {
		t.Fatal("sample bytes changed")
	}
}

func sttsShort(t *testing.T, seed []byte) {
	in, err := shortVideoStts(seed, 7)
	if err != nil {
		t.Fatal(err)
	}
	h, ok := videoBox(in, "stts")
	if !ok || binary.BigEndian.Uint32(in[h.off+16:]) != 7 {
		t.Fatal("stts count was not lowered")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	oldSum, newSum, ok := durationSums(detail(rep, report.WarnSttsBad))
	if !ok || oldSum != 7*1024 || newSum != 10240 {
		t.Fatalf("sums %d %d warnings %#v", oldSum, newSum, rep.Warnings)
	}
	if rep.DurationEstimated || videoKept(rep) != 10 {
		t.Fatalf("estimated %v video %d warnings %#v", rep.DurationEstimated, videoKept(rep), rep.Warnings)
	}
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) {
		t.Fatal("sample bytes changed")
	}
}

func cttsPastMedia(t *testing.T, seed []byte) {
	_, err, clean := repairBytes(t, seed)
	if err != nil {
		t.Fatal(err)
	}
	ct, ok := videoBox(clean, "ctts")
	if !ok || ct.size < 24 || binary.BigEndian.Uint32(clean[ct.off+20:]) != 18000 {
		t.Fatalf("clean ctts %+v", ct)
	}
	h, ok := videoBox(seed, "ctts")
	if !ok {
		t.Fatal("seed has no ctts")
	}
	samples := binary.BigEndian.Uint32(seed[h.off+16:])
	in, err := patchVideoCtts(seed, samples, 0x00100000)
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint32(in[h.off+20:]) != 0x00100000 || in[h.off+8] != 0 {
		t.Fatal("offset was not written")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) || !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("sample bytes changed")
	}
	got, ok := videoBox(out, "ctts")
	if !ok || got.size < 24 {
		t.Fatal("ctts was dropped")
	}
	if binary.BigEndian.Uint32(out[got.off+20:]) != 0 {
		t.Fatalf("offset %d", binary.BigEndian.Uint32(out[got.off+20:]))
	}
	text := detail(rep, report.WarnCttsBad)
	if !strings.Contains(text, "samples follow decode order") || strings.Contains(text, "picture order") {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
}
