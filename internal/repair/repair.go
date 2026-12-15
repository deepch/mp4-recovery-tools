// Package repair runs identify, walk, salvage, rebuild, remux, and check.
package repair

import (
	"context"
	"errors"
	"io"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/check"
	"github.com/deepch/mp4-recovery-tools/internal/identify"
	"github.com/deepch/mp4-recovery-tools/internal/rebuild"
	"github.com/deepch/mp4-recovery-tools/internal/remux"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/mp4-recovery-tools/internal/salvage"
)

// Input is the broken file. ScanLimit 0 reads the whole file.
type Input struct {
	R         io.ReaderAt
	Size      int64
	Name      string
	ScanLimit int64
}

// Run writes one progressive MP4. On a refusal the destination is truncated
// and the partial report still lists the warnings.
func Run(ctx context.Context, in Input, dst io.WriteSeeker) (report.Report, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rep := report.Report{
		InputBytes: in.Size,
		Tracks:     []report.TrackReport{},
		Warnings:   []report.Warning{},
	}
	if err := ctx.Err(); err != nil {
		return rep, report.Errorf(report.ErrCanceled, "canceled")
	}
	if _, err := identify.SniffRead(in.R, in.Size); err != nil {
		wipe(dst)
		return rep, asCode(err, report.ErrNotMP4)
	}
	origSize := in.Size
	r, size, tree, err := openTree(in)
	if err != nil {
		wipe(dst)
		rep.Warnings = dedupe(warningsOf(tree))
		return rep, err
	}
	if err := ctx.Err(); err != nil {
		wipe(dst)
		rep.Warnings = dedupe(warningsOf(tree))
		rep.Truncated = true
		return rep, report.Errorf(report.ErrCanceled, "canceled")
	}
	if tree.ImageBrand != "" {
		wipe(dst)
		rep.Warnings = dedupe(warningsOf(tree))
		return rep, report.Errorf(report.ErrNothingKept, "this is a HEIF image, not a movie: %s", tree.ImageBrand)
	}
	if report.Has(tree.Warnings, report.WarnBoxTooDeep) && tree.Moov == nil && len(tree.Mdat) == 0 && len(tree.Moof) == 0 {
		wipe(dst)
		rep.Warnings = dedupe(warningsOf(tree))
		return rep, report.Errorf(report.ErrNothingKept, "the box tree is too deep or too wide")
	}
	if len(tree.Mdat) == 0 && len(tree.Moof) == 0 && tree.Moov != nil {
		wipe(dst)
		rep.Warnings = dedupe(warningsOf(tree))
		return rep, report.Errorf(report.ErrNothingKept, "there is no mdat box")
	}
	media := salvage.Collect(r, size, tree)
	built := rebuild.Apply(media, tree, size)
	rep = fill(origSize, tree, built)
	if samples(built.Media) == 0 {
		wipe(dst)
		if built.Media.EncryptedOnly {
			return rep, report.Errorf(report.ErrEncrypted, "no playable track remains")
		}
		msg := built.Media.Refusal
		if msg == "" {
			msg = "nothing playable remains"
		}
		if report.Has(rep.Warnings, report.WarnBoxTooDeep) {
			msg = "the box tree is too deep or too wide"
		}
		return rep, report.Errorf(report.ErrNothingKept, "%s", msg)
	}
	if err := ctx.Err(); err != nil {
		wipe(dst)
		return rep, report.Errorf(report.ErrCanceled, "canceled")
	}
	if err := remux.Write(dst, built.Media); err != nil {
		wipe(dst)
		return rep, err
	}
	n := sizeOf(dst)
	ra, ok := dst.(io.ReaderAt)
	if !ok {
		wipe(dst)
		return rep, report.Errorf(report.ErrInconsistent, "destination cannot be reread")
	}
	if err := check.File(ra, n); err != nil {
		wipe(dst)
		return rep, asCode(err, report.ErrInconsistent)
	}
	rep.OutputBytes = n
	_, _ = dst.Seek(0, io.SeekStart)
	return rep, nil
}

