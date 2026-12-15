package scenario

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/check"
	"github.com/deepch/mp4-recovery-tools/internal/report"
)

func ftypMissing(t *testing.T, seed []byte) {
	in, err := dropFtyp(seed)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findType(in, "ftyp"); ok {
		t.Fatal("ftyp still present")
	}
	if len(in) < 8 || string(in[4:8]) != "moov" {
		t.Fatal("file does not start with moov")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if detail(rep, report.WarnBrandMissing) != "there was no brand, wrote isom" {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if len(out) < 12 || string(out[4:8]) != "ftyp" || string(out[8:12]) != "isom" {
		t.Fatal("output brand was not isom")
	}
}

func ftypTruncated(t *testing.T, seed []byte) {
	base := repairOK(t, seed)
	cut, err := trimFtyp(seed, 22)
	if err != nil {
		t.Fatal(err)
	}
	h, ok := findType(cut, "ftyp")
	if !ok || h.size != 22 || (h.size-8-8)%4 == 0 {
		t.Fatalf("ftyp was not cut inside the brand list: %+v", h)
	}
	if string(cut[h.off+8:h.off+12]) != "isom" {
		t.Fatal("major brand was not kept whole")
	}
	rep, err, out := repairBytes(t, cut)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	got := detail(rep, report.WarnBrandTruncated)
	if !strings.Contains(got, "brands") || !strings.Contains(got, "isom") {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if report.Has(rep.Warnings, report.WarnBrandMissing) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}

	half, err := trimFtyp(seed, 10)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out = repairBytes(t, half)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if detail(rep, report.WarnBrandMissing) != "there was no brand, wrote isom" {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
}

func ftypZeroed(t *testing.T, seed []byte) {
	in, err := zeroFtypBrand(seed)
	if err != nil {
		t.Fatal(err)
	}
	h, ok := findType(in, "ftyp")
	if !ok || h.size < 12 || !bytes.Equal(in[h.off+8:h.off+12], []byte{0, 0, 0, 0}) {
		t.Fatal("major brand was not zero")
	}
	if string(in[h.off+4:h.off+8]) != "ftyp" {
		t.Fatal("ftyp type was cleared")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if detail(rep, report.WarnBrandSubstituted) != "substituted brand isom" {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
}

func moovDuplicate(t *testing.T, seed []byte) {
	in, err := moovWithShiftedOffsets(seed)
	if err != nil {
		t.Fatal(err)
	}
	offs := topOffsets(in, "moov")
	if len(offs) != 2 || offs[1] != len(seed) {
		t.Fatalf("moov offsets %v", offs)
	}
	promised := stszSamples(in[offs[1]:])
	if promised < 1 {
		t.Fatal("second moov promises no samples")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	want := fmt.Sprintf("dropped moov at %d, samples %d", offs[1], promised)
	if detail(rep, report.WarnMoovDuplicate) != want {
		t.Fatalf("warnings %#v, want %q", rep.Warnings, want)
	}
	if _, ok := findType(out, "moov"); !ok {
		t.Fatal("output has no moov")
	}
	if len(topOffsets(out, "moov")) != 1 {
		t.Fatal("output kept both indexes")
	}
}

func sttsBad(t *testing.T, seed []byte) {
	in, err := zeroVideoDurations(seed)
	if err != nil {
		t.Fatal(err)
	}
	h, ok := videoBox(in, "stts")
	if !ok {
		t.Fatal("no video stts")
	}
	entries := int(binary.BigEndian.Uint32(in[h.off+12:]))
	if entries < 1 || h.off+16+8*entries > len(in) {
		t.Fatalf("stts entries %d", entries)
	}
	samples := 0
	for i := 0; i < entries; i++ {
		if binary.BigEndian.Uint32(in[h.off+20+8*i:]) != 0 {
			t.Fatal("video duration was not cleared")
		}
		count := int(binary.BigEndian.Uint32(in[h.off+16+8*i:]))
		if count == 0 {
			t.Fatal("video count was cleared")
		}
		samples += count
	}
	if samples < 2 {
		t.Fatalf("video sample count %d", samples)
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	if err := check.File(bytes.NewReader(out), int64(len(out))); err != nil {
		t.Fatal(err)
	}
	if videoKept(rep) != videoKept(base) || audioKept(rep) != audioKept(base) || rep.BytesKept != base.BytesKept {
		t.Fatalf("media changed: got video %d audio %d bytes %d", videoKept(rep), audioKept(rep), rep.BytesKept)
	}
	text := detail(rep, report.WarnSttsBad)
	oldSum, newSum, ok := durationSums(text)
	if !ok || oldSum != 0 {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	ms, ok := trackDuration(rep, "video")
	if !ok {
		t.Fatal("no video track")
	}
	switch newSum {
	case 10240:
		if ms != 1000 || rep.DurationEstimated {
			t.Fatalf("duration %d estimated %v from %s", ms, rep.DurationEstimated, text)
		}
	case int64(samples) * 3000:
		if ms != int64(samples)*3000*1000/90000 || !rep.DurationEstimated {
			t.Fatalf("duration %d estimated %v from %s", ms, rep.DurationEstimated, text)
		}
	default:
		t.Fatalf("new sum %d duration %d warnings %#v", newSum, ms, rep.Warnings)
	}
	if rep.Truncated {
		t.Fatal("truncated")
	}
	sttsHuge(t, seed)
	sttsShort(t, seed)
}

func freeSkipJunk(t *testing.T, seed []byte) {
	const payload = 4096
	in, err := insertFreePayload(seed, payload)
	if err != nil {
		t.Fatal(err)
	}
	free, ok := findType(in, "free")
	if !ok || free.size-free.hdr != payload {
		t.Fatalf("free %+v", free)
	}
	if _, ok := findType(in, "moov"); !ok {
		t.Fatal("moov missing")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if detail(rep, report.WarnFreeSkip) != fmt.Sprintf("dropped %d free/skip bytes", payload) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if bytes.Contains(boxSlice(out, "free"), bytes.Repeat([]byte{0}, payload)) {
		t.Fatal("free payload was copied")
	}
}

func tailExtra(t *testing.T, seed []byte) {
	base := repairOK(t, seed)
	zeros := bytes.Repeat([]byte{0}, 128)
	rep, out := repairTail(t, seed, zeros, base)
	want := "tail 128 bytes, " + strings.Repeat("00", 16)
	if detail(rep, report.WarnTailExtra) != want {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if bytes.HasSuffix(out, zeros) {
		t.Fatal("zero tail was copied")
	}

	scrap := bytes.Repeat([]byte{0xEE}, 32)
	rep, out = repairTail(t, seed, scrap, base)
	want = "tail 32 bytes, " + strings.Repeat("ee", 16)
	if detail(rep, report.WarnTailExtra) != want {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if bytes.HasSuffix(out, scrap) {
		t.Fatal("scrap tail was copied")
	}
}

func repairTail(t *testing.T, seed, tail []byte, base report.Report) (report.Report, []byte) {
	t.Helper()
	in := append(append([]byte{}, seed...), tail...)
	if sumTop(in) >= len(in) {
		t.Fatal("tail is inside a box")
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if report.Has(rep.Warnings, report.WarnResync) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	return rep, out
}

func avccMissing(t *testing.T, seed []byte) {
	in, err := dropAVCCPrepend(seed)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findType(in, "avcC"); ok {
		t.Fatal("avcC still present")
	}
	off, _, ok := firstVideoSample(in)
	if !ok || off+5 > len(in) || in[off+4]&0x1f != 7 {
		t.Fatal("first sample does not start with SPS")
	}
	base := repairOK(t, seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	if videoKept(rep) != videoKept(base) || audioKept(rep) != audioKept(base) {
		t.Fatalf("video %d audio %d", videoKept(rep), audioKept(rep))
	}
	if rep.BytesKept <= base.BytesKept {
		t.Fatalf("bytes kept %d, base %d", rep.BytesKept, base.BytesKept)
	}
	if detail(rep, report.WarnAVCCBuilt) != "avcC was built from the bitstream" {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if report.Has(rep.Warnings, report.WarnParamSetsMissing) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if _, ok := findType(out, "avcC"); !ok {
		t.Fatal("output has no avcC")
	}
	if codecsOf(rep)[0] != "avc1" {
		t.Fatalf("codecs %v", codecsOf(rep))
	}
}

func repairOK(t *testing.T, in []byte) report.Report {
	t.Helper()
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatal(err)
	}
	requireOK(t, rep, out, false, false)
	return rep
}

func sameMedia(t *testing.T, got, base report.Report) {
	t.Helper()
	if videoKept(got) != videoKept(base) || audioKept(got) != audioKept(base) || got.BytesKept != base.BytesKept {
		t.Fatalf("video %d/%d audio %d/%d bytes %d/%d warnings %#v",
			videoKept(got), videoKept(base), audioKept(got), audioKept(base), got.BytesKept, base.BytesKept, got.Warnings)
	}
}

func audioKept(rep report.Report) int {
	for _, tr := range rep.Tracks {
		if tr.Kind == "audio" {
			return tr.SamplesKept
		}
	}
	return 0
}

func trackDuration(rep report.Report, kind string) (int64, bool) {
	for _, tr := range rep.Tracks {
		if tr.Kind == kind {
			return tr.DurationMs, true
		}
	}
	return 0, false
}

func detail(rep report.Report, code string) string {
	for _, w := range rep.Warnings {
		if w.Code == code {
			return w.Detail
		}
	}
	return ""
}

func durationSums(text string) (int64, int64, bool) {
	const oldKey = "old sum "
	const newKey = "new sum "
	i := strings.Index(text, oldKey)
	j := strings.Index(text, newKey)
	if i < 0 || j < 0 {
		return 0, 0, false
	}
	oldField := text[i+len(oldKey):]
	if comma := strings.IndexByte(oldField, ','); comma >= 0 {
		oldField = oldField[:comma]
	}
	newField := text[j+len(newKey):]
	if space := strings.IndexByte(newField, ' '); space >= 0 {
		newField = newField[:space]
	}
	oldSum, err1 := strconv.ParseInt(strings.TrimSpace(oldField), 10, 64)
	newSum, err2 := strconv.ParseInt(strings.TrimSpace(newField), 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return oldSum, newSum, true
}

func topOffsets(b []byte, typ string) []int {
	var out []int
	for _, h := range scanBoxes(b) {
		if h.typ == typ && h.parent == "" {
			out = append(out, h.off)
		}
	}
	return out
}

func stszSamples(b []byte) int {
	n := 0
	for _, h := range scanBoxes(b) {
		if h.typ != "stsz" || h.size < 20 {
			continue
		}
		if binary.BigEndian.Uint32(b[h.off+12:]) != 0 {
			continue
		}
		n += int(binary.BigEndian.Uint32(b[h.off+16:]))
	}
	return n
}

func sumTop(b []byte) int {
	n := 0
	for _, h := range scanBoxes(b) {
		if h.parent == "" {
			n += h.size
		}
	}
	return n
}
