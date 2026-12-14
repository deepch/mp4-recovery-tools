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
	want := "" +
		"Saved in part\n" +
		"kept 12.4 MB of 40.0 MB from the input file\n" +
		"duration 00:01:12\n" +
		"tracks: video avc1, samples 1800, dropped 40; audio mp4a, samples 3400, dropped 12\n" +
		"warning: truncated_mdat\n" +
		"warning: sample_out_of_range\n"
	if text != want {
		t.Fatalf("text:\n%s", text)
	}
	if strings.Contains(text, "fully restored") || strings.Contains(text, "about") {
		t.Fatalf("text:\n%s", text)
	}
}

func TestFormatEstimatedSaysAbout(t *testing.T) {
	text := Format(Report{DurationEstimated: true, DurationEstimateMs: 1500})
	if !strings.Contains(text, "Saved in part") || !strings.Contains(text, "duration about 00:00:01") {
		t.Fatal(text)
	}
	if strings.Contains(text, "fully restored") {
		t.Fatal(text)
	}
}

func TestFormatCleanHeading(t *testing.T) {
	text := Format(Report{})
	if !strings.HasPrefix(text, "Saved\n") {
		t.Fatal(text)
	}
	if strings.Contains(text, "in part") || strings.Contains(text, "fully restored") || strings.Contains(text, "about") {
		t.Fatal(text)
	}
}
