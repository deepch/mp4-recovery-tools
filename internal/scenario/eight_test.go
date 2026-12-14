package scenario

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/vdk/codec/h265parser"
)

func elstBad(t *testing.T, seed []byte) {
	base := repairOK(t, seed)
	video, ok := videoTrak(seed)
	if !ok {
		t.Fatal("no video")
	}
	durs := headerFields(seed, "mvhd", 24)
	if len(durs) != 1 || durs[0] == 0 {
		t.Fatalf("mvhd duration %v", durs)
	}
	in, err := setElst(seed, video, durs[0], 0x7fffffff)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) || !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("samples changed")
	}
	if _, ok := findType(out, "elst"); ok {
		t.Fatal("elst remains")
	}
	if detail(rep, report.WarnEditList) != "edit list removed" {
		t.Fatalf("warnings %#v", rep.Warnings)
	}

	audio, ok := audioTrak(seed)
	if !ok {
		t.Fatal("no audio")
	}
	primed, err := setElst(seed, audio, durs[0], 2112)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out = repairBytes(t, primed)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if got := detail(rep, report.WarnEditList); got == "edit list removed" {
		t.Fatalf("priming was removed: %#v", rep.Warnings)
	}
	if _, ok := findType(out, "elst"); ok {
		t.Fatal("elst remains")
	}
}

func drefExternal(t *testing.T, seed []byte) {
	base := repairOK(t, seed)
	video, ok := videoTrak(seed)
	if !ok {
		t.Fatal("no video")
	}
	in, err := externalizeTrack(seed, video)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	if videoKept(rep) != 0 || audioKept(rep) != audioKept(base) {
		t.Fatalf("video %d audio %d warnings %#v", videoKept(rep), audioKept(rep), rep.Warnings)
	}
	if detail(rep, report.WarnExternalData) != "samples live in another file" {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("audio bytes changed")
	}

	audio, ok := audioTrak(in)
	if !ok {
		t.Fatal("no audio")
	}
	both, err := externalizeTrack(in, audio)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out = repairBytes(t, both)
	if codeOf(err) != report.ErrNothingKept || len(out) != 0 || !strings.Contains(err.Error(), "samples live in another file") {
		t.Fatalf("err %v out %d warnings %#v", err, len(out), rep.Warnings)
	}
}

func trackEmpty(t *testing.T, seed []byte) {
	base := repairOK(t, seed)
	audio, ok := audioTrak(seed)
	if !ok {
		t.Fatal("no audio")
	}
	id := trackID(seed, audio)
	in, err := emptyTrack(seed, audio)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	if videoKept(rep) != videoKept(base) || audioKept(rep) != 0 {
		t.Fatalf("video %d audio %d warnings %#v", videoKept(rep), audioKept(rep), rep.Warnings)
	}
	if detail(rep, report.WarnTrackRemoved) != fmt.Sprintf("removed %d soun", id) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if report.Has(rep.Warnings, report.WarnSampleTableInconsistent) || report.Has(rep.Warnings, report.WarnTruncatedMdat) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) {
		t.Fatal("video bytes changed")
	}

	video, ok := videoTrak(in)
	if !ok {
		t.Fatal("no video")
	}
	both, err := emptyTrack(in, video)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out = repairBytes(t, both)
	if codeOf(err) != report.ErrNothingKept || len(out) != 0 || !strings.Contains(err.Error(), "the file has no samples") {
		t.Fatalf("err %v out %d warnings %#v", err, len(out), rep.Warnings)
	}
}

