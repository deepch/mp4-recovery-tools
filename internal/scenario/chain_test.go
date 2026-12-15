package scenario

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/remux"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/mp4-recovery-tools/internal/salvage"
)

// TestChainDamageSeeds damages one small AVC plus AAC file forty ways.
// Every repaired AVC sample has to chain, and an SPS in the output has to
// be bytes that were already in the damaged input.
func TestChainDamageSeeds(t *testing.T) {
	base := readSeed(t)
	for seed := 1; seed <= 40; seed++ {
		t.Run(seedName(seed), func(t *testing.T) {
			in := damageMedia(base, seed)
			_, err, out := repairBytes(t, in)
			if err != nil {
				if len(out) != 0 {
					t.Fatalf("refusal left %d bytes", len(out))
				}
				return
			}
			assertChainedVideo(t, in, out)
		})
	}
}

// TestChainBrokenTableNotCopied flips the length prefix of every video
// sample. A table that fails the chain check on every sample must not be
// copied into the repair.
func TestChainBrokenTableNotCopied(t *testing.T) {
	seed := readSeed(t)
	samples := listedVideo(t, seed)
	in := append([]byte{}, seed...)
	broken := flipEveryLength(t, in, samples)
	for _, s := range listedVideo(t, broken) {
		if avcChains(s) {
			t.Fatal("fixture still has a sample that chains")
		}
	}
	_, err, out := repairBytes(t, broken)
	if err != nil {
		if len(out) != 0 {
			t.Fatalf("refusal left %d bytes", len(out))
		}
		return
	}
	got := listedVideo(t, out)
	for i, s := range got {
		if !avcChains(s) {
			t.Fatalf("sample %d does not chain", i)
		}
	}
	payload := videoPayload(out)
	for _, s := range listedVideo(t, broken) {
		if bytes.Contains(payload, s) {
			t.Fatal("a sample that failed the chain check was copied")
		}
	}
	if len(got) > 0 {
		assertSPSInInput(t, broken, out)
	}
}

// TestChainNonIDRDropsUntilNextIDR flips one non-IDR length prefix.
// That sample and the non-IDR samples after it are absent. The next IDR stays.
func TestChainNonIDRDropsUntilNextIDR(t *testing.T) {
	built, seq := twoIDRFile(t)
	clean, err, cleanOut := repairBytes(t, built)
	if err != nil {
		t.Fatal(err)
	}
	if videoKept(clean) != 5 || audioKept(clean) != 4 {
		t.Fatalf("video %d audio %d warnings %#v", videoKept(clean), audioKept(clean), clean.Warnings)
	}
	if len(clean.Warnings) != 1 || clean.Warnings[0].Code != report.WarnDurationMismatch {
		t.Fatalf("warnings %#v", clean.Warnings)
	}
	if !bytes.Equal(videoPayload(cleanOut), concatSamples(seq)) {
		t.Fatal("clean repair changed the pictures")
	}

	damaged := append([]byte{}, built...)
	off := sampleOffset(t, damaged, 1)
	orig := append([]byte{}, listedVideo(t, damaged)[1]...)
	if orig[4]&0x1f == 5 {
		t.Fatal("sample 1 is an IDR")
	}
	damaged[off] ^= 0xff
	if avcChains(damaged[off : off+len(orig)]) {
		t.Fatal("flipped length still chains")
	}

	rep, err, out := repairBytes(t, damaged)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	want := concatSamples([][]byte{seq[0], seq[3], seq[4]})
	if !bytes.Equal(videoPayload(out), want) {
		got := listedVideo(t, out)
		t.Fatalf("video samples %d, want IDR, next IDR, and the picture after it", len(got))
	}
	if audioKept(rep) != 4 {
		t.Fatalf("audio %d", audioKept(rep))
	}
	for i, s := range listedVideo(t, out) {
		if !avcChains(s) {
			t.Fatalf("sample %d does not chain", i)
		}
	}
}

