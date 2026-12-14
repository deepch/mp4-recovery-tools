package report

import (
	"fmt"
	"strings"
	"time"
)

// Format is the human text for the CLI and the page.
// The heading is Saved, or Saved in part when the file is cut or the
// duration was estimated. It does not say the file was fully restored.
func Format(rep Report) string {
	var b strings.Builder
	if rep.Truncated || rep.DurationEstimated {
		b.WriteString("Saved in part\n")
	} else {
		b.WriteString("Saved\n")
	}
	fmt.Fprintf(&b, "kept %s MB of %s MB from the input file\n", mega(rep.BytesKept), mega(rep.InputBytes))
	if rep.DurationEstimated {
		fmt.Fprintf(&b, "duration about %s\n", Clock(rep.DurationEstimateMs))
	} else {
		fmt.Fprintf(&b, "duration %s\n", Clock(rep.DurationEstimateMs))
	}
	if len(rep.Tracks) > 0 {
		b.WriteString("tracks: ")
		for i, tr := range rep.Tracks {
			if i > 0 {
				b.WriteString("; ")
			}
			fmt.Fprintf(&b, "%s %s, samples %d, dropped %d", tr.Kind, tr.Codec, tr.SamplesKept, tr.SamplesDropped)
		}
		b.WriteByte('\n')
	}
	for _, w := range rep.Warnings {
		fmt.Fprintf(&b, "warning: %s\n", w.Code)
	}
	return b.String()
}

// Clock renders milliseconds as HH:MM:SS.
func Clock(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	d := time.Duration(ms) * time.Millisecond
	h := int(d / time.Hour)
	d -= time.Duration(h) * time.Hour
	m := int(d / time.Minute)
	d -= time.Duration(m) * time.Minute
	s := int(d / time.Second)
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}

// mega formats a byte count as decimal megabytes with one fractional digit.
func mega(n int64) string {
	if n < 0 {
		n = 0
	}
	tenths := (n*10 + 500000) / 1000000
	return fmt.Sprintf("%d.%d", tenths/10, tenths%10)
}
