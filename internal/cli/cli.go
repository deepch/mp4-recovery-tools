// Package cli is the mp4recover command.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/identify"
	"github.com/deepch/mp4-recovery-tools/internal/repair"
	"github.com/deepch/mp4-recovery-tools/internal/report"
)

// Version is the CLI version string.
const Version = "0.1.0"

// Run executes one invocation. args are the arguments after the program name.
func Run(args []string, stdout, stderr io.Writer) int {
	log := slog.New(slog.NewTextHandler(stderr, nil))
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: mp4recover repair|probe|version")
		return 2
	}
	switch args[0] {
	case "repair":
		return repairCmd(args[1:], stdout, stderr, log)
	case "probe":
		return probeCmd(args[1:], stdout, stderr, log)
	case "version":
		if len(args) != 1 {
			fmt.Fprintln(stderr, "usage: mp4recover version")
			return 2
		}
		fmt.Fprintln(stdout, Version)
		return 0
	default:
		fmt.Fprintln(stderr, "usage: mp4recover repair|probe|version")
		return 2
	}
}

type repairFlags struct {
	output     string
	report     string
	haveReport bool
	force      bool
	scan       int64
	input      string
}

func repairCmd(args []string, stdout, stderr io.Writer, log *slog.Logger) int {
	f, err := parseRepair(args)
	if err != nil {
		fmt.Fprintln(stderr, "usage: mp4recover repair <input> -o <output>")
		return 2
	}
	if _, err := os.Stat(f.output); err == nil && !f.force {
		fmt.Fprintln(stderr, "output exists")
		return 2
	}
	if f.haveReport && f.report != "-" {
		if _, err := os.Stat(f.report); err == nil && !f.force {
			fmt.Fprintln(stderr, "report exists")
			return 2
		}
	}
	in, err := os.Open(f.input)
	if err != nil {
		log.Error("open", "err", err)
		return 1
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		log.Error("stat", "err", err)
		return 1
	}
	if st.Size() > maxBytes() {
		fmt.Fprintln(stderr, "file_too_large")
		return 6
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.output), ".mp4recover-*")
	if err != nil {
		log.Error("temp", "err", err)
		return 1
	}
	tmpName := tmp.Name()
	published := false
	defer func() {
		tmp.Close()
		if !published {
			os.Remove(tmpName)
		}
	}()
	rep, runErr := repair.Run(context.Background(), repair.Input{
		R: in, Size: st.Size(), Name: filepath.Base(f.input), ScanLimit: f.scan,
	}, tmp)
	if runErr != nil {
		log.Error("repair", "code", codeOf(runErr))
		return exitCode(runErr)
	}
	if err := tmp.Close(); err != nil {
		log.Error("close", "err", err)
		return 1
	}
	if err := os.Rename(tmpName, f.output); err != nil {
		log.Error("rename", "err", err)
		return 1
	}
	published = true
	if err := writeReport(f, rep, stdout); err != nil {
		log.Error("report", "err", err)
		return 1
	}
	if !(f.haveReport && f.report == "-") {
		fmt.Fprint(stdout, report.Format(rep))
	}
	return 0
}

func writeReport(f repairFlags, rep report.Report, stdout io.Writer) error {
	if !f.haveReport {
		return nil
	}
	var dst io.Writer
	if f.report == "-" {
		dst = stdout
	} else {
		w, err := os.Create(f.report)
		if err != nil {
			return err
		}
		defer w.Close()
		dst = w
	}
	enc := json.NewEncoder(dst)
	enc.SetEscapeHTML(false)
	return enc.Encode(rep)
}

func probeCmd(args []string, stdout, stderr io.Writer, log *slog.Logger) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(stderr, "usage: mp4recover probe <input>")
		return 2
	}
	in, err := os.Open(args[0])
	if err != nil {
		log.Error("open", "err", err)
		return 1
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		log.Error("stat", "err", err)
		return 1
	}
	if _, err := identify.SniffRead(in, st.Size()); err != nil {
		log.Error("probe", "code", codeOf(err))
		if codeOf(err) == report.ErrNotMP4 {
			return 3
		}
		return 1
	}
	tree, err := boxtree.Walk(in, st.Size(), boxtree.Options{})
	if err != nil {
		log.Error("walk", "err", err)
		return exitCode(err)
	}
	fmt.Fprintf(stdout, "kind: %s\n", tree.Kind)
	for _, w := range tree.Warnings {
		fmt.Fprintf(stdout, "warning: %s\n", w.Code)
	}
	return 0
}

func parseRepair(args []string) (repairFlags, error) {
	var f repairFlags
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		name, val, has := splitFlag(a)
		if name == "" {
			return f, errors.New("flag")
		}
		switch name {
		case "o", "output", "report", "scan-limit":
			if !has {
				if i+1 >= len(args) {
					return f, errors.New("flag")
				}
				i++
				val = args[i]
			}
			switch name {
			case "o", "output":
				f.output = val
			case "report":
				f.report = val
				f.haveReport = true
			default:
				n, err := strconv.ParseInt(val, 10, 64)
				if err != nil || n < 0 {
					return f, errors.New("flag")
				}
				f.scan = n
			}
		case "force":
			if has && val != "true" {
				return f, errors.New("flag")
			}
			f.force = true
		default:
			return f, errors.New("flag")
		}
	}
	if len(pos) != 1 || f.output == "" {
		return f, errors.New("usage")
	}
	f.input = pos[0]
	return f, nil
}

func splitFlag(a string) (name, val string, has bool) {
	if strings.HasPrefix(a, "--") {
		a = strings.TrimPrefix(a, "--")
	} else if strings.HasPrefix(a, "-") {
		a = strings.TrimPrefix(a, "-")
	} else {
		return "", "", false
	}
	if i := strings.IndexByte(a, '='); i >= 0 {
		return a[:i], a[i+1:], true
	}
	return a, "", false
}

func maxBytes() int64 {
	const def = int64(1 << 31)
	v := os.Getenv("MP4RECOVER_MAX_BYTES")
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return def
	}
	return n
}

func exitCode(err error) int {
	switch codeOf(err) {
	case report.ErrNotMP4:
		return 3
	case report.ErrNothingKept, report.ErrEncrypted:
		return 4
	case report.ErrInconsistent:
		return 5
	case report.ErrTooLarge:
		return 6
	case "":
		if err == nil {
			return 0
		}
		return 1
	default:
		return 1
	}
}

func codeOf(err error) string {
	var ce *report.CodeError
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}
