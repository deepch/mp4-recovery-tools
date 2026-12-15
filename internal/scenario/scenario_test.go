package scenario

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/check"
	"github.com/deepch/mp4-recovery-tools/internal/repair"
	"github.com/deepch/mp4-recovery-tools/internal/report"
)

func TestScenarios(t *testing.T) {
	seed := readSeed(t)
	for _, sc := range scenarios(seed) {
		t.Run(sc.id, func(t *testing.T) {
			sc.run(t)
		})
	}
}

func TestMissingCatalogHeadings(t *testing.T) {
	have := map[string]bool{"mdat-truncated": true}
	tests := []struct {
		name string
		ids  []string
		want []string
	}{
		{
			name: "architecture minimum without a heading",
			ids: []string{
				"valid-passthrough",
				"moov-at-end-cut",
				"bad-box-size",
				"stco-out-of-range",
				"fragmented-truncated",
				"encrypted",
				"unsupported-av1",
				"size-one-mdat",
			},
		},
		{
			name: "other id present as a heading",
			ids:  []string{"mdat-truncated"},
		},
		{
			name: "other id absent",
			ids:  []string{"ftyp-shifted"},
			want: []string{"ftyp-shifted"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := missingCatalogHeadings(tt.ids, have)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("missing %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCatalogCovered(t *testing.T) {
	root := moduleRoot(t)
	path := filepath.Join(root, "docs", "REPAIR-SCENARIOS.md")
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			t.Skip("docs/REPAIR-SCENARIOS.md is not on this branch")
		}
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, id := range catalogIDs(b) {
		have[id] = true
	}
	var ids []string
	for _, sc := range scenarios(nil) {
		ids = append(ids, sc.id)
	}
	for _, id := range missingCatalogHeadings(ids, have) {
		t.Errorf("scenario %s is not a heading in the catalog", id)
	}
}

type scenario struct {
	id  string
	run func(t *testing.T)
}

func scenarios(seed []byte) []scenario {
	return []scenario{
		{"valid-passthrough", func(t *testing.T) { validPassthrough(t, seed) }},
		{"mdat-truncated", func(t *testing.T) { mdatTruncated(t, seed) }},
		{"moov-missing", func(t *testing.T) { moovMissing(t, seed) }},
		{"moov-at-end-cut", func(t *testing.T) { moovAtEndCut(t, seed) }},
		{"moov-truncated", func(t *testing.T) { moovTruncated(t, seed) }},
		{"bad-box-size", func(t *testing.T) { badBoxSize(t, seed) }},
		{"stco-out-of-range", func(t *testing.T) { stcoOutOfRange(t, seed) }},
		{"not-mp4", func(t *testing.T) { notMP4(t) }},
		{"fragmented-truncated", func(t *testing.T) { fragmentedCut(t, seed) }},
		{"encrypted", func(t *testing.T) { encrypted(t, seed) }},
		{"unsupported-av1", func(t *testing.T) { unsupportedAV1(t, seed) }},
		{"size-one-mdat", func(t *testing.T) { sizeOne(t, seed) }},
		{"ftyp-shifted", func(t *testing.T) { ftypShifted(t, seed) }},
		{"mdat-no-index", func(t *testing.T) { moovMissing(t, seed) }},
		{"box-size-past-eof", func(t *testing.T) { mdatTruncated(t, seed) }},
		{"download-truncated", func(t *testing.T) { mdatTruncated(t, seed) }},
		{"stco-bad", func(t *testing.T) { stcoOutOfRange(t, seed) }},
		{"co64-bad", func(t *testing.T) { co64Offsets(t, seed) }},
		{"encrypt-senc-pssh", func(t *testing.T) { encryptPSSH(t, seed) }},
		{"ftyp-missing", func(t *testing.T) { ftypMissing(t, seed) }},
		{"ftyp-truncated", func(t *testing.T) { ftypTruncated(t, seed) }},
		{"ftyp-zeroed", func(t *testing.T) { ftypZeroed(t, seed) }},
		{"moov-duplicate", func(t *testing.T) { moovDuplicate(t, seed) }},
		{"moov-inner-gap", func(t *testing.T) { moovInnerGap(t, seed) }},
		{"stts-bad", func(t *testing.T) { sttsBad(t, seed) }},
		{"free-skip-junk", func(t *testing.T) { freeSkipJunk(t, seed) }},
		{"tail-extra", func(t *testing.T) { tailExtra(t, seed) }},
		{"avcc-missing", func(t *testing.T) { avccMissing(t, seed) }},
		{"box-size-wrong", func(t *testing.T) { boxSizeWrong(t, seed) }},
		{"box-overlaps-mdat", func(t *testing.T) { boxOverlapsMdat(t, seed) }},
		{"stbl-broken-size", func(t *testing.T) { stblBrokenSize(t, seed) }},
		{"box-size-zero", func(t *testing.T) { boxSizeZero(t, seed) }},
		{"ctts-bad", func(t *testing.T) { cttsBad(t, seed) }},
		{"ctts-past-media", func(t *testing.T) { cttsPastMedia(t, seed) }},
		{"stsc-bad", func(t *testing.T) { stscBad(t, seed) }},
		{"stss-bad", func(t *testing.T) { stssBad(t, seed) }},
		{"stsz-bad", func(t *testing.T) { stszBad(t, seed) }},
		{"mdat-missing", func(t *testing.T) { mdatMissing(t, seed) }},
		{"moov-before-mdat", func(t *testing.T) { moovBeforeMdat(t, seed) }},
		{"duration-mismatch", func(t *testing.T) { durationMismatch(t, seed) }},
		{"largesize-64", func(t *testing.T) { largesize64(t, seed) }},
		{"mdat-size-zero", func(t *testing.T) { mdatSizeZero(t, seed) }},
		{"unknown-box-policy", func(t *testing.T) { unknownBoxPolicy(t, seed) }},
		{"uuid-policy", func(t *testing.T) { uuidPolicy(t, seed) }},
		{"track-video-only", func(t *testing.T) { trackVideoOnly(t, seed) }},
		{"track-audio-only", func(t *testing.T) { trackAudioOnly(t, seed) }},
		{"track-video-aac", func(t *testing.T) { trackVideoAAC(t, seed) }},
		{"elst-bad", func(t *testing.T) { elstBad(t, seed) }},
		{"dref-external", func(t *testing.T) { drefExternal(t, seed) }},
		{"track-empty", func(t *testing.T) { trackEmpty(t, seed) }},
		{"track-hevc", func(t *testing.T) { trackHEVC(t) }},
		{"frag-moof-mdat", func(t *testing.T) { fragMoofMdat(t, seed) }},
		{"frag-tfhd-trun-broken", func(t *testing.T) { fragTfhdTrunBroken(t, seed) }},
		{"frag-last-incomplete", func(t *testing.T) { fragLastIncomplete(t, seed) }},
		{"frag-mfra-missing", func(t *testing.T) { fragMfraMissing(t, seed) }},
		{"box-oversized", func(t *testing.T) { boxOversized(t, seed) }},
		{"box-nesting-bomb", func(t *testing.T) { boxNestingBomb(t, seed) }},
		{"brand-isom", func(t *testing.T) { brandIsom(t, seed) }},
		{"brand-mp42", func(t *testing.T) { brandMP42(t, seed) }},
		{"brand-avc1", func(t *testing.T) { brandAVC1(t, seed) }},
		{"brand-iso5", func(t *testing.T) { brandISO5(t, seed) }},
		{"brand-dash", func(t *testing.T) { brandDash(t, seed) }},
		{"track-g711", func(t *testing.T) { trackG711(t, seed) }},
		{"heif-no-moov", func(t *testing.T) { heifNoMoov(t) }},
		{"moov-renamed-free", func(t *testing.T) { moovRenamedFree(t, seed) }},
		{"moov-size-short", func(t *testing.T) { moovSizeShort(t, seed) }},
		{"stco-nearby-shift", func(t *testing.T) { stcoNearbyShift(t, seed) }},
		{"mdat-hole", func(t *testing.T) { mdatHole(t, seed) }},
	}
}

func validPassthrough(t *testing.T, seed []byte) {
	rep, err, out := repairBytes(t, seed)
	if err != nil {
		t.Fatal(err)
	}
	requireOK(t, rep, out, false, false)
	if videoKept(rep) < 10 {
		t.Fatalf("video samples %d", videoKept(rep))
	}
	if codecsOf(rep)[0] != "avc1" || codecsOf(rep)[1] != "mp4a" {
		t.Fatalf("codecs %v", codecsOf(rep))
	}
	wantCodes(t, rep, nil, true)
	if bytes.Equal(boxSlice(seed, "moov"), boxSlice(out, "moov")) {
		t.Fatal("original moov was copied")
	}
	if rep.DurationEstimateMs != 1021 || rep.DurationEstimated {
		t.Fatalf("duration %d estimated %v", rep.DurationEstimateMs, rep.DurationEstimated)
	}
	text := report.Format(rep)
	if !strings.HasPrefix(text, "Saved\n") || strings.Contains(text, "fully restored") {
		t.Fatalf("text %q", text)
	}
	maybeProbe(t, seed, out)
}

func mdatTruncated(t *testing.T, seed []byte) {
	in, err := cutMdat70(seed)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatal(err)
	}
	requireOK(t, rep, out, true, false)
	n := videoKept(rep)
	if n < 1 || n >= 10 {
		t.Fatalf("video samples %d", n)
	}
	if !report.Has(rep.Warnings, report.WarnSampleOutOfRange) && !report.Has(rep.Warnings, report.WarnTruncatedMdat) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
}

func moovMissing(t *testing.T, _ []byte) {
	in, err := ftypPlusMdat(readNamed(t, "inband.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	assertInbandMoovGone(t, in)
}

func moovAtEndCut(t *testing.T, _ []byte) {
	in, err := moovMovedThenCut(readNamed(t, "inband.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	assertInbandMoovGone(t, in)
}

func assertInbandMoovGone(t *testing.T, in []byte) {
	t.Helper()
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, true, true)
	if videoKept(rep) < 1 {
		t.Fatalf("video samples %d warnings %#v", videoKept(rep), rep.Warnings)
	}
	if !report.Has(rep.Warnings, report.WarnMoovMissing) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
}

func TestMoovMissingWithoutInbandConfig(t *testing.T) {
	in, err := ftypPlusMdat(readSeed(t))
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out := repairBytes(t, in)
	if codeOf(err) != report.ErrNothingKept || len(out) != 0 {
		t.Fatalf("err %v out %d warnings %#v", err, len(out), rep.Warnings)
	}
	for _, c := range []string{report.WarnMoovMissing, report.WarnParamSetsMissing, report.WarnAACConfigMissing} {
		if !report.Has(rep.Warnings, c) {
			t.Errorf("missing %s in %#v", c, rep.Warnings)
		}
	}
}

func moovTruncated(t *testing.T, seed []byte) {
	in, err := cutFirstStbl(seed)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out := repairBytes(t, in)
	if codeOf(err) != report.ErrNothingKept || len(out) != 0 {
		t.Fatalf("err %v out %d", err, len(out))
	}
	if !report.Has(rep.Warnings, report.WarnMoovTruncated) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if videoKept(rep) != 0 {
		t.Fatalf("kept video %d", videoKept(rep))
	}
}

func badBoxSize(t *testing.T, seed []byte) {
	in := hugeFtyp(seed)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatal(err)
	}
	requireOK(t, rep, out, true, false)
	if !report.Has(rep.Warnings, report.WarnBadBoxSize) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if videoKept(rep) < 10 {
		t.Fatalf("video samples %d", videoKept(rep))
	}
}

func stcoOutOfRange(t *testing.T, seed []byte) {
	in, err := stcoPastEOF(seed)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatal(err)
	}
	requireOK(t, rep, out, true, false)
	if !report.Has(rep.Warnings, report.WarnSampleOutOfRange) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if videoKept(rep) < 1 || videoKept(rep) >= 10 {
		t.Fatalf("video samples %d", videoKept(rep))
	}
}

func ftypShifted(t *testing.T, seed []byte) {
	in := append(bytes.Repeat([]byte{0xAA}, 512), seed...)
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	if videoKept(rep) < 10 {
		t.Fatalf("video samples %d", videoKept(rep))
	}
	wantCodes(t, rep, []string{report.WarnResync}, true)
	if len(out) < 8 || string(out[4:8]) != "ftyp" {
		t.Fatal("prefix was copied")
	}
}

func co64Offsets(t *testing.T, seed []byte) {
	in, err := stcoToCo64(seed)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findType(in, "co64"); !ok {
		t.Fatal("input has no co64")
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, false, false)
	if videoKept(rep) < 10 {
		t.Fatalf("video samples %d", videoKept(rep))
	}
	if _, ok := findType(out, "stco"); !ok {
		t.Fatal("output has no stco")
	}
	if _, ok := findType(out, "co64"); ok {
		t.Fatal("output kept co64")
	}
}

func encryptPSSH(t *testing.T, seed []byte) {
	in, err := insertPSSH(seed)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out := repairBytes(t, in)
	if codeOf(err) != report.ErrEncrypted || len(out) != 0 {
		t.Fatalf("err %v out %d warnings %#v", err, len(out), rep.Warnings)
	}
	if !report.Has(rep.Warnings, report.WarnEncrypted) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
}

func notMP4(t *testing.T) {
	rep, err, out := repairBytes(t, []byte("hello"))
	if codeOf(err) != report.ErrNotMP4 || len(out) != 0 {
		t.Fatalf("err %v out %d report %#v", err, len(out), rep)
	}
}

func fragmentedCut(t *testing.T, seed []byte) {
	in, err := fragmentedTruncated(seed)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatalf("%v warnings %#v", err, rep.Warnings)
	}
	requireOK(t, rep, out, true, false)
	for _, c := range []string{report.WarnFragmentedFlattened, report.WarnFragmentTruncated} {
		if !report.Has(rep.Warnings, c) {
			t.Errorf("missing %s in %#v", c, rep.Warnings)
		}
	}
	if videoKept(rep) < 1 {
		t.Fatal("no video")
	}
}

func encrypted(t *testing.T, seed []byte) {
	video, err := EncryptVideo(seed)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out := repairBytes(t, video)
	if err != nil {
		t.Fatal(err)
	}
	requireOK(t, rep, out, false, false)
	if !report.Has(rep.Warnings, report.WarnEncrypted) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if got := codecsOf(rep); len(got) != 1 || got[0] != "mp4a" {
		t.Fatalf("codecs %v", got)
	}

	both, err := EncryptBothTracks(seed)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out = repairBytes(t, both)
	if codeOf(err) != report.ErrEncrypted || len(out) != 0 {
		t.Fatalf("err %v out %d warnings %#v", err, len(out), rep.Warnings)
	}
}

func unsupportedAV1(t *testing.T, seed []byte) {
	in, err := retagAV1(seed)
	if err != nil {
		t.Fatal(err)
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatal(err)
	}
	requireOK(t, rep, out, false, false)
	if !report.Has(rep.Warnings, report.WarnCodecUnsupported) {
		t.Fatalf("warnings %#v", rep.Warnings)
	}
	if got := codecsOf(rep); len(got) != 1 || got[0] != "mp4a" {
		t.Fatalf("codecs %v", got)
	}
	stsd := boxSlice(out, "stsd")
	if bytes.Contains(stsd, []byte("av01")) {
		t.Fatal("av01 was written")
	}
}

func sizeOne(t *testing.T, seed []byte) {
	in, err := sizeOneMdat(seed)
	if err != nil {
		t.Fatal(err)
	}
	if len(in) != len(seed)+8 {
		t.Fatalf("size %d want %d", len(in), len(seed)+8)
	}
	tree, err := boxtree.Walk(bytes.NewReader(in), int64(len(in)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Mdat) != 1 || tree.Mdat[0].HeaderLen != 16 {
		t.Fatalf("mdat header %v", tree.Mdat)
	}
	rep, err, out := repairBytes(t, in)
	if err != nil {
		t.Fatal(err)
	}
	requireOK(t, rep, out, false, false)
	if videoKept(rep) < 10 {
		t.Fatalf("video samples %d", videoKept(rep))
	}
	wantCodes(t, rep, nil, true)
}

func requireOK(t *testing.T, rep report.Report, out []byte, truncated, estimated bool) {
	t.Helper()
	if rep.Truncated != truncated || rep.DurationEstimated != estimated {
		t.Fatalf("truncated %v estimated %v warnings %#v", rep.Truncated, rep.DurationEstimated, rep.Warnings)
	}
	if err := check.File(bytes.NewReader(out), int64(len(out))); err != nil {
		t.Fatal(err)
	}
	text := report.Format(rep)
	if strings.Contains(text, "fully restored") {
		t.Fatalf("text %q", text)
	}
}

func repairBytes(t *testing.T, in []byte) (report.Report, error, []byte) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "out-*.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rep, runErr := repair.Run(context.Background(), repair.Input{
		R: bytes.NewReader(in), Size: int64(len(in)), Name: "in.mp4",
	}, f)
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if runErr != nil && st.Size() != 0 {
		t.Fatalf("refusal left %d bytes: %v", st.Size(), runErr)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return rep, runErr, out
}

func wantCodes(t *testing.T, rep report.Report, codes []string, exact bool) {
	t.Helper()
	got := map[string]int{}
	for _, w := range rep.Warnings {
		got[w.Code]++
	}
	for _, c := range codes {
		if got[c] == 0 {
			t.Errorf("missing warning %s in %#v", c, rep.Warnings)
		}
	}
	if exact && len(got) != len(codes) {
		t.Errorf("warnings %#v, want exactly %v", rep.Warnings, codes)
	}
}

func videoKept(rep report.Report) int {
	for _, tr := range rep.Tracks {
		if tr.Kind == "video" {
			return tr.SamplesKept
		}
	}
	return 0
}

func codecsOf(rep report.Report) []string {
	var out []string
	for _, tr := range rep.Tracks {
		out = append(out, tr.Codec)
	}
	return out
}

func codeOf(err error) string {
	var ce *report.CodeError
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

func readSeed(t *testing.T) []byte {
	t.Helper()
	return readNamed(t, "minimal.mp4")
}

func readNamed(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(moduleRoot(t), "testdata", "seed", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestInbandSeed(t *testing.T) {
	got := readNamed(t, "inband.mp4")
	want, err := BuildInband(readSeed(t))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("inband.mp4 %d bytes, builder %d bytes", len(got), len(want))
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

// catalogHeading matches a catalog heading of the form ### `id`.
var catalogHeading = regexp.MustCompile("(?m)^###[ \\t]+`([a-z][a-z0-9-]{0,40})`")

// catalogHeadingOptional is the architecture-minimum set that is tested here
// and has no heading in the catalog.
func catalogHeadingOptional(id string) bool {
	switch id {
	case "valid-passthrough",
		"moov-at-end-cut",
		"bad-box-size",
		"stco-out-of-range",
		"fragmented-truncated",
		"encrypted",
		"unsupported-av1",
		"size-one-mdat":
		return true
	default:
		return false
	}
}

func missingCatalogHeadings(ids []string, have map[string]bool) []string {
	var missing []string
	for _, id := range ids {
		if catalogHeadingOptional(id) || have[id] {
			continue
		}
		missing = append(missing, id)
	}
	return missing
}

func catalogIDs(b []byte) []string {
	seen := map[string]bool{}
	var ids []string
	for _, m := range catalogHeading.FindAllSubmatch(b, -1) {
		id := string(m[1])
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

func maybeProbe(t *testing.T, seed, out []byte) {
	t.Helper()
	if os.Getenv("MP4RECOVER_FFPROBE") != "1" {
		return
	}
	sd := probeDuration(t, seed)
	od := probeDuration(t, out)
	if od > sd+0.001 {
		t.Fatalf("output duration %v is greater than seed %v", od, sd)
	}
}

func probeDuration(t *testing.T, b []byte) float64 {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "f.mp4")
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "default=nw=1:nk=1", path)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
