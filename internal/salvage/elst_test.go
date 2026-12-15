package salvage

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

func TestReadEditListVersion0(t *testing.T) {
	t.Parallel()
	raw := elstHex(t, ""+
		"00 00 00 28 65 6c 73 74 00 00 00 00 00 00 00 02"+
		"00 00 00 21 ff ff ff ff 00 01 00 00"+
		"00 00 9b 24 7f ff ff ff 80 00 00 ff")
	got, err := readEditList(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !got.present || got.version != 0 {
		t.Fatalf("list %+v", got)
	}
	want := []mp4io.Edit{
		{Duration: 0x21, MediaTime: -1, MediaRate: 1},
		{Duration: 0x9b24, MediaTime: 0x7fffffff, MediaRate: -32768},
	}
	if len(got.edits) != len(want) {
		t.Fatalf("edits %+v", got.edits)
	}
	for i := range want {
		if got.edits[i] != want[i] {
			t.Fatalf("edit %d = %+v, want %+v", i, got.edits[i], want[i])
		}
	}

	min := elstHex(t, ""+
		"00 00 00 1c 65 6c 73 74 00 00 00 00 00 00 00 01"+
		"00 00 00 01 80 00 00 00 7f ff 00 00")
	got, err = readEditList(min)
	if err != nil {
		t.Fatal(err)
	}
	wantOne := mp4io.Edit{Duration: 1, MediaTime: -2147483648, MediaRate: 32767}
	if !got.present || len(got.edits) != 1 || got.edits[0] != wantOne {
		t.Fatalf("edits %+v", got.edits)
	}
}

func TestReadEditListVersion1(t *testing.T) {
	t.Parallel()
	raw := elstHex(t, ""+
		"00 00 00 24 65 6c 73 74 01 00 00 00 00 00 00 01"+
		"00 00 00 01 00 00 00 07"+
		"ff ff ff ff 00 00 00 00"+
		"ff ff 00 07")
	got, err := readEditList(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := mp4io.Edit{Duration: 0x100000007, MediaTime: -4294967296, MediaRate: -1}
	if !got.present || got.version != 1 || len(got.edits) != 1 || got.edits[0] != want {
		t.Fatalf("list %+v", got)
	}
}

func TestReadEditListShort(t *testing.T) {
	t.Parallel()
	raw := elstHex(t, ""+
		"00 00 00 24 65 6c 73 74 01 00 00 00 00 00 00 01"+
		"00 00 00 01 00 00 00 07"+
		"ff ff ff ff 00 00 00 00"+
		"ff ff 00 07")
	for _, n := range []int{8, 12, 15, 16, 24, len(raw) - 1} {
		func() {
			defer func() {
				if recover() != nil {
					t.Fatalf("readEditList panicked on %d bytes", n)
				}
			}()
			got, err := readEditList(raw[:n])
			if err == nil {
				t.Fatalf("readEditList accepted %d bytes: %+v", n, got)
			}
		}()
	}
	func() {
		defer func() {
			if recover() != nil {
				t.Fatal("readEditList panicked on a nil buffer")
			}
		}()
		got, err := readEditList(nil)
		if err != nil || got.present {
			t.Fatalf("nil buffer %+v %v", got, err)
		}
	}()
	bad := append([]byte(nil), raw...)
	bad[8] = 2
	if _, err := readEditList(bad); err == nil {
		t.Fatal("version 2 was accepted")
	}
	v0 := elstHex(t, ""+
		"00 00 00 28 65 6c 73 74 00 00 00 00 00 00 00 02"+
		"00 00 00 21 ff ff ff ff 00 01 00 00"+
		"00 00 9b 24 7f ff ff ff 80 00 00 ff")
	if _, err := readEditList(v0[:len(v0)-1]); err == nil {
		t.Fatal("a short version 0 edit list was accepted")
	}
}

func TestShortEditListKeepsTrack(t *testing.T) {
	t.Parallel()
	seed := readSeed(t)
	base := collectSeed(t, seed)
	in := append([]byte{}, seed...)
	if !setElstCount(in, 0, 0xffffffff) {
		t.Fatal("no video elst")
	}
	got := collectSeed(t, in)
	if !sameTimeline(trackKind(base, "video"), trackKind(got, "video")) {
		t.Fatal("a short edit list dropped video")
	}
	if detailOf(got, report.WarnTrackRemoved) != "" {
		t.Fatalf("warnings %#v", got.Warnings)
	}
}

func TestReadEditListPrefersWholeBox(t *testing.T) {
	t.Parallel()
	whole := elstHex(t, ""+
		"00 00 00 1c 65 6c 73 74 00 00 00 00 00 00 00 01"+
		"00 00 00 01 80 00 00 00 7f ff 00 00")
	raw := append([]byte{0xff, 0xff, 0xff, 0xff, 'e', 'l', 's', 't'}, whole...)
	got, err := readEditList(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := mp4io.Edit{Duration: 1, MediaTime: -2147483648, MediaRate: 32767}
	if !got.present || got.version != 0 || len(got.edits) != 1 || got.edits[0] != want {
		t.Fatalf("list %+v", got)
	}
}

func TestEmptyEditListDropsTrack(t *testing.T) {
	t.Parallel()
	seed := readSeed(t)
	base := collectSeed(t, seed)
	in := append([]byte{}, seed...)
	if !setElstCount(in, 0, 0) {
		t.Fatal("no video elst")
	}
	got := collectSeed(t, in)
	if trackKind(got, "video") != nil {
		t.Fatal("empty edit list kept the video track")
	}
	audio := trackKind(got, "audio")
	baseAudio := trackKind(base, "audio")
	if audio == nil || baseAudio == nil || len(audio.Samples) != len(baseAudio.Samples) {
		t.Fatalf("audio samples changed")
	}
	if detailOf(got, report.WarnTrackRemoved) != "removed video" {
		t.Fatalf("warnings %#v", got.Warnings)
	}
}

func TestDwellKeepsMedia(t *testing.T) {
	t.Parallel()
	seed := readSeed(t)
	base := collectSeed(t, seed)
	in := append([]byte{}, seed...)
	if !setElstTimeRate(in, 0, -1, 1) {
		t.Fatal("no video elst")
	}
	got := collectSeed(t, in)
	if !sameTimeline(trackKind(base, "video"), trackKind(got, "video")) {
		t.Fatal("a dwell dropped or shifted video")
	}
	if !sameTimeline(trackKind(base, "audio"), trackKind(got, "audio")) {
		t.Fatal("a dwell changed audio")
	}
	if detailOf(got, report.WarnEditList) != "" || detailOf(got, report.WarnTrackRemoved) != "" {
		t.Fatalf("warnings %#v", got.Warnings)
	}
}

func TestMediaRateLeavesTimeline(t *testing.T) {
	t.Parallel()
	seed := readSeed(t)
	base := collectSeed(t, seed)
	in := append([]byte{}, seed...)
	if !setElstTimeRate(in, 0, 2048, 2) {
		t.Fatal("no video elst")
	}
	got := collectSeed(t, in)
	if !sameTimeline(trackKind(base, "video"), trackKind(got, "video")) {
		t.Fatal("media rate changed the video timeline")
	}
	if !sameTimeline(trackKind(base, "audio"), trackKind(got, "audio")) {
		t.Fatal("media rate changed audio")
	}
}

func TestEditPastEndKeepsSamples(t *testing.T) {
	t.Parallel()
	seed := readSeed(t)
	base := collectSeed(t, seed)
	in := append([]byte{}, seed...)
	if !setElstTimeRate(in, 0, 0x7fffffff, 1) {
		t.Fatal("no video elst")
	}
	got := collectSeed(t, in)
	if !sameTimeline(trackKind(base, "video"), trackKind(got, "video")) {
		t.Fatal("an edit past the end changed which video samples were kept")
	}
	if !sameTimeline(trackKind(base, "audio"), trackKind(got, "audio")) {
		t.Fatal("an edit past the end changed audio")
	}
	if detailOf(got, report.WarnEditList) != "edit list removed" {
		t.Fatalf("warnings %#v", got.Warnings)
	}
}

func elstHex(t *testing.T, spaced string) []byte {
	t.Helper()
	raw, err := hex.DecodeString(strings.ReplaceAll(spaced, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func collectSeed(t *testing.T, in []byte) Media {
	t.Helper()
	tree, err := boxtree.Walk(bytes.NewReader(in), int64(len(in)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return Collect(bytes.NewReader(in), int64(len(in)), tree)
}

func setElstCount(b []byte, nth int, count uint32) bool {
	off := nthElst(b, nth)
	if off < 0 || off+16 > len(b) {
		return false
	}
	binary.BigEndian.PutUint32(b[off+12:], count)
	return true
}

func setElstTimeRate(b []byte, nth int, mediaTime int32, rate int16) bool {
	off := nthElst(b, nth)
	if off < 0 || off+26 > len(b) || b[off+8] != 0 {
		return false
	}
	binary.BigEndian.PutUint32(b[off+20:], uint32(mediaTime))
	binary.BigEndian.PutUint16(b[off+24:], uint16(rate))
	return true
}

func nthElst(b []byte, nth int) int {
	from := 0
	for n := 0; n <= nth; n++ {
		i := bytes.Index(b[from:], []byte("elst"))
		if i < 0 {
			return -1
		}
		i += from
		if n == nth {
			return i - 4
		}
		from = i + 4
	}
	return -1
}

func trackKind(m Media, kind string) *Track {
	for i := range m.Tracks {
		if m.Tracks[i].Kind == kind {
			return &m.Tracks[i]
		}
	}
	return nil
}

func sameTimeline(a, b *Track) bool {
	if a == nil || b == nil || len(a.Samples) != len(b.Samples) {
		return false
	}
	for i := range a.Samples {
		if a.Samples[i].Ticks != b.Samples[i].Ticks || !bytes.Equal(a.Samples[i].Data, b.Samples[i].Data) {
			return false
		}
	}
	return true
}

func detailOf(m Media, code string) string {
	for _, w := range m.Warnings {
		if w.Code == code {
			return w.Detail
		}
	}
	return ""
}
