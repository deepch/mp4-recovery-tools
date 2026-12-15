// Package rebuild fills sample durations and the report flags.
package rebuild

import (
	"sort"
	"time"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/mp4-recovery-tools/internal/salvage"
	"github.com/deepch/vdk/av"
)

// Result is media with durations set, plus the two report flags.
type Result struct {
	Media             salvage.Media
	Truncated         bool
	DurationEstimated bool
	Warnings          []report.Warning
}

// Apply rewrites sample ticks onto the output timescale.
// Video uses 90000. Audio uses the codec sample rate.
func Apply(m salvage.Media, tree *boxtree.Tree, inputSize int64) Result {
	est := durationWasFilled(m.Warnings)
	for i := range m.Tracks {
		tr := &m.Tracks[i]
		scale := outputScale(tr)
		def := defaultStep(tr)
		tr.Timescale = int(scale)
		for s := range tr.Samples {
			sm := &tr.Samples[s]
			rawCtts := sm.CttsTicks
			if sm.TimeKnown && sm.Ticks > 0 && sm.Timescale > 0 {
				if !sm.CttsFixed {
					sm.CttsTicks = rescale(sm.CttsTicks, int64(sm.Timescale), scale)
				}
				sm.Ticks = rescale(sm.Ticks, int64(sm.Timescale), scale)
				if sm.CttsFixed {
					sm.CttsTicks = rawCtts
				}
			} else {
				sm.Ticks = def
				sm.CttsTicks = 0
				sm.TimeKnown = false
				est = true
			}
			if sm.Ticks < 0 {
				sm.Ticks = 0
				est = true
			}
			sm.Timescale = int32(scale)
			sm.Duration = dur(sm.Ticks, scale)
			sm.CompositionOff = dur(sm.CttsTicks, scale)
		}
		if n := len(tr.Samples); n > 0 && tr.Samples[n-1].Ticks == 0 {
			tr.Samples[n-1].Ticks = medianTicks(tr.Samples[:n-1], def)
			tr.Samples[n-1].Duration = dur(tr.Samples[n-1].Ticks, scale)
			est = true
		}
	}
	var extra []report.Warning
	if est {
		extra = append(extra, report.Warning{Code: report.WarnDurationEstimated})
	}
	all := append(append([]report.Warning{}, treeWarnings(tree)...), m.Warnings...)
	all = append(all, extra...)
	return Result{
		Media:             m,
		Truncated:         truncated(tree, all, inputSize),
		DurationEstimated: est,
		Warnings:          extra,
	}
}

func durationWasFilled(warnings []report.Warning) bool {
	for _, w := range warnings {
		if w.Code == report.WarnDurationEstimated {
			return true
		}
	}
	return false
}

func outputScale(tr *salvage.Track) int64 {
	if tr.Kind == "audio" {
		if a, ok := tr.Codec.(av.AudioCodecData); ok && a.SampleRate() > 0 {
			return int64(a.SampleRate())
		}
		return 48000
	}
	return 90000
}

func defaultStep(tr *salvage.Track) int64 {
	if tr.Kind == "audio" {
		if tr.FrameTicks > 0 {
			return tr.FrameTicks
		}
		return 1024
	}
	return 3000
}

func dur(ticks, scale int64) time.Duration {
	if scale <= 0 {
		return 0
	}
	return time.Duration(ticks) * time.Second / time.Duration(scale)
}

func rescale(v, from, to int64) int64 {
	if from == 0 || v == 0 {
		return 0
	}
	return v/from*to + (v%from)*to/from
}

func medianTicks(samples []salvage.Sample, def int64) int64 {
	var v []int64
	for _, s := range samples {
		if s.Ticks > 0 {
			v = append(v, s.Ticks)
		}
	}
	if len(v) == 0 {
		return def
	}
	sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	return v[len(v)/2]
}

func treeWarnings(tree *boxtree.Tree) []report.Warning {
	if tree == nil {
		return nil
	}
	return tree.Warnings
}

func truncated(tree *boxtree.Tree, warns []report.Warning, inputSize int64) bool {
	if tree == nil {
		return true
	}
	if tree.TailTruncated {
		return true
	}
	var sum int64
	for _, n := range tree.Root {
		if n.Declared > 0 {
			sum += n.Declared
		} else {
			sum += n.Actual
		}
	}
	if inputSize < sum {
		return true
	}
	var walk func(*boxtree.Node) bool
	walk = func(n *boxtree.Node) bool {
		if n.Truncated {
			return true
		}
		for _, c := range n.Children {
			if walk(c) {
				return true
			}
		}
		return false
	}
	for _, n := range tree.Root {
		if walk(n) {
			return true
		}
	}
	for _, w := range warns {
		switch w.Code {
		case report.WarnTruncatedMdat, report.WarnSampleOutOfRange, report.WarnFragmentTruncated, report.WarnMoovMissing:
			return true
		}
	}
	return false
}
