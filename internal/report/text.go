package report

import (
	"fmt"
	"strings"
	"time"
)

// Format is the human text for the CLI and the page.
// It says «Сохранено» or «Сохранено частично» and never claims a full restore.
func Format(rep Report) string {
	var b strings.Builder
	if rep.Truncated || rep.DurationEstimated {
		b.WriteString("Сохранено частично\n")
	} else {
		b.WriteString("Сохранено\n")
	}
	fmt.Fprintf(&b, "сохранено %s МБ из %s МБ входного файла\n", mega(rep.BytesKept), mega(rep.InputBytes))
	if rep.DurationEstimated {
		fmt.Fprintf(&b, "длительность около %s\n", Clock(rep.DurationEstimateMs))
	} else {
		fmt.Fprintf(&b, "длительность %s\n", Clock(rep.DurationEstimateMs))
	}
	if len(rep.Tracks) > 0 {
		b.WriteString("дорожки: ")
		for i, tr := range rep.Tracks {
			if i > 0 {
				b.WriteString("; ")
			}
			fmt.Fprintf(&b, "%s %s, сэмплов %d, отброшено %d", tr.Kind, tr.Codec, tr.SamplesKept, tr.SamplesDropped)
		}
		b.WriteByte('\n')
	}
	for _, w := range rep.Warnings {
		fmt.Fprintf(&b, "предупреждение: %s\n", w.Code)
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
