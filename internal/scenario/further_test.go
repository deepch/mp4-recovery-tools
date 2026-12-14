package scenario

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strconv"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/report"
)

func durationMismatch(t *testing.T, seed []byte) {
	mdhd := headerFields(seed, "mdhd", 24)
	stts := typedBoxes(seed, "stts")
	in, err := setMovieDurations(seed, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := headerFields(in, "mvhd", 24); len(got) != 1 || got[0] != 1 {
		t.Fatalf("mvhd duration %v", got)
	}
	if got := headerFields(in, "tkhd", 28); len(got) != 2 || got[0] != 1 || got[1] != 1 {
		t.Fatalf("tkhd duration %v", got)
	}
	if !equalUint32(headerFields(in, "mdhd", 24), mdhd) || !equalBytes(typedBoxes(in, "stts"), stts) {
		t.Fatal("mdhd or stts changed")
	}
	scale := int64(headerFields(in, "mvhd", 20)[0])
	if scale <= 0 {
		t.Fatal("movie timescale")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	want := fmt.Sprintf("old %d ms, new %d ms", int64(1)*1000/scale, rep.DurationEstimateMs)
	if detail(rep, report.WarnDurationMismatch) != want {
		t.Fatalf("warnings %#v, want %q", rep.Warnings, want)
	}
	if rep.DurationEstimateMs != base.DurationEstimateMs {
		t.Fatalf("duration %d, base %d", rep.DurationEstimateMs, base.DurationEstimateMs)
	}
}

func largesize64(t *testing.T, seed []byte) {
	mdat, ok := findType(seed, "mdat")
	if !ok || mdat.hdr != 8 {
		t.Fatal("mdat header")
	}
	in, err := sizeOneMdat(seed)
	if err != nil {
		t.Fatal(err)
	}
	if len(in) != len(seed)+8 {
		t.Fatalf("len %d", len(in))
	}
	if binary.BigEndian.Uint32(in[mdat.off:]) != 1 || string(in[mdat.off+4:mdat.off+8]) != "mdat" {
		t.Fatal("size field was not 1")
	}
	large := binary.BigEndian.Uint64(in[mdat.off+8:])
	if large != uint64(mdat.size+8) {
		t.Fatalf("largesize %d", large)
	}
	tree, err := boxtree.Walk(bytes.NewReader(in), int64(len(in)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Mdat) != 1 || tree.Mdat[0].HeaderLen != 16 || tree.Mdat[0].Actual != int64(large) || tree.Mdat[0].Truncated {
		t.Fatalf("mdat %+v", tree.Mdat)
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	wantCodes(t, rep, nil, true)
	outMdat, ok := findType(out, "mdat")
	if !ok || outMdat.hdr != 8 {
		t.Fatalf("output mdat %+v", outMdat)
	}
	if _, ok := findType(out, "co64"); ok {
		t.Fatal("offsets were widened")
	}
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) || !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("sample bytes changed")
	}
}

func mdatSizeZero(t *testing.T, seed []byte) {
	mdat, ok := findType(seed, "mdat")
	moov, mok := findType(seed, "moov")
	if !ok || !mok || moov.off > mdat.off || mdat.off+mdat.size != len(seed) {
		t.Fatalf("moov %+v mdat %+v len %d", moov, mdat, len(seed))
	}
	legal, err := setTopSize(seed, "mdat", 0)
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint32(legal[mdat.off:]) != 0 || string(legal[mdat.off+4:mdat.off+8]) != "mdat" {
		t.Fatal("legal mdat size was not zero")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, legal)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	wantCodes(t, rep, nil, true)
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) || !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("legal zero changed samples")
	}

	moved, err := moovLast(seed)
	if err != nil {
		t.Fatal(err)
	}
	movedMdat, ok := findType(moved, "mdat")
	movedMoov, mok := findType(moved, "moov")
	if !ok || !mok || movedMoov.off != movedMdat.off+movedMdat.size {
		t.Fatalf("moved mdat %+v moov %+v", movedMdat, movedMoov)
	}
	falseZero, err := setTopSize(moved, "mdat", 0)
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint32(falseZero[movedMdat.off:]) != 0 {
		t.Fatal("false mdat size was not zero")
	}
	if string(falseZero[movedMoov.off+4:movedMoov.off+8]) != "moov" {
		t.Fatal("tail moov was overwritten")
	}
	rep, err, out = repairBytes(t, falseZero)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	want := "declared 0, found " + strconv.Itoa(movedMoov.off-movedMdat.off)
	if detail(rep, report.WarnBoxSizeZero) != want {
		t.Fatalf("warnings %#v, want %q", rep.Warnings, want)
	}
	if report.Has(rep.Warnings, report.WarnMoovMissing) {
		t.Fatal("tail index was discarded")
	}
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) || !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("false zero changed samples")
	}

	bare, err := ftypPlusMdat(seed)
	if err != nil {
		t.Fatal(err)
	}
	bareZero, err := setTopSize(bare, "mdat", 0)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out = repairBytes(t, bareZero)
	if codeOf(err) != report.ErrNothingKept || len(out) != 0 {
		t.Fatalf("err %v out %d warnings %#v", err, len(out), rep.Warnings)
	}
	if !report.Has(rep.Warnings, report.WarnMoovMissing) || report.Has(rep.Warnings, report.WarnBoxSizeZero) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
}

