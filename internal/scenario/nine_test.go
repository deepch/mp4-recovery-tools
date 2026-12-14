package scenario

import (
	"bytes"
	"encoding/binary"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

func boxOversized(t *testing.T, seed []byte) {
	base := repairOK(t, seed)
	h, ok := findType(seed, "mdat")
	if !ok {
		t.Fatal("no mdat")
	}
	in := append([]byte{}, seed...)
	binary.BigEndian.PutUint32(in[h.off:], 0x7FFFFFFF)
	if len(in) != len(seed) {
		t.Fatalf("size field lengthened the file: %d to %d", len(seed), len(in))
	}

	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	spy := &readCap{r: bytes.NewReader(in)}
	tree, err := boxtree.Walk(spy, int64(len(in)), boxtree.Options{})
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Mdat) != 1 {
		t.Fatalf("mdat nodes %d", len(tree.Mdat))
	}
	n := tree.Mdat[0]
	if n.Declared != 0x7FFFFFFF {
		t.Fatalf("declared %d", n.Declared)
	}
	if n.Actual != int64(h.size) || n.HeaderLen != h.hdr {
		t.Fatalf("actual %d header %d, want %d/%d", n.Actual, n.HeaderLen, h.size, h.hdr)
	}
	if spy.max > 1<<20 {
		t.Fatalf("walk read %d bytes in one call", spy.max)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 32<<20 {
		t.Fatalf("walk allocated %d bytes for a declared size of %d", grew, n.Declared)
	}
	detail := ""
	for _, w := range tree.Warnings {
		if strings.Contains(w.Detail, "2147483647") {
			detail = w.Detail
		}
	}
	if !strings.Contains(detail, "2147483647") || !strings.Contains(detail, "actual") {
		t.Fatalf("warnings %#v", tree.Warnings)
	}

	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, true, false)
	sameMedia(t, rep, base)
	if len(out) > 1<<20 {
		t.Fatalf("output length %d", len(out))
	}
	got := detailOf(rep, "2147483647")
	if !strings.Contains(got, "2147483647") || !strings.Contains(got, "actual") {
		t.Fatalf("warnings %#v", rep.Warnings)
	}

	// A size above 5242880 is not damage when the bytes are really there.
	const above = 5242880 + 64
	pad := above - h.size
	if pad < 1 {
		t.Fatal("seed mdat is already above the cap")
	}
	wide := append(append([]byte{}, seed...), bytes.Repeat([]byte{0}, pad)...)
	binary.BigEndian.PutUint32(wide[h.off:], uint32(h.size+pad))
	if int(binary.BigEndian.Uint32(wide[h.off:])) <= 5242880 {
		t.Fatal("padded mdat is not above 5242880")
	}
	tree, err = boxtree.Walk(bytes.NewReader(wide), int64(len(wide)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Mdat) != 1 || tree.Mdat[0].Declared <= 5242880 || tree.Mdat[0].Truncated || tree.Mdat[0].Declared != tree.Mdat[0].Actual {
		t.Fatalf("mdat %+v", tree.Mdat[0])
	}
	if report.Has(tree.Warnings, report.WarnBadBoxSize) || report.Has(tree.Warnings, report.WarnTruncatedMdat) {
		t.Fatalf("size above 5242880 was treated as damage: %#v", tree.Warnings)
	}
	rep, err, out = repairBytes(t, wide)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
}

func boxNestingBomb(t *testing.T, seed []byte) {
	start := time.Now()
	bare := append(ftypIsom(), nestedFree(40)...)
	rep, err, out := repairBytes(t, bare)
	if time.Since(start) > 2*time.Second {
		t.Fatal("nested free boxes hung")
	}
	if codeOf(err) != report.ErrNothingKept || len(out) != 0 || !strings.Contains(err.Error(), "the box tree is too deep or too wide") {
		t.Fatalf("err %v out %d warnings %#v", err, len(out), rep.Warnings)
	}
	if !report.Has(rep.Warnings, report.WarnBoxTooDeep) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if detail(rep, report.WarnBoxTooDeep) != "depth was cut" {
		t.Fatalf("warnings %#v", rep.Warnings)
	}

	base := repairOK(t, seed)
	moov, ok := findType(seed, "moov")
	if !ok {
		t.Fatal("no moov")
	}
	in := insertGap(seed, moov.off, nestedFree(40))
	if bytes.Contains(in, []byte("depth-mark")) {
		t.Fatal("marker collided")
	}
	// The innermost free carries a marker that must not be copied.
	marked := nestedFreeMarked(40)
	in = insertGap(seed, moov.off, marked)
	rep, err, out = repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if bytes.Contains(out, []byte("depth-mark")) {
		t.Fatal("deep free was copied")
	}
	if detail(rep, report.WarnBoxTooDeep) != "depth was cut" {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if _, ok := findType(out, "free"); ok {
		t.Fatal("deep free remains in the output")
	}

	wideStart := time.Now()
	wide := bytes.Repeat(box("free", nil), 10001)
	tree, err := boxtree.Walk(bytes.NewReader(wide), int64(len(wide)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(wideStart) > 2*time.Second {
		t.Fatal("wide level hung")
	}
	if len(tree.Root) != 10000 {
		t.Fatalf("boxes %d", len(tree.Root))
	}
	if detailOfTree(tree, report.WarnBoxTooDeep) != "too wide" {
		t.Fatalf("warnings %#v", tree.Warnings)
	}
}

func brandIsom(t *testing.T, seed []byte) {
	base := repairOK(t, seed)
	in, err := setCompat(seed, "isom", "mp42")
	if err != nil {
		t.Fatal(err)
	}
	major, compat := ftypBrands(in)
	if major != "isom" || !brandListIs(compat, "isom", "mp42") {
		t.Fatalf("input brand %s %v", major, compat)
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	major, compat = ftypBrands(out)
	if major != "isom" {
		t.Fatalf("output major %s compat %v", major, compat)
	}
	if major == "avc1" {
		t.Fatal("major brand became avc1")
	}
	if report.Has(rep.Warnings, report.WarnBrandSubstituted) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) || !bytes.Equal(audioPayload(seed), audioPayload(out)) {
		t.Fatal("samples changed for the brand")
	}
}

func brandMP42(t *testing.T, seed []byte) {
	base := repairOK(t, seed)
	in, err := setMajor(seed, "mp42")
	if err != nil {
		t.Fatal(err)
	}
	if major, _ := ftypBrands(in); major != "mp42" {
		t.Fatalf("input major %s", major)
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	if major, _ := ftypBrands(out); major != "mp42" {
		t.Fatalf("output major %s warnings %#v", major, rep.Warnings)
	}
	if !bytes.Equal(videoPayload(seed), videoPayload(out)) {
		t.Fatal("samples changed")
	}
}

func brandAVC1(t *testing.T, seed []byte) {
	base := repairOK(t, seed)
	in, err := setMajor(seed, "avc1")
	if err != nil {
		t.Fatal(err)
	}
	in, err = setCompat(in, "avc1", "isom")
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	_, compat := ftypBrands(out)
	if !containsBrand(compat, "avc1") {
		t.Fatalf("avc1 was dropped from %v", compat)
	}
	if codecsOf(rep)[0] != "avc1" {
		t.Fatalf("codecs %v", codecsOf(rep))
	}

	video, ok := videoTrak(seed)
	if !ok {
		t.Fatal("no video")
	}
	audioOnly, err := emptyTrack(in, video)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out = repairBytes(t, audioOnly)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	if videoKept(rep) != 0 || audioKept(rep) != audioKept(base) {
		t.Fatalf("video %d audio %d", videoKept(rep), audioKept(rep))
	}
	if ft := boxSlice(out, "ftyp"); bytes.Contains(ft, []byte("avc1")) {
		t.Fatal("avc1 brand stayed on an audio-only file")
	}

	hevc := readNamed(t, "hevc.mp4")
	falseBrand, err := setMajor(hevc, "avc1")
	if err != nil {
		t.Fatal(err)
	}
	falseBrand, err = setCompat(falseBrand, "avc1", "isom")
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out = repairBytes(t, falseBrand)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	if codecsOf(rep)[0] != "hvc1" {
		t.Fatalf("codecs %v", codecsOf(rep))
	}
	if ft := boxSlice(out, "ftyp"); bytes.Contains(ft, []byte("avc1")) {
		t.Fatal("avc1 brand was copied onto HEVC")
	}
	if _, ok := findType(out, "hvc1"); !ok {
		t.Fatal("output sample entry is not hvc1")
	}
}

func brandISO5(t *testing.T, seed []byte) {
	base := repairOK(t, seed)
	in, err := fragmentedFile(seed, true)
	if err != nil {
		t.Fatal(err)
	}
	in, err = setMajor(in, "iso5")
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	major, compat := ftypBrands(out)
	if major != "isom" || containsBrand(compat, "iso5") || bytes.Contains(boxSlice(out, "ftyp"), []byte("iso5")) {
		t.Fatalf("output brand %s %v", major, compat)
	}
	got := detail(rep, report.WarnBrandSubstituted)
	if !strings.Contains(got, "iso5") || !strings.Contains(got, "isom") {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
}

func brandDash(t *testing.T, seed []byte) {
	base := repairOK(t, seed)
	in, err := fragmentedFile(seed, true)
	if err != nil {
		t.Fatal(err)
	}
	in, err = setCompat(in, "iso6", "dash")
	if err != nil {
		t.Fatal(err)
	}
	if _, compat := ftypBrands(in); !containsBrand(compat, "dash") {
		t.Fatal("dash was not written")
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	sameMedia(t, rep, base)
	major, compat := ftypBrands(out)
	if major != "isom" || containsBrand(compat, "dash") || bytes.Contains(boxSlice(out, "ftyp"), []byte("dash")) {
		t.Fatalf("output brand %s %v", major, compat)
	}
	got := detail(rep, report.WarnBrandSubstituted)
	if !strings.Contains(got, "dash") || !strings.Contains(got, "isom") {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
}

func trackG711(t *testing.T, seed []byte) {
	payload := g711Payload()
	for _, format := range []string{"ulaw", "alaw"} {
		in, err := g711File(format, payload)
		if err != nil {
			t.Fatal(err)
		}
		h, ok := findType(in, "stsz")
		if !ok || binary.BigEndian.Uint32(in[h.off+12:]) != 1 || binary.BigEndian.Uint32(in[h.off+16:]) != uint32(len(payload)) {
			t.Fatalf("%s stsz %+v", format, h)
		}
		if _, ok := findType(in, format); !ok {
			t.Fatalf("input has no %s", format)
		}
		if _, ok := findType(in, "esds"); ok {
			t.Fatal("input has esds")
		}
		rep, err, out := repairBytes(t, in)
		if err != nil {
			t.Fatalf("%s %v warnings %#v", format, err, rep.Warnings)
		}
		requireOK(t, rep, out, false, false)
		if audioKept(rep) != len(payload) || videoKept(rep) != 0 {
			t.Fatalf("%s audio %d video %d", format, audioKept(rep), videoKept(rep))
		}
		if len(rep.Tracks) != 1 || rep.Tracks[0].Codec != format {
			t.Fatalf("%s tracks %#v", format, rep.Tracks)
		}
		if !bytes.Equal(mdatBody(out), payload) {
			t.Fatalf("%s bytes changed", format)
		}
		if _, ok := findType(out, format); !ok {
			t.Fatalf("output has no %s", format)
		}
		if _, ok := findType(out, "esds"); ok || codecsOf(rep)[0] == "mp4a" {
			t.Fatalf("%s was searched as AAC: %#v", format, rep.Tracks)
		}

		zeroed := zeroStco(in)
		rep, err, out = repairBytes(t, zeroed)
		if err != nil {
			t.Fatalf("%s stco %v warnings %#v", format, err, rep.Warnings)
		}
		requireOK(t, rep, out, true, false)
		if len(rep.Tracks) != 1 || rep.Tracks[0].Codec != format || !bytes.Equal(mdatBody(out), payload) {
			t.Fatalf("%s after stco codec %#v bytes %d", format, rep.Tracks, len(mdatBody(out)))
		}
		if !report.Has(rep.Warnings, report.WarnSampleOutOfRange) {
			t.Fatalf("%s warnings %#v", format, rep.Warnings)
		}
	}

	bare := append(ftypIsom(), box("mdat", payload)...)
	rep, err, out := repairBytes(t, bare)
	if codeOf(err) != report.ErrNothingKept || len(out) != 0 {
		t.Fatalf("moov gone err %v out %d warnings %#v", err, len(out), rep.Warnings)
	}
	for _, tr := range rep.Tracks {
		if tr.Codec == "ulaw" || tr.Codec == "alaw" {
			t.Fatalf("invented %s", tr.Codec)
		}
	}

	gone, err := ftypPlusMdat(seed)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out = repairBytes(t, gone)
	if len(out) != 0 && err == nil {
		for _, tr := range rep.Tracks {
			if tr.Codec == "ulaw" || tr.Codec == "alaw" {
				t.Fatal("invented g711 beside recovered video")
			}
		}
	}
	for _, tr := range rep.Tracks {
		if tr.Codec == "ulaw" || tr.Codec == "alaw" {
			t.Fatalf("invented %s from a movie payload", tr.Codec)
		}
	}
}

func heifNoMoov(t *testing.T) {
	for _, brand := range []string{"heic", "avif", "mif1", "msf1"} {
		t.Run(brand, func(t *testing.T) {
			in := heifFile(brand)
			if !bytes.Contains(in, []byte("pitm")) || !bytes.Contains(in, []byte("meta")) {
				t.Fatal("fixture has no meta/pitm")
			}
			if _, ok := findType(in, "moov"); ok {
				t.Fatal("fixture has moov")
			}
			rep, err, out := repairBytes(t, in)
			if codeOf(err) != report.ErrNothingKept || len(out) != 0 {
				t.Fatalf("err %v out %d warnings %#v", err, len(out), rep.Warnings)
			}
			if !strings.Contains(err.Error(), "this is a HEIF image, not a movie") || !strings.Contains(err.Error(), brand) {
				t.Fatalf("err %v", err)
			}
			if report.Has(rep.Warnings, report.WarnMoovMissing) {
				t.Fatalf("treated as moov-missing: %#v", rep.Warnings)
			}
			if videoKept(rep) != 0 || audioKept(rep) != 0 {
				t.Fatalf("built a movie: %#v", rep.Tracks)
			}
		})
	}
}

func detailOf(rep report.Report, needle string) string {
	for _, w := range rep.Warnings {
		if strings.Contains(w.Detail, needle) {
			return w.Detail
		}
	}
	return ""
}

func detailOfTree(tree *boxtree.Tree, code string) string {
	for _, w := range tree.Warnings {
		if w.Code == code {
			return w.Detail
		}
	}
	return ""
}

func ftypBrands(b []byte) (string, []string) {
	h, ok := findType(b, "ftyp")
	if !ok || h.size < 12 {
		return "", nil
	}
	major := string(b[h.off+8 : h.off+12])
	var compat []string
	for i := h.off + 16; i+4 <= h.off+h.size; i += 4 {
		compat = append(compat, string(b[i:i+4]))
	}
	return major, compat
}

func containsBrand(list []string, brand string) bool {
	for _, b := range list {
		if b == brand {
			return true
		}
	}
	return false
}

func brandListIs(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func setMajor(b []byte, major string) ([]byte, error) {
	if len(major) != 4 {
		return nil, errMissing("brand")
	}
	out := append([]byte{}, b...)
	h, ok := findType(out, "ftyp")
	if !ok || h.size < 12 {
		return nil, errMissing("ftyp")
	}
	copy(out[h.off+8:], major)
	return out, nil
}

func setCompat(b []byte, brands ...string) ([]byte, error) {
	h, ok := findType(b, "ftyp")
	if !ok || h.size < 16 {
		return nil, errMissing("ftyp")
	}
	payload := append([]byte{}, b[h.off+8:h.off+16]...)
	for _, brand := range brands {
		if len(brand) != 4 {
			return nil, errMissing("brand")
		}
		payload = append(payload, brand...)
	}
	return replaceRange(b, h.off, h.size, box("ftyp", payload)), nil
}

func ftypIsom() []byte {
	payload := append([]byte("isom"), 0, 0, 2, 0)
	payload = append(payload, []byte("isom")...)
	return box("ftyp", payload)
}

func nestedFree(depth int) []byte {
	b := box("free", nil)
	for i := 1; i < depth; i++ {
		b = box("free", b)
	}
	return b
}

func nestedFreeMarked(depth int) []byte {
	b := box("free", []byte("depth-mark"))
	for i := 1; i < depth; i++ {
		b = box("free", b)
	}
	return b
}

func mdatBody(b []byte) []byte {
	h, ok := findType(b, "mdat")
	if !ok || h.hdr >= h.size {
		return nil
	}
	return append([]byte{}, b[h.off+h.hdr:h.off+h.size]...)
}

func g711Payload() []byte {
	// The leading bytes look like an ADTS sync. The channel field is 0,
	// so they are not an ADTS frame. They are raw samples.
	p := []byte{0xff, 0xf1, 0x50, 0x00, 0x02, 0x1f, 0xfc}
	for len(p) < 32 {
		p = append(p, byte(len(p)))
	}
	return p
}

func g711File(format string, payload []byte) ([]byte, error) {
	ft := ftypIsom()
	mdat := box("mdat", payload)
	off := len(ft) + 8
	n := len(payload)
	tag := mp4io.ULAW
	if format == "alaw" {
		tag = mp4io.ALAW
	}
	moov := &mp4io.Movie{
		Header: &mp4io.MovieHeader{
			PreferredRate:   1,
			PreferredVolume: 1,
			Matrix:          [9]int32{0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000},
			TimeScale:       8000,
			Duration:        int32(n),
			NextTrackId:     2,
		},
		Tracks: []*mp4io.Track{{
			Header: &mp4io.TrackHeader{
				Flags:    0x0003,
				Duration: int32(n),
				Volume:   1,
				Matrix:   [9]int32{0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000},
			},
			Media: &mp4io.Media{
				Header: &mp4io.MediaHeader{
					TimeScale: 8000,
					Duration:  int32(n),
					Language:  21956,
				},
				Handler: &mp4io.HandlerRefer{
					SubType: [4]byte{'s', 'o', 'u', 'n'},
					Name:    []byte("Sound Handler"),
				},
				Info: &mp4io.MediaInfo{
					Sound: &mp4io.SoundMediaInfo{},
					Data: &mp4io.DataInfo{
						Refer: &mp4io.DataRefer{
							Url: &mp4io.DataReferUrl{Flags: 0x000001},
						},
					},
					Sample: &mp4io.SampleTable{
						SampleDesc: &mp4io.SampleDesc{
							G711Desc: &mp4io.G711Desc{
								Format:           tag,
								DataRefIdx:       1,
								NumberOfChannels: 1,
								SampleSize:       8,
								SampleRate:       8000,
							},
						},
						TimeToSample: &mp4io.TimeToSample{
							Entries: []mp4io.TimeToSampleEntry{{Count: uint32(n), Duration: 1}},
						},
						SampleToChunk: &mp4io.SampleToChunk{
							Entries: []mp4io.SampleToChunkEntry{{
								FirstChunk:      1,
								SamplesPerChunk: uint32(n),
								SampleDescId:    1,
							}},
						},
						ChunkOffset: &mp4io.ChunkOffset{Entries: []uint32{uint32(off)}},
						SampleSize:  &mp4io.SampleSize{SampleSize: 1},
					},
				},
			},
		}},
	}
	mb := make([]byte, moov.Len())
	moov.Marshal(mb)
	h, ok := findType(mb, "stsz")
	if !ok {
		return nil, errMissing("stsz")
	}
	count := make([]byte, 4)
	binary.BigEndian.PutUint32(count, uint32(n))
	mb = insertAt(mb, h.off+16, count)
	var file []byte
	file = append(file, ft...)
	file = append(file, mdat...)
	file = append(file, mb...)
	return file, nil
}

func zeroStco(b []byte) []byte {
	out := append([]byte{}, b...)
	for _, h := range scanBoxes(out) {
		if h.typ != "stco" || h.size < 16 {
			continue
		}
		n := int(binary.BigEndian.Uint32(out[h.off+12:]))
		for i := 0; i < n; i++ {
			at := h.off + 16 + 4*i
			if at+4 > len(out) {
				break
			}
			binary.BigEndian.PutUint32(out[at:], 0)
		}
	}
	return out
}

func heifFile(brand string) []byte {
	payload := append([]byte(brand), 0, 0, 0, 0)
	payload = append(payload, []byte("mif1")...)
	ftyp := box("ftyp", payload)
	pitm := make([]byte, 14)
	binary.BigEndian.PutUint32(pitm[:4], 14)
	copy(pitm[4:8], "pitm")
	pitm[13] = 1
	meta := box("meta", append([]byte{0, 0, 0, 0}, pitm...))
	return append(ftyp, meta...)
}

type readCap struct {
	r   io.ReaderAt
	max int
}

func (c *readCap) ReadAt(p []byte, off int64) (int, error) {
	if len(p) > c.max {
		c.max = len(p)
	}
	return c.r.ReadAt(p, off)
}
