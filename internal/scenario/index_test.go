package scenario

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/report"
)

// Pictures and audio frames taken from the seed, laid out again with no movie.
func TestMdatIndexLengthPrefixed(t *testing.T) {
	_, _, units, frames := indexMedia(t)
	payload := indexPayload(units, frames, false, nil)
	in := append(ftypIsom(), box("mdat", payload)...)
	assertIndexedMedia(t, in, units, frames)
}

func TestMdatIndexAnnexB(t *testing.T) {
	_, _, units, frames := indexMedia(t)
	payload := indexPayload(units, frames, true, nil)
	in := append(ftypIsom(), box("mdat", payload)...)
	assertIndexedMedia(t, in, units, frames)
}

func TestMdatIndexNoParameterSet(t *testing.T) {
	_, _, units, frames := indexMedia(t)
	// The same pictures and audio, without a parameter set in the media.
	bare := [][][]byte{nil, withoutParams(units[1]), units[2], units[3]}
	payload := indexPayload(bare, frames, false, nil)
	in := append(ftypIsom(), box("mdat", payload)...)
	rep, err, out := repairBytes(t, in)
	if codeOf(err) != report.ErrNothingKept || len(out) != 0 {
		t.Fatalf("err %v out %d warnings %#v", err, len(out), rep.Warnings)
	}
	for _, c := range []string{report.WarnMoovMissing, report.WarnParamSetsMissing} {
		if !report.Has(rep.Warnings, c) {
			t.Errorf("missing %s in %#v", c, rep.Warnings)
		}
	}
	text := report.Format(rep)
	if bytes.Contains([]byte(text), []byte("fully restored")) {
		t.Fatalf("text %q", text)
	}
}

func TestMdatIndexKeepsMovieSamples(t *testing.T) {
	seed := readSeed(t)
	rep, err, out := repairBytes(t, seed)
	if err != nil {
		t.Fatal(err)
	}
	if videoKept(rep) != 10 || audioKept(rep) != 48 {
		t.Fatalf("video %d audio %d", videoKept(rep), audioKept(rep))
	}
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) || !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("indexed samples were replaced")
	}
}

func TestMdatIndexShortGap(t *testing.T) {
	_, _, units, frames := indexMedia(t)
	gap := bytes.Repeat([]byte{0xA5}, 128)
	payload := indexPayload(units, frames, false, gap)
	in := append(ftypIsom(), box("mdat", payload)...)
	rep, _, out := assertIndexedMedia(t, in, units, frames)
	if bytes.Contains(videoPayload(out), gap) || bytes.Contains(audioPayload(out), gap) {
		t.Fatal("gap bytes were kept")
	}
	if rep.BytesKept >= rep.InputBytes || rep.InputBytes-rep.BytesKept < int64(len(gap)) {
		t.Fatalf("kept %d of %d, gap %d", rep.BytesKept, rep.InputBytes, len(gap))
	}
}

func TestMdatIndexLongGapStops(t *testing.T) {
	_, _, units, frames := indexMedia(t)
	// The second picture sits past the 64 KiB slide, so the scan stops.
	head := indexPayload([][][]byte{nil, units[1]}, frames[:2], false, nil)
	tail := indexPayload([][][]byte{nil, units[2], nil, units[3]}, frames[2:], false, nil)
	gap := bytes.Repeat([]byte{0xA5}, 64<<10+64)
	payload := append(append(head, gap...), tail...)
	in := append(ftypIsom(), box("mdat", payload)...)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	if videoKept(rep) != 1 || audioKept(rep) != 2 {
		t.Fatalf("video %d audio %d warnings %#v", videoKept(rep), audioKept(rep), rep.Warnings)
	}
	if !bytes.Equal(videoPayload(out), avccUnits(units[1])) {
		t.Fatal("sample before the gap changed")
	}
	if bytes.Contains(out, units[2][0]) {
		t.Fatal("sample after the long gap was kept")
	}
}

func TestMdatIndexSPSBeforeIDR(t *testing.T) {
	sps, pps, units, frames := indexMedia(t)
	other := append([]byte{}, sps...)
	other[len(other)-1] ^= 0x11
	// other precedes the real SPS. The SPS that precedes the IDR is the real one.
	lead := [][]byte{other, sps, pps}
	var nals [][]byte
	nals = append(nals, lead...)
	nals = append(nals, units[1]...)
	var payload []byte
	payload = append(payload, avccUnits(nals)...)
	payload = append(payload, adtsFrame(frames[0])...)
	payload = append(payload, adtsFrame(frames[1])...)
	payload = append(payload, avccUnits(units[2])...)
	in := append(ftypIsom(), box("mdat", payload)...)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	got, _, errSPS := spsPPS(findPayloadMust(t, out, "avcC"))
	if errSPS != nil {
		t.Fatal(errSPS)
	}
	if !bytes.Equal(got, sps) || bytes.Equal(got, other) {
		t.Fatalf("avcC sps %x", got)
	}
	if videoKept(rep) < 1 {
		t.Fatalf("video %d", videoKept(rep))
	}
}

