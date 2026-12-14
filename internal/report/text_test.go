package report

import (
	"strings"
	"testing"
)

func TestFormatNeverClaimsFullRestore(t *testing.T) {
	rep := Report{
		InputBytes:         40000000,
		OutputBytes:        12400000,
		BytesKept:          12350000,
		DurationEstimateMs: 72000,
		DurationEstimated:  false,
		Truncated:          true,
		Tracks: []TrackReport{
			{ID: 1, Kind: "video", Codec: "avc1", SamplesKept: 1800, SamplesDropped: 40, Timescale: 90000, DurationMs: 72000},
			{ID: 2, Kind: "audio", Codec: "mp4a", SamplesKept: 3400, SamplesDropped: 12, Timescale: 48000, DurationMs: 72533},
		},
		Warnings: []Warning{{Code: WarnTruncatedMdat, Offset: 28000000}, {Code: WarnSampleOutOfRange}},
	}
	text := Format(rep)
	if strings.Contains(text, "полностью") {
		t.Fatalf("text claims a full restore:\n%s", text)
	}
	if !strings.Contains(text, "Сохранено частично") {
		t.Fatalf("missing partial heading:\n%s", text)
	}
	if strings.Contains(text, "около") {
		t.Fatalf("около is only for duration_estimated:\n%s", text)
	}
	if !strings.Contains(text, "сохранено 12.4 МБ из 40.0 МБ входного файла") {
		t.Fatalf("byte line:\n%s", text)
	}
	if !strings.Contains(text, "длительность 00:01:12") {
		t.Fatalf("clock:\n%s", text)
	}
	if !strings.Contains(text, "video avc1, сэмплов 1800, отброшено 40; audio mp4a, сэмплов 3400, отброшено 12") {
		t.Fatalf("tracks:\n%s", text)
	}
}

func TestFormatEstimatedSaysAbout(t *testing.T) {
	text := Format(Report{DurationEstimated: true, DurationEstimateMs: 1500})
	if !strings.Contains(text, "Сохранено частично") || !strings.Contains(text, "длительность около 00:00:01") {
		t.Fatal(text)
	}
	if strings.Contains(text, "полностью") {
		t.Fatal(text)
	}
}

func TestFormatCleanHeading(t *testing.T) {
	text := Format(Report{})
	if !strings.HasPrefix(text, "Сохранено\n") {
		t.Fatal(text)
	}
	if strings.Contains(text, "частично") || strings.Contains(text, "полностью") {
		t.Fatal(text)
	}
}
