package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/scenario"
)

func TestRepairUsage(t *testing.T) {
	dir := t.TempDir()
	seed := seedPath(t)
	code, _, stderr := run(t, "repair", seed)
	if code != 2 {
		t.Fatalf("code %d stderr %s", code, stderr)
	}
	code, _, _ = run(t, "repair", "-o", filepath.Join(dir, "missing-input.mp4"), filepath.Join(dir, "no-such-input.mp4"))
	if code != 1 {
		t.Fatalf("missing input code %d", code)
	}
}

func TestRepairNotMP4(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "no.dat")
	if err := os.WriteFile(in, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.mp4")
	code, _, _ := run(t, "repair", in, "-o", out)
	if code != 3 {
		t.Fatalf("code %d", code)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("output was written")
	}
}

func TestRepairValid(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.mp4")
	code, stdout, stderr := run(t, "repair", seedPath(t), "-o", out)
	if code != 0 {
		t.Fatalf("code %d stderr %s", code, stderr)
	}
	if !strings.HasPrefix(stdout, "Saved\n") || strings.Contains(stdout, "fully restored") {
		t.Fatalf("stdout %q", stdout)
	}
	st, err := os.Stat(out)
	if err != nil || st.Size() == 0 {
		t.Fatalf("output %v %v", st, err)
	}
}

func TestRepairEncrypted(t *testing.T) {
	dir := t.TempDir()
	seed, err := os.ReadFile(seedPath(t))
	if err != nil {
		t.Fatal(err)
	}
	damaged, err := scenario.EncryptBothTracks(seed)
	if err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "enc.mp4")
	if err := os.WriteFile(in, damaged, 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.mp4")
	code, _, stderr := run(t, "repair", in, "-o", out)
	if code != 4 {
		t.Fatalf("code %d stderr %s", code, stderr)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("output was written")
	}
}

func TestProbe(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "no.dat")
	if err := os.WriteFile(bad, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	code, _, _ := run(t, "probe", bad)
	if code != 3 {
		t.Fatalf("probe not mp4 %d", code)
	}
	code, stdout, stderr := run(t, "probe", seedPath(t))
	if code != 0 {
		t.Fatalf("probe %d %s", code, stderr)
	}
	if !strings.Contains(stdout, "kind: progressive") {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestVersion(t *testing.T) {
	code, stdout, _ := run(t, "version")
	if code != 0 || !strings.Contains(stdout, "0.1.0") {
		t.Fatalf("code %d stdout %q", code, stdout)
	}
}

func TestReportStdoutIsJSON(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.mp4")
	code, stdout, stderr := run(t, "repair", seedPath(t), "-o", out, "--report", "-")
	if code != 0 {
		t.Fatalf("code %d stderr %s", code, stderr)
	}
	if !strings.HasPrefix(strings.TrimSpace(stdout), "{") || strings.Contains(stdout, "Saved") {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestExistsWithoutForce(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.mp4")
	if err := os.WriteFile(out, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	code, _, _ := run(t, "repair", seedPath(t), "-o", out)
	if code != 2 {
		t.Fatalf("code %d", code)
	}
	b, err := os.ReadFile(out)
	if err != nil || string(b) != "keep" {
		t.Fatalf("file changed %q %v", b, err)
	}
}

func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func seedPath(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "..", "testdata", "seed", "minimal.mp4")
}