func trackHEVC(t *testing.T) {
	in := readNamed(t, "hevc.mp4")
	if _, ok := findType(in, "hvc1"); !ok {
		t.Fatal("seed has no hvc1")
	}
	if _, ok := findType(in, "hvcC"); !ok {
		t.Fatal("seed has no hvcC")
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	if videoKept(rep) < 1 {
		t.Fatal("no video")
	}
	if got := codecsOf(rep); len(got) != 1 || got[0] != "hvc1" {
		t.Fatalf("codecs %v warnings %#v", got, rep.Warnings)
	}
	if _, ok := findType(out, "hvcC"); !ok {
		t.Fatal("output has no hvcC")
	}
	if _, ok := findType(out, "avc1"); ok {
		t.Fatal("output is avc1")
	}
	if report.Has(rep.Warnings, report.WarnParamSetsMissing) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}

	broken, err := dropHVCC(in)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findType(broken, "hvcC"); ok {
		t.Fatal("hvcC remains")
	}
	rep, err, out = repairBytes(t, broken)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	if detail(rep, report.WarnHVCCBuilt) != "hvcC was built from the bitstream" {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if videoKept(rep) < 1 || codecsOf(rep)[0] != "hvc1" {
		t.Fatalf("video %d codecs %v", videoKept(rep), codecsOf(rep))
	}
	if _, ok := findType(out, "hvcC"); !ok {
		t.Fatal("hvcC was not rebuilt")
	}
	if _, ok := findType(out, "avc1"); ok {
		t.Fatal("rebuilt as avc1")
	}
}

func fragMoofMdat(t *testing.T, seed []byte) {
	base := repairOK(t, seed)
	in, err := fragmentedFile(seed, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findType(in, "mvex"); !ok {
		t.Fatal("no mvex")
	}
	if _, ok := findType(in, "mfra"); !ok {
		t.Fatal("no mfra")
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	if videoKept(rep) != videoKept(base) || audioKept(rep) != audioKept(base) {
		t.Fatalf("video %d/%d audio %d/%d warnings %#v", videoKept(rep), videoKept(base), audioKept(rep), audioKept(base), rep.Warnings)
	}
	if detail(rep, report.WarnFragmentedFlattened) != "fragments were gathered into a progressive file, 2" {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if report.Has(rep.Warnings, report.WarnMFRAAbsent) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if _, ok := findType(out, "moof"); ok {
		t.Fatal("moof was copied")
	}
	if _, ok := findType(out, "mvex"); ok {
		t.Fatal("mvex was copied")
	}
}

func fragMfraMissing(t *testing.T, seed []byte) {
	base := repairOK(t, seed)
	in, err := fragmentedFile(seed, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findType(in, "mfra"); ok {
		t.Fatal("mfra remains")
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	if videoKept(rep) != videoKept(base) || audioKept(rep) != audioKept(base) {
		t.Fatalf("video %d/%d audio %d/%d warnings %#v", videoKept(rep), videoKept(base), audioKept(rep), audioKept(base), rep.Warnings)
	}
	if detail(rep, report.WarnMFRAAbsent) != "mfra was absent and is not required for playback" {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if !strings.Contains(detail(rep, report.WarnFragmentedFlattened), "fragments were gathered into a progressive file") {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if _, ok := findType(out, "moof"); ok || len(out) == 0 {
		t.Fatal("fragments were not gathered")
	}
}

func fragTfhdTrunBroken(t *testing.T, seed []byte) {
	base := repairOK(t, seed)
	in, err := fragmentedFile(seed, true)
	if err != nil {
		t.Fatal(err)
	}
	shifted, err := shiftFirstDataOffset(in, 8)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out := repairBytes(t, shifted)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, true, false)
	if audioKept(rep) < 1 {
		t.Fatalf("audio dropped, warnings %#v", rep.Warnings)
	}
	got := detail(rep, report.WarnFragmentTruncated)
	if !strings.Contains(got, "fragment 1") || !strings.Contains(got, "data_offset") {
		t.Fatalf("warnings %#v", rep.Warnings)
	}

	counted, err := bumpFirstSampleCount(in, 1000)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out = repairBytes(t, counted)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, true, false)
	if videoKept(rep) != videoKept(base) || audioKept(rep) != audioKept(base) {
		t.Fatalf("video %d/%d audio %d/%d warnings %#v", videoKept(rep), videoKept(base), audioKept(rep), audioKept(base), rep.Warnings)
	}
	got = detail(rep, report.WarnFragmentTruncated)
	if !strings.Contains(got, "fragment 1") || !strings.Contains(got, "sample_count") {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
}

func fragLastIncomplete(t *testing.T, seed []byte) {
	full := repairOK(t, seed)
	in, err := fragmentedFile(seed, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"mdat", "moof"} {
		t.Run(typ, func(t *testing.T) {
			cut, err := cutLast(in, typ)
			if err != nil {
				t.Fatal(err)
			}
			rep, err, out := repairBytes(t, cut)
			if err != nil {
				t.Fatalf("%v warnings %#v", err, rep.Warnings)
			}
			requireOK(t, rep, out, true, false)
			if videoKept(rep) < 1 {
				t.Fatalf("no video, warnings %#v", rep.Warnings)
			}
			if videoKept(rep) >= videoKept(full) && audioKept(rep) >= audioKept(full) {
				t.Fatal("the unfinished fragment was kept")
			}
			got := detail(rep, report.WarnFragmentTruncated)
			want := fmt.Sprintf("fragment 2 cut_offset %d", len(cut))
			if !strings.Contains(got, want) {
				t.Fatalf("detail %q warnings %#v", got, rep.Warnings)
			}
			if _, ok := findType(out, "moof"); ok {
				t.Fatal("moof was copied")
			}
		})
	}
}

func setElst(b []byte, trak hit, duration uint32, mediaTime int32) ([]byte, error) {
	el, ok := boxIn(b, trak, "elst")
	if !ok || el.size < 28 || b[el.off+8] != 0 {
		return nil, errMissing("elst")
	}
	out := append([]byte{}, b...)
	binary.BigEndian.PutUint32(out[el.off+16:], duration)
	binary.BigEndian.PutUint32(out[el.off+20:], uint32(mediaTime))
	return out, nil
}

func externalizeTrack(b []byte, trak hit) ([]byte, error) {
	u, ok := urlIn(b, trak)
	if !ok || u.size < 12 {
		return nil, errMissing("url")
	}
	out := append([]byte{}, b...)
	flags := binary.BigEndian.Uint32(out[u.off+8:])
	if flags&1 == 0 {
		return nil, errMissing("self contained url")
	}
	binary.BigEndian.PutUint32(out[u.off+8:], flags&^1)
	name := []byte("other.mp4")
	binary.BigEndian.PutUint32(out[u.off:], uint32(u.size+len(name)))
	return insertAt(out, u.off+u.size, name), nil
}

func urlIn(b []byte, trak hit) (hit, bool) {
	dinf, ok := boxIn(b, trak, "dinf")
	if !ok {
		return hit{}, false
	}
	dref, ok := boxIn(b, dinf, "dref")
	if !ok || dref.hdr+8 >= dref.size {
		return hit{}, false
	}
	pos := dref.off + dref.hdr + 8
	end := dref.off + dref.size
	for pos+8 <= end && pos+8 <= len(b) {
		sz := int(binary.BigEndian.Uint32(b[pos:]))
		if sz < 8 || pos+sz > end {
			return hit{}, false
		}
		if string(b[pos+4:pos+8]) == "url " {
			return hit{off: pos, size: sz, hdr: 8, typ: "url ", parent: "dref"}, true
		}
		pos += sz
	}
	return hit{}, false
}

func emptyTrack(b []byte, trak hit) ([]byte, error) {
	b = append([]byte{}, b...)
	stsz, ok := boxIn(b, trak, "stsz")
	if !ok {
		return nil, errMissing("stsz")
	}
	out := replaceRange(b, stsz.off, stsz.size, emptySTSZ())
	stco, ok := boxIn(out, trak, "stco")
	if !ok {
		return nil, errMissing("stco")
	}
	return replaceRange(out, stco.off, stco.size, emptySTCO()), nil
}

func emptySTSZ() []byte {
	b := make([]byte, 20)
	binary.BigEndian.PutUint32(b[:4], 20)
	copy(b[4:8], "stsz")
	return b
}

func emptySTCO() []byte {
	b := make([]byte, 16)
	binary.BigEndian.PutUint32(b[:4], 16)
	copy(b[4:8], "stco")
	return b
}

func trackID(b []byte, trak hit) int {
	h, ok := boxIn(b, trak, "tkhd")
	if !ok || h.off+24 > len(b) || b[h.off+8] != 0 {
		return 0
	}
	return int(binary.BigEndian.Uint32(b[h.off+20:]))
}

func dropHVCC(b []byte) ([]byte, error) {
	h, ok := findType(b, "hvcC")
	if !ok {
		return nil, errMissing("hvcC")
	}
	payload := append([]byte{}, b[h.off+h.hdr:h.off+h.size]...)
	cd, err := h265parser.NewCodecDataFromAVCDecoderConfRecord(payload)
	if err != nil {
		return nil, err
	}
	out := replaceRange(b, h.off, h.size, nil)
	sampleAt, _, ok := firstVideoSample(out)
	if !ok {
		return nil, errMissing("sample")
	}
	extra := append(append(avccNAL(cd.VPS()), avccNAL(cd.SPS())...), avccNAL(cd.PPS())...)
	out = insertInside(out, sampleAt, extra)
	stsz, ok := videoBox(out, "stsz")
	if !ok || stsz.off+24 > len(out) {
		return nil, errMissing("stsz")
	}
	if binary.BigEndian.Uint32(out[stsz.off+12:]) != 0 {
		return nil, errMissing("stsz table")
	}
	sz := binary.BigEndian.Uint32(out[stsz.off+20:])
	binary.BigEndian.PutUint32(out[stsz.off+20:], sz+uint32(len(extra)))
	return out, nil
}

func shiftFirstDataOffset(b []byte, delta int32) ([]byte, error) {
	h, ok := findType(b, "trun")
	if !ok || h.off+20 > len(b) {
		return nil, errMissing("trun")
	}
	out := append([]byte{}, b...)
	flags := binary.BigEndian.Uint32(out[h.off+8:]) & 0xffffff
	if flags&1 == 0 {
		return nil, errMissing("data_offset")
	}
	v := int32(binary.BigEndian.Uint32(out[h.off+16:]))
	binary.BigEndian.PutUint32(out[h.off+16:], uint32(v+delta))
	return out, nil
}

func bumpFirstSampleCount(b []byte, extra uint32) ([]byte, error) {
	h, ok := findType(b, "trun")
	if !ok || h.off+16 > len(b) {
		return nil, errMissing("trun")
	}
	out := append([]byte{}, b...)
	n := binary.BigEndian.Uint32(out[h.off+12:])
	if n == 0 {
		return nil, errMissing("sample_count")
	}
	binary.BigEndian.PutUint32(out[h.off+12:], n+extra)
	return out, nil
}

func cutLast(b []byte, typ string) ([]byte, error) {
	var last hit
	var found bool
	for _, h := range scanBoxes(b) {
		if h.typ == typ && h.parent == "" {
			last = h
			found = true
		}
	}
	if !found || last.size < 16 {
		return nil, errMissing(typ)
	}
	cut := last.off + last.size/2
	if typ == "mdat" {
		cut = last.off + last.hdr + (last.size-last.hdr)/2
	}
	if cut <= last.off+8 || cut >= len(b) {
		return nil, errMissing("cut")
	}
	return append([]byte{}, b[:cut]...), nil
}