func assertIndexedMedia(t *testing.T, in []byte, units [][][]byte, frames [][]byte) (report.Report, error, []byte) {
	t.Helper()
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	if videoKept(rep) != len(units)-1 || audioKept(rep) != len(frames) {
		t.Fatalf("video %d audio %d warnings %#v", videoKept(rep), audioKept(rep), rep.Warnings)
	}
	if codecsOf(rep)[0] != "avc1" || codecsOf(rep)[1] != "mp4a" {
		t.Fatalf("codecs %v", codecsOf(rep))
	}
	var wantVideo []byte
	for _, au := range units[1:] {
		wantVideo = append(wantVideo, avccUnits(au)...)
	}
	if !bytes.Equal(videoPayload(out), wantVideo) {
		t.Fatalf("video bytes %d want %d", len(videoPayload(out)), len(wantVideo))
	}
	var wantAudio []byte
	for _, f := range frames {
		wantAudio = append(wantAudio, f...)
	}
	if !bytes.Equal(audioPayload(out), wantAudio) {
		t.Fatal("audio bytes differ from the raw frames")
	}
	if rep.Tracks[0].Timescale != 90000 || rep.Tracks[1].Timescale != 48000 {
		t.Fatalf("timescales %d %d", rep.Tracks[0].Timescale, rep.Tracks[1].Timescale)
	}
	if deltas := sttsDeltas(t, out, "vide"); !sameInts(deltas, []int{3840, 3840, 3840}) {
		t.Fatalf("video durations %v", deltas)
	}
	if deltas := sttsDeltas(t, out, "soun"); !sameInts(deltas, []int{1024, 1024, 1024, 1024}) {
		t.Fatalf("audio durations %v", deltas)
	}
	if _, ok := findType(out, "ctts"); ok {
		t.Fatal("composition offsets were invented")
	}
	sync := stssEntries(t, out)
	if len(sync) != 1 || sync[0] != 1 {
		t.Fatalf("sync samples %v", sync)
	}
	if string(out[4:8]) != "ftyp" {
		t.Fatal("ftyp is not first")
	}
	if lastTop(out) != "moov" {
		t.Fatal("moov is not last")
	}
	if !report.Has(rep.Warnings, report.WarnMoovMissing) || !rep.DurationEstimated || !rep.Truncated {
		t.Fatalf("estimated %v truncated %v warnings %#v", rep.DurationEstimated, rep.Truncated, rep.Warnings)
	}
	text := report.Format(rep)
	if bytes.Contains([]byte(text), []byte("fully restored")) {
		t.Fatalf("text %q", text)
	}
	decodeWhole(t, out, len(units)-1)
	return rep, err, out
}

// indexMedia returns the seed parameter sets, three access units, and four
// raw AAC frames. The first access unit is the parameter sets; each later
// unit is one picture. Two audio frames sit between pictures.
func indexMedia(t *testing.T) (sps, pps []byte, units [][][]byte, frames [][]byte) {
	t.Helper()
	seed := readSeed(t)
	moov := boxSlice(seed, "moov")
	avcC, ok := findPayload(moov, "avcC")
	if !ok {
		t.Fatal("no avcC")
	}
	var err error
	sps, pps, err = spsPPS(avcC)
	if err != nil {
		t.Fatal(err)
	}
	var stbl []hit
	for _, h := range scanBoxes(seed) {
		if h.typ == "stbl" {
			stbl = append(stbl, h)
		}
	}
	videos, err := trackSamples(seed, stbl[0])
	if err != nil {
		t.Fatal(err)
	}
	audios, err := trackSamples(seed, stbl[1])
	if err != nil {
		t.Fatal(err)
	}
	if len(videos) < 3 || len(audios) < 4 {
		t.Fatal("seed is short")
	}
	units = [][][]byte{
		{sps, pps},
		avccNALs(t, videos[0]),
		avccNALs(t, videos[1]),
		avccNALs(t, videos[2]),
	}
	// The first picture's own non-VCL NALs belong to that picture.
	units[1] = append(append([][]byte{}, units[0]...), units[1]...)
	frames = [][]byte{audios[0], audios[1], audios[2], audios[3]}
	return sps, pps, units, frames
}

// indexPayload writes access units in order. units[0] is parameter sets only
// and is already included in units[1]. gap, when set, is inserted after the
// first picture.
func indexPayload(units [][][]byte, frames [][]byte, annex bool, gap []byte) []byte {
	var out []byte
	write := func(nals [][]byte) {
		if annex {
			out = append(out, annexUnits(nals)...)
			return
		}
		out = append(out, avccUnits(nals)...)
	}
	// units[1] already starts with the parameter sets.
	if len(units) > 1 {
		write(units[1])
	}
	if len(frames) > 0 {
		out = append(out, adtsFrame(frames[0])...)
	}
	if len(frames) > 1 {
		out = append(out, adtsFrame(frames[1])...)
	}
	if len(gap) > 0 {
		out = append(out, gap...)
	}
	if len(units) > 2 && len(units[2]) > 0 {
		write(units[2])
	}
	if len(frames) > 3 && len(units) > 3 {
		out = append(out, adtsFrame(frames[2])...)
		out = append(out, adtsFrame(frames[3])...)
		write(units[3])
	}
	return out
}