func unknownBoxPolicy(t *testing.T, seed []byte) {
	ftyp, ok := findType(seed, "ftyp")
	if !ok {
		t.Fatal("no ftyp")
	}
	xyz := box("xyz1", make([]byte, 8))
	in := insertGap(seed, ftyp.off+ftyp.size, xyz)
	got, ok := findType(in, "xyz1")
	if !ok || got.parent != "" || got.size != 16 || string(in[got.off+4:got.off+8]) != "xyz1" {
		t.Fatalf("xyz1 %+v", got)
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if detail(rep, report.WarnUnknownBox) != "skipped xyz1 16" {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if _, ok := findType(out, "xyz1"); ok {
		t.Fatal("unknown box was copied")
	}
}

func uuidPolicy(t *testing.T, seed []byte) {
	ftyp, ok := findType(seed, "ftyp")
	if !ok {
		t.Fatal("no ftyp")
	}
	id := []byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	payload := append(append([]byte{}, id...), make([]byte, 8)...)
	raw := box("uuid", payload)
	if len(raw) != 32 {
		t.Fatalf("uuid size %d", len(raw))
	}
	in := insertGap(seed, ftyp.off+ftyp.size, raw)
	got, ok := findType(in, "uuid")
	if !ok || got.parent != "" || got.size != 32 || !bytes.Equal(in[got.off+8:got.off+24], id) {
		t.Fatalf("uuid %+v", got)
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if detail(rep, report.WarnUUID) != "00112233445566778899aabbccddeeff" {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if report.Has(rep.Warnings, report.WarnEncrypted) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if !bytes.Equal(boxSlice(out, "uuid"), raw) {
		t.Fatal("uuid was not kept")
	}
}

func trackVideoOnly(t *testing.T, seed []byte) {
	in, err := dropTrak(seed, false)
	if err != nil {
		t.Fatal(err)
	}
	trak, ok := videoTrak(in)
	if !ok || trakCount(in) != 1 || handlerOf(in, trak) != "vide" {
		t.Fatalf("trak count %d handler %q", trakCount(in), handlerOf(in, trak))
	}
	if _, ok := findType(in, "avc1"); !ok {
		t.Fatal("no avc1")
	}
	if _, ok := audioTrak(in); ok {
		t.Fatal("audio trak remains")
	}
	_, mp4a := findType(in, "mp4a")
	_, smhd := findType(in, "smhd")
	if mp4a || smhd {
		t.Fatal("audio remains")
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	wantCodes(t, rep, nil, true)
	if len(rep.Tracks) != 1 || rep.Tracks[0].Kind != "video" || rep.Tracks[0].Codec != "avc1" {
		t.Fatalf("tracks %+v", rep.Tracks)
	}
	ms, ok := trackDuration(rep, "video")
	if !ok || ms == 0 || rep.DurationEstimateMs != ms || audioKept(rep) != 0 {
		t.Fatalf("duration %d video %d audio %d", rep.DurationEstimateMs, ms, audioKept(rep))
	}
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) {
		t.Fatal("video bytes changed")
	}
}

func trackAudioOnly(t *testing.T, seed []byte) {
	in, err := dropTrak(seed, true)
	if err != nil {
		t.Fatal(err)
	}
	trak, ok := audioTrak(in)
	if !ok || trakCount(in) != 1 || handlerOf(in, trak) != "soun" {
		t.Fatalf("trak count %d handler %q", trakCount(in), handlerOf(in, trak))
	}
	if _, esds := findEsds(in); !esds {
		t.Fatal("no esds")
	}
	if _, ok := findType(in, "mp4a"); !ok {
		t.Fatal("no mp4a")
	}
	if _, ok := videoTrak(in); ok {
		t.Fatal("video trak remains")
	}
	_, avc1 := findType(in, "avc1")
	_, vmhd := findType(in, "vmhd")
	_, ulaw := findType(in, "ulaw")
	if avc1 || vmhd || ulaw {
		t.Fatal("video or g711 remains")
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	if videoKept(rep) != 0 || audioKept(rep) < 1 || len(rep.Tracks) != 1 || rep.Tracks[0].Kind != "audio" {
		t.Fatalf("tracks %+v", rep.Tracks)
	}
	if _, ok := findType(out, "stss"); ok {
		t.Fatal("stss was added")
	}
	if !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("audio bytes changed")
	}
}

func trackVideoAAC(t *testing.T, seed []byte) {
	video, vok := videoTrak(seed)
	audio, aok := audioTrak(seed)
	if !vok || !aok || handlerOf(seed, video) != "vide" || handlerOf(seed, audio) != "soun" {
		t.Fatal("seed is not video plus audio")
	}
	if _, ok := findEsds(seed); !ok {
		t.Fatal("audio entry is not esds")
	}
	if bytes.Contains(seed, []byte("ulaw")) || bytes.Contains(seed, []byte("enca")) {
		t.Fatal("audio entry is not AAC")
	}
	base := repairOK(t, seed)
	if len(base.Tracks) != 2 || base.Tracks[0].Kind != "video" || base.Tracks[0].Codec != "avc1" || base.Tracks[1].Kind != "audio" || base.Tracks[1].Codec != "mp4a" {
		t.Fatalf("tracks %+v", base.Tracks)
	}

	in, err := dropEsds(seed)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findEsds(in); ok {
		t.Fatal("esds remains")
	}
	if _, ok := findType(in, "avc1"); !ok || videoKept(repairOK(t, seed)) < 1 {
		t.Fatal("video was removed from the fixture")
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	if videoKept(rep) != videoKept(base) || audioKept(rep) != 0 {
		t.Fatalf("video %d audio %d warnings %#v", videoKept(rep), audioKept(rep), rep.Warnings)
	}
	if detail(rep, report.WarnTrackRemoved) != "removed audio" {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	ms, ok := trackDuration(rep, "video")
	if !ok || rep.DurationEstimateMs != ms || len(rep.Tracks) != 1 {
		t.Fatalf("duration %d tracks %+v", rep.DurationEstimateMs, rep.Tracks)
	}
	if rep.BytesKept != int64(len(videoPayload(seed))) || !bytes.Equal(videoPayload(seed), videoPayload(out)) {
		t.Fatal("video bytes changed or silence was added")
	}
}

func headerFields(b []byte, typ string, field int) []uint32 {
	var out []uint32
	for _, h := range scanBoxes(b) {
		if h.typ != typ || h.off+8 >= len(b) || b[h.off+8] != 0 || h.off+field+4 > len(b) {
			continue
		}
		out = append(out, binary.BigEndian.Uint32(b[h.off+field:]))
	}
	return out
}

func typedBoxes(b []byte, typ string) [][]byte {
	var out [][]byte
	for _, h := range scanBoxes(b) {
		if h.typ == typ && h.off+h.size <= len(b) {
			out = append(out, append([]byte{}, b[h.off:h.off+h.size]...))
		}
	}
	return out
}

func equalUint32(a, b []uint32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalBytes(a, b [][]byte) bool {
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

func handlerOf(b []byte, trak hit) string {
	h, ok := boxIn(b, trak, "hdlr")
	if !ok || h.off+20 > len(b) {
		return ""
	}
	return string(b[h.off+16 : h.off+20])
}

func trakCount(b []byte) int {
	n := 0
	for _, h := range scanBoxes(b) {
		if h.typ == "trak" && h.parent == "moov" {
			n++
		}
	}
	return n
}