func fill(input int64, tree *boxtree.Tree, built rebuild.Result) report.Report {
	all := append([]report.Warning{}, warningsOf(tree)...)
	all = append(all, built.Media.Warnings...)
	all = append(all, built.Warnings...)
	rep := report.Report{
		InputBytes:         input,
		BytesKept:          kept(built.Media),
		DurationEstimated:  built.DurationEstimated,
		Truncated:          built.Truncated,
		Tracks:             trackReports(built.Media),
		Warnings:           dedupe(all),
		DurationEstimateMs: 0,
	}
	for _, tr := range rep.Tracks {
		if tr.DurationMs > rep.DurationEstimateMs {
			rep.DurationEstimateMs = tr.DurationMs
		}
	}
	return rep
}

// openTree walks the file. A prefix is skipped when the movie offsets name
// samples in that sliced view. When they do not, and the unsliced file does,
// the bytes did not move and the original offsets are kept.
func openTree(in Input) (io.ReaderAt, int64, *boxtree.Tree, error) {
	off := identify.ContentOffset(in.R, in.Size)
	if off <= 0 || off >= in.Size-8 {
		tree, err := boxtree.Walk(in.R, in.Size, boxtree.Options{ScanLimit: in.ScanLimit})
		return in.R, in.Size, tree, err
	}
	sliced := io.NewSectionReader(in.R, off, in.Size-off)
	ssize := in.Size - off
	stree, serr := boxtree.Walk(sliced, ssize, boxtree.Options{ScanLimit: shiftedLimit(in.ScanLimit, off)})
	if serr != nil {
		return sliced, ssize, stree, serr
	}
	if salvage.SampleOffsetsMatch(sliced, ssize, stree) {
		stree.Warnings = append(stree.Warnings, report.Warning{Code: report.WarnResync, Offset: off})
		return sliced, ssize, stree, nil
	}
	ftree, ferr := boxtree.Walk(in.R, in.Size, boxtree.Options{ScanLimit: in.ScanLimit})
	if ferr == nil && salvage.SampleOffsetsMatch(in.R, in.Size, ftree) {
		return in.R, in.Size, ftree, nil
	}
	stree.Warnings = append(stree.Warnings, report.Warning{Code: report.WarnResync, Offset: off})
	return sliced, ssize, stree, nil
}

func shiftedLimit(limit, off int64) int64 {
	if limit <= 0 {
		return 0
	}
	if limit <= off {
		return 1
	}
	return limit - off
}

func warningsOf(tree *boxtree.Tree) []report.Warning {
	if tree == nil {
		return nil
	}
	return tree.Warnings
}

func trackReports(m salvage.Media) []report.TrackReport {
	out := make([]report.TrackReport, 0, len(m.Tracks))
	for i, tr := range m.Tracks {
		var ticks int64
		for _, s := range tr.Samples {
			ticks += s.Ticks
		}
		var ms int64
		if tr.Timescale > 0 {
			ms = ticks * 1000 / int64(tr.Timescale)
		}
		out = append(out, report.TrackReport{
			ID:             i + 1,
			Kind:           tr.Kind,
			Codec:          tr.FourCC,
			SamplesKept:    len(tr.Samples),
			SamplesDropped: tr.Dropped,
			Timescale:      tr.Timescale,
			DurationMs:     ms,
		})
	}
	return out
}

func kept(m salvage.Media) int64 {
	var n int64
	for _, tr := range m.Tracks {
		for _, s := range tr.Samples {
			n += int64(len(s.Data))
		}
	}
	return n
}

func samples(m salvage.Media) int {
	n := 0
	for _, tr := range m.Tracks {
		n += len(tr.Samples)
	}
	return n
}

func dedupe(in []report.Warning) []report.Warning {
	seen := map[string]bool{}
	out := make([]report.Warning, 0, len(in))
	for _, w := range in {
		if w.Code == "" || seen[w.Code] {
			continue
		}
		seen[w.Code] = true
		out = append(out, w)
	}
	return out
}

func wipe(dst io.WriteSeeker) {
	if dst == nil {
		return
	}
	if t, ok := dst.(interface{ Truncate(int64) error }); ok {
		_ = t.Truncate(0)
	}
	_, _ = dst.Seek(0, io.SeekStart)
}

func sizeOf(dst io.WriteSeeker) int64 {
	n, err := dst.Seek(0, io.SeekEnd)
	if err != nil {
		return 0
	}
	_, _ = dst.Seek(0, io.SeekStart)
	return n
}

func asCode(err error, fallback string) error {
	var ce *report.CodeError
	if errors.As(err, &ce) {
		return err
	}
	if err == nil {
		return report.Errorf(fallback, "refused")
	}
	return report.Errorf(fallback, "%v", err)
}