// TestChainPayloadFlipKeepsSample flips one byte inside a NAL.
// The length prefixes still chain, so the picture stays.
func TestChainPayloadFlipKeepsSample(t *testing.T) {
	seed := readSeed(t)
	samples := listedVideo(t, seed)
	in := append([]byte{}, seed...)
	off := sampleOffset(t, in, 0)
	if len(samples[0]) < 12 {
		t.Fatal("sample is short")
	}
	in[off+8] ^= 0x5a
	flipped := append([]byte{}, in[off:off+len(samples[0])]...)
	if !avcChains(flipped) {
		t.Fatal("payload flip broke the length chain")
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	if videoKept(rep) != 10 || audioKept(rep) != 48 {
		t.Fatalf("video %d audio %d warnings %#v", videoKept(rep), audioKept(rep), rep.Warnings)
	}
	if len(rep.Warnings) != 0 {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if !bytes.Contains(videoPayload(out), flipped) {
		t.Fatal("flipped picture was dropped")
	}
}

// TestChainWrongOffsetsRecoverPictures points every chunk offset outside
// the media. The mdat bytes are unchanged, so the pictures come back from
// the payload and decode.
func TestChainWrongOffsetsRecoverPictures(t *testing.T) {
	seed := readSeed(t)
	mdat, ok := findType(seed, "mdat")
	if !ok {
		t.Fatal("no mdat")
	}
	in := shiftChunkOffsets(seed, 0x100000)
	if !bytes.Equal(in[mdat.off:mdat.off+mdat.size], seed[mdat.off:mdat.off+mdat.size]) {
		t.Fatal("mdat bytes changed")
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	if videoKept(rep) < 1 {
		t.Fatalf("video %d warnings %#v", videoKept(rep), rep.Warnings)
	}
	for i, s := range listedVideo(t, out) {
		if !avcChains(s) {
			t.Fatalf("sample %d does not chain", i)
		}
	}
	assertSPSInInput(t, in, out)
	if audioKept(rep) != 0 {
		t.Fatalf("audio %d was kept from offsets that do not name its samples", audioKept(rep))
	}
	decodeWhole(t, out, videoKept(rep))
}

// TestChainClipDamage damages a real clip when one is on disk.
// A tail cut of the repaired file has to decode with no error.
func TestChainClipDamage(t *testing.T) {
	path := clipPath()
	if path == "" {
		t.Skip("no source clip")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cleanRep, cleanErr, cleanOut := repairBytes(t, base)
	if cleanErr != nil {
		t.Fatal(cleanErr)
	}
	if decodeErrorLines(t, cleanOut) != 0 {
		t.Fatal("clean repair does not decode")
	}
	if videoKept(cleanRep) != 327 || audioKept(cleanRep) != 403 {
		t.Fatalf("clean video %d audio %d warnings %#v", videoKept(cleanRep), audioKept(cleanRep), cleanRep.Warnings)
	}

	var fewer, level, more int
	for seed := 1; seed <= 20; seed++ {
		in := damageClip(base, seed)
		mode := clipMode(seed)
		_, err, out := repairBytes(t, in)
		repaired := 1 << 30
		if err == nil {
			repaired = decodeErrorLines(t, out)
			for i, s := range listedVideo(t, out) {
				if !avcChains(s) {
					t.Fatalf("seed %d sample %d does not chain", seed, i)
				}
			}
			if videoKeptReport(out) > 0 {
				assertSPSInInput(t, in, out)
			}
		}
		damaged := decodeErrorLines(t, in)
		switch {
		case err != nil || repaired > damaged:
			more++
		case repaired < damaged:
			fewer++
		default:
			level++
		}
		if mode == clipTail && (err != nil || repaired != 0) {
			t.Fatalf("tail cut seed %d repair err %v errors %d", seed, err, repaired)
		}
	}
	t.Logf("clip %s fewer %d level %d more %d", path, fewer, level, more)
}

func seedName(seed int) string {
	switch seed % 3 {
	case 0:
		return "flip-" + itoa(seed)
	case 1:
		return "delete-" + itoa(seed)
	default:
		return "zero-" + itoa(seed)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func damageMedia(base []byte, seed int) []byte {
	h, ok := findType(base, "mdat")
	if !ok || h.hdr >= h.size {
		return append([]byte{}, base...)
	}
	start := h.off + h.hdr
	end := h.off + h.size
	rng := rand.New(rand.NewSource(int64(seed)))
	span := 1 + rng.Intn(24)
	at := start + rng.Intn(end-start)
	if at+span > end {
		span = end - at
	}
	out := append([]byte{}, base...)
	switch seed % 3 {
	case 0:
		n := 1 + rng.Intn(8)
		for i := 0; i < n; i++ {
			out[start+rng.Intn(end-start)] ^= byte(1 + rng.Intn(255))
		}
	case 1:
		return append(append([]byte{}, base[:at]...), base[at+span:]...)
	default:
		for i := 0; i < span; i++ {
			out[at+i] = 0
		}
	}
	return out
}

func assertChainedVideo(t *testing.T, in, out []byte) {
	t.Helper()
	samples := listedVideo(t, out)
	for i, s := range samples {
		if !avcChains(s) {
			t.Fatalf("sample %d does not chain (%d bytes)", i, len(s))
		}
	}
	if len(samples) > 0 {
		assertSPSInInput(t, in, out)
	}
}

func assertSPSInInput(t *testing.T, in, out []byte) {
	t.Helper()
	raw, ok := findPayload(out, "avcC")
	if !ok {
		t.Fatal("no avcC")
	}
	sps, _, err := spsPPS(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(sps) == 0 || !bytes.Contains(in, sps) {
		t.Fatalf("sps %d bytes is not in the damaged input", len(sps))
	}
}

func avcChains(sample []byte) bool {
	if len(sample) < 5 {
		return false
	}
	pos := 0
	for pos < len(sample) {
		if pos+4 > len(sample) {
			return false
		}
		n := int(binary.BigEndian.Uint32(sample[pos:]))
		if n < 1 || n > 2<<20 || pos+4+n > len(sample) {
			return false
		}
		nal := sample[pos+4]
		if nal&0x80 != 0 {
			return false
		}
		switch nal & 0x1f {
		case 1, 5, 6, 7, 8, 9:
		default:
			return false
		}
		pos += 4 + n
	}
	return pos == len(sample)
}

func listedVideo(t *testing.T, b []byte) [][]byte {
	t.Helper()
	trak, ok := videoTrak(b)
	if !ok {
		return nil
	}
	stbl, ok := boxIn(b, trak, "stbl")
	if !ok {
		t.Fatal("no stbl")
	}
	samples, err := trackSamples(b, stbl)
	if err != nil {
		t.Fatal(err)
	}
	return samples
}

func videoKeptReport(b []byte) int {
	if _, ok := videoTrak(b); !ok {
		return 0
	}
	return 1
}

func sampleOffset(t *testing.T, b []byte, nth int) int {
	t.Helper()
	samples := listedVideo(t, b)
	if nth < 0 || nth >= len(samples) {
		t.Fatalf("sample %d of %d", nth, len(samples))
	}
	cursor := 0
	for i, s := range samples {
		rel := bytes.Index(b[cursor:], s)
		if rel < 0 {
			t.Fatalf("sample %d not in file", i)
		}
		off := cursor + rel
		if i == nth {
			return off
		}
		cursor = off + len(s)
	}
	t.Fatal("sample missing")
	return 0
}

func flipEveryLength(t *testing.T, b []byte, samples [][]byte) []byte {
	t.Helper()
	out := append([]byte{}, b...)
	cursor := 0
	for i, s := range samples {
		rel := bytes.Index(out[cursor:], s)
		if rel < 0 {
			t.Fatalf("sample %d not in file", i)
		}
		off := cursor + rel
		out[off] ^= 0xff
		cursor = off + len(s)
	}
	return out
}

func concatSamples(samples [][]byte) []byte {
	var out []byte
	for _, s := range samples {
		out = append(out, s...)
	}
	return out
}

func twoIDRFile(t *testing.T) ([]byte, [][]byte) {
	t.Helper()
	seed := readSeed(t)
	tree, err := boxtree.Walk(bytes.NewReader(seed), int64(len(seed)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	media := salvage.Collect(bytes.NewReader(seed), int64(len(seed)), tree)
	var video, audio *salvage.Track
	for i := range media.Tracks {
		switch media.Tracks[i].Kind {
		case "video":
			video = &media.Tracks[i]
		case "audio":
			audio = &media.Tracks[i]
		}
	}
	if video == nil || audio == nil || len(video.Samples) < 3 || len(audio.Samples) < 4 {
		t.Fatal("seed media is short")
	}
	if !video.Samples[0].Keyframe || video.Samples[1].Keyframe {
		t.Fatal("seed GOP is not IDR then non-IDR")
	}
	seq := []salvage.Sample{
		video.Samples[0], video.Samples[1], video.Samples[2],
		video.Samples[0], video.Samples[1],
	}
	var raw [][]byte
	for _, s := range seq {
		raw = append(raw, append([]byte{}, s.Data...))
	}
	built := salvage.Media{
		Tracks: []salvage.Track{
			{
				Kind: video.Kind, Codec: video.Codec, FourCC: video.FourCC,
				Samples: seq, Timescale: video.Timescale, FrameTicks: video.FrameTicks,
			},
			{
				Kind: audio.Kind, Codec: audio.Codec, FourCC: audio.FourCC,
				Samples:   append([]salvage.Sample{}, audio.Samples[:4]...),
				Timescale: audio.Timescale, FrameTicks: audio.FrameTicks,
			},
		},
	}
	f, err := os.CreateTemp(t.TempDir(), "gop-*.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := remux.Write(f, built); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return file, raw
}

func shiftChunkOffsets(b []byte, delta uint32) []byte {
	out := append([]byte{}, b...)
	for _, h := range scanBoxes(out) {
		if h.typ != "stco" && h.typ != "co64" {
			continue
		}
		if h.typ == "co64" || h.size < 16 {
			continue
		}
		n := int(binary.BigEndian.Uint32(out[h.off+12:]))
		for i := 0; i < n; i++ {
			at := h.off + 16 + 4*i
			if at+4 > len(out) {
				break
			}
			v := binary.BigEndian.Uint32(out[at:])
			binary.BigEndian.PutUint32(out[at:], v+delta)
		}
	}
	return out
}

const (
	clipFlip = iota
	clipZero
	clipDelete
	clipTail
)

func clipMode(seed int) int {
	switch {
	case seed <= 5:
		return clipFlip
	case seed <= 10:
		return clipZero
	case seed <= 15:
		return clipDelete
	default:
		return clipTail
	}
}

func damageClip(base []byte, seed int) []byte {
	rng := rand.New(rand.NewSource(int64(seed) * 10007))
	h, ok := findType(base, "mdat")
	out := append([]byte{}, base...)
	switch clipMode(seed) {
	case clipFlip:
		n := []int{8, 64, 256, 1024, 64}[seed-1]
		for i := 0; i < n; i++ {
			at := rng.Intn(len(out))
			if seed == 5 && ok {
				// One run lands in the movie, which sits at the end of this clip.
				at = h.off + h.size + rng.Intn(len(out)-(h.off+h.size))
			}
			out[at] ^= byte(1 + rng.Intn(255))
		}
		return out
	case clipZero:
		n := []int{16, 64, 256, 1024, 4096}[seed-6]
		if !ok {
			return out
		}
		start := h.off + h.hdr
		end := h.off + h.size
		if start >= end {
			return out
		}
		at := start + rng.Intn(end-start)
		if at+n > end {
			n = end - at
		}
		for i := 0; i < n; i++ {
			out[at+i] = 0
		}
		return out
	case clipDelete:
		n := []int{8, 32, 128, 512, 2048}[seed-11]
		if !ok {
			return out
		}
		start := h.off + h.hdr
		end := h.off + h.size
		room := end - start - n
		if room < 1 {
			room = 1
		}
		at := start + rng.Intn(room)
		if at+n > len(base) {
			n = len(base) - at
		}
		return append(append([]byte{}, base[:at]...), base[at+n:]...)
	default:
		n := []int{128, 1024, 8192, 65536, len(base) / 5}[seed-16]
		if n < 1 || n >= len(base) {
			n = 64
		}
		return append([]byte{}, base[:len(base)-n]...)
	}
}

func clipPath() string {
	for _, p := range []string{
		"/tmp/aosp-good.mp4",
		filepath.Join(string(os.PathSeparator), "Users", "deepweb", "Downloads", "broken-mp4", "examples", "00-source-good.mp4"),
	} {
		if st, err := os.Stat(p); err == nil && st.Size() > 0 {
			return p
		}
	}
	return ""
}

func decodeErrorLines(t *testing.T, b []byte) int {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "clip.mp4")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("ffmpeg", "-v", "error", "-i", path, "-f", "null", "-")
	raw, _ := cmd.CombinedOutput()
	n := 0
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) > 0 {
			n++
		}
	}
	return n
}