func withoutParams(nals [][]byte) [][]byte {
	var out [][]byte
	for _, nal := range nals {
		if len(nal) == 0 {
			continue
		}
		switch nal[0] & 0x1f {
		case 7, 8:
			continue
		default:
			out = append(out, nal)
		}
	}
	return out
}

func avccNALs(t *testing.T, sample []byte) [][]byte {
	t.Helper()
	var out [][]byte
	for off := 0; off+4 <= len(sample); {
		n := int(binary.BigEndian.Uint32(sample[off:]))
		off += 4
		if n < 1 || off+n > len(sample) {
			t.Fatalf("bad sample at %d", off)
		}
		out = append(out, append([]byte{}, sample[off:off+n]...))
		off += n
	}
	if len(out) == 0 {
		t.Fatal("no nals")
	}
	return out
}

func avccUnits(nals [][]byte) []byte {
	var out []byte
	for _, nal := range nals {
		unit := make([]byte, 4+len(nal))
		binary.BigEndian.PutUint32(unit, uint32(len(nal)))
		copy(unit[4:], nal)
		out = append(out, unit...)
	}
	return out
}

func annexUnits(nals [][]byte) []byte {
	var out []byte
	for _, nal := range nals {
		out = append(out, 0, 0, 0, 1)
		out = append(out, nal...)
	}
	return out
}

func sttsDeltas(t *testing.T, b []byte, handler string) []int {
	t.Helper()
	stts := tableInHandler(t, b, handler, "stts")
	body := b[stts.off+stts.hdr:]
	if len(body) < 8 {
		t.Fatal("short stts")
	}
	n := int(binary.BigEndian.Uint32(body[4:8]))
	var out []int
	for i := 0; i < n; i++ {
		at := 8 + 8*i
		if at+8 > len(body) {
			t.Fatal("short stts entries")
		}
		count := int(binary.BigEndian.Uint32(body[at:]))
		delta := int(binary.BigEndian.Uint32(body[at+4:]))
		for range count {
			out = append(out, delta)
		}
	}
	return out
}

func stssEntries(t *testing.T, b []byte) []int {
	t.Helper()
	stss := tableInHandler(t, b, "vide", "stss")
	body := b[stss.off+stss.hdr:]
	if len(body) < 8 {
		t.Fatal("short stss")
	}
	n := int(binary.BigEndian.Uint32(body[4:8]))
	var out []int
	for i := 0; i < n; i++ {
		at := 8 + 4*i
		out = append(out, int(binary.BigEndian.Uint32(body[at:])))
	}
	return out
}

func tableInHandler(t *testing.T, b []byte, handler, typ string) hit {
	t.Helper()
	for _, h := range scanBoxes(b) {
		if h.typ != "hdlr" {
			continue
		}
		name := string(b[h.off+h.hdr+8 : h.off+h.hdr+12])
		if name != handler {
			continue
		}
		// The sample table is a later sibling under stbl, inside this trak.
		trak := enclosing(b, h.off, "trak")
		for _, box := range scanBoxes(b) {
			if box.typ == typ && box.off > trak.off && box.off < trak.off+trak.size {
				return box
			}
		}
	}
	t.Fatalf("no %s in %s", typ, handler)
	return hit{}
}

func enclosing(b []byte, off int, typ string) hit {
	var best hit
	for _, h := range scanBoxes(b) {
		if h.typ == typ && h.off <= off && h.off+h.size > off {
			if best.size == 0 || h.size < best.size {
				best = h
			}
		}
	}
	return best
}

func lastTop(b []byte) string {
	pos := 0
	var typ string
	for pos+8 <= len(b) {
		sz := int(binary.BigEndian.Uint32(b[pos:]))
		typ = string(b[pos+4 : pos+8])
		if sz < 8 || pos+sz > len(b) {
			break
		}
		pos += sz
	}
	return typ
}

func sameInts(got, want []int) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func findPayloadMust(t *testing.T, b []byte, typ string) []byte {
	t.Helper()
	p, ok := findPayload(b, typ)
	if !ok {
		t.Fatalf("no %s", typ)
	}
	return p
}

func decodeWhole(t *testing.T, out []byte, frames int) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "out.mp4")
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("ffmpeg", "-v", "error", "-xerror", "-i", path, "-f", "null", "-")
	raw, err := cmd.CombinedOutput()
	if err != nil || len(bytes.TrimSpace(raw)) != 0 {
		t.Fatalf("ffmpeg %v %s", err, raw)
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return
	}
	probe := exec.Command("ffprobe", "-v", "error", "-count_frames", "-select_streams", "v:0",
		"-show_entries", "stream=nb_read_frames", "-of", "default=nw=1:nk=1", path)
	nraw, err := probe.Output()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	for _, c := range bytes.TrimSpace(nraw) {
		if c < '0' || c > '9' {
			t.Fatalf("frame count %q", nraw)
		}
		n = n*10 + int(c-'0')
	}
	if n != frames {
		t.Fatalf("decoded %d frames, want %d", n, frames)
	}
}
