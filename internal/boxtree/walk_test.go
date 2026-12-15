package boxtree

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/report"
)

func TestSizeBelowEightDoesNotFail(t *testing.T) {
	b := make([]byte, 8)
	binary.BigEndian.PutUint32(b[:4], 4)
	copy(b[4:], "free")
	tree, err := Walk(bytes.NewReader(b), int64(len(b)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Root) != 0 {
		t.Fatalf("size below 8 produced a box: %+v", tree.Root[0])
	}
}

func TestShortTailDoesNotFail(t *testing.T) {
	file := append(box("free", nil), 0x01, 0x02, 0x03)
	tree, err := Walk(bytes.NewReader(file), int64(len(file)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Root) != 1 || tree.Root[0].Truncated || tree.Root[0].Actual != 8 {
		t.Fatalf("root %+v", tree.Root)
	}
}

func TestHeaderShorterThanEight(t *testing.T) {
	tree, err := Walk(bytes.NewReader([]byte{1, 2, 3, 4}), 4, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Root) != 0 {
		t.Fatalf("short header produced a box: %+v", tree.Root[0])
	}
	if len(tree.Warnings) == 0 {
		t.Fatal("expected a warning for a header shorter than 8 bytes")
	}
}

func TestSizeZeroInTheMiddle(t *testing.T) {
	body := bytes.Repeat([]byte{0x22}, 8)
	mdat := box("mdat", body)
	free := make([]byte, 8)
	copy(free[4:], "free")
	file := append(free, mdat...)
	tree, err := Walk(bytes.NewReader(file), int64(len(file)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !report.Has(tree.Warnings, report.WarnBadBoxSize) {
		t.Fatalf("warnings = %+v, want bad_box_size", tree.Warnings)
	}
	if len(tree.Mdat) != 1 {
		t.Fatalf("mdat nodes = %d", len(tree.Mdat))
	}
}

func TestDepth65(t *testing.T) {
	payload := []byte{}
	for i := 0; i < 65; i++ {
		payload = box("moov", payload)
	}
	tree, err := Walk(bytes.NewReader(payload), int64(len(payload)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !report.Has(tree.Warnings, report.WarnBoxTooDeep) {
		t.Fatalf("warnings = %+v", tree.Warnings)
	}
	found := false
	var walk func(*Node)
	walk = func(n *Node) {
		if n.Err == report.WarnBoxTooDeep {
			found = true
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, n := range tree.Root {
		walk(n)
	}
	if !found {
		t.Fatal("no node recorded box_too_deep")
	}
}

func TestMdatSixMiBDoesNotReadBody(t *testing.T) {
	const sz = 6 << 20
	spy := &spyAt{size: sz}
	binary.BigEndian.PutUint32(spy.hdr[:4], sz)
	copy(spy.hdr[4:8], "mdat")
	tree, err := Walk(spy, sz, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Mdat) != 1 {
		t.Fatalf("mdat nodes = %d", len(tree.Mdat))
	}
	n := tree.Mdat[0]
	if n.HeaderLen != 8 || n.Declared != sz || n.Actual != sz || n.Truncated {
		t.Fatalf("mdat node = %+v", n)
	}
	if spy.max >= 4096 {
		t.Fatalf("walk read mdat body, max offset %d", spy.max)
	}
}

func TestNestedGapKeepsFollowingChild(t *testing.T) {
	mvhd := box("mvhd", bytes.Repeat([]byte{0x11}, 16))
	trak := box("trak", box("tkhd", []byte{0x22, 0x22, 0x22, 0x22}))
	gap := []byte{0x01, 0x02, 0x03, 0x04, 0x05}
	payload := append(append(append([]byte{}, mvhd...), gap...), trak...)
	file := box("moov", payload)
	tree, err := Walk(bytes.NewReader(file), int64(len(file)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if tree.Moov == nil || len(tree.Moov.Children) != 2 {
		t.Fatalf("children %d warnings %+v", childCount(tree.Moov), tree.Warnings)
	}
	if cc(tree.Moov.Children[0].FourCC) != "mvhd" || cc(tree.Moov.Children[1].FourCC) != "trak" {
		t.Fatalf("order %s %s", cc(tree.Moov.Children[0].FourCC), cc(tree.Moov.Children[1].FourCC))
	}
	var resync *report.Warning
	for i := range tree.Warnings {
		if tree.Warnings[i].Code == report.WarnResync {
			resync = &tree.Warnings[i]
			break
		}
	}
	wantAt := int64(8 + len(mvhd))
	if resync == nil || resync.Offset != wantAt || resync.Detail != "offset 32, gap 5" {
		t.Fatalf("warnings %+v", tree.Warnings)
	}
}

func TestStblBrokenSizeKeepsNextTable(t *testing.T) {
	stts := box("stts", bytes.Repeat([]byte{0x33}, 16))
	stsz := box("stsz", bytes.Repeat([]byte{0x44}, 12))
	raw := append(append([]byte{}, stts...), stsz...)
	binary.BigEndian.PutUint32(raw[:4], uint32(len(stts)+10))
	file := box("stbl", raw)
	tree, err := Walk(bytes.NewReader(file), int64(len(file)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Root) != 1 {
		t.Fatalf("root %d", len(tree.Root))
	}
	kids := tree.Root[0].Children
	if len(kids) != 2 || cc(kids[0].FourCC) != "stts" || cc(kids[1].FourCC) != "stsz" {
		t.Fatalf("children %d warnings %+v", len(kids), tree.Warnings)
	}
	if kids[0].Actual != int64(len(stts)) || kids[0].Declared != int64(len(stts)+10) {
		t.Fatalf("stts %+v", kids[0])
	}
	if !report.Has(tree.Warnings, report.WarnBadBoxSize) {
		t.Fatalf("warnings %+v", tree.Warnings)
	}
}

func TestMdatBodyIsNotScanned(t *testing.T) {
	trak := box("trak", box("tkhd", []byte{1, 2, 3, 4}))
	body := append(bytes.Repeat([]byte{0}, 32), trak...)
	file := box("mdat", body)
	tree, err := Walk(bytes.NewReader(file), int64(len(file)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Mdat) != 1 || len(tree.Mdat[0].Children) != 0 {
		t.Fatalf("mdat children %d", childCount(tree.Mdat[0]))
	}
	if tree.Moov != nil {
		t.Fatal("trak inside mdat became a movie")
	}
}

func TestFreePayloadIsNotScanned(t *testing.T) {
	body := append([]byte{0x01, 0x02}, box("trak", nil)...)
	file := box("free", body)
	tree, err := Walk(bytes.NewReader(file), int64(len(file)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Root) != 1 || len(tree.Root[0].Children) != 0 {
		t.Fatalf("free children %d warnings %+v", childCount(tree.Root[0]), tree.Warnings)
	}
}

func childCount(n *Node) int {
	if n == nil {
		return 0
	}
	return len(n.Children)
}

func TestSeedMovie(t *testing.T) {
	b, err := os.ReadFile("../../testdata/seed/minimal.mp4")
	if err != nil {
		t.Fatal(err)
	}
	tree, err := Walk(bytes.NewReader(b), int64(len(b)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if tree.Moov == nil || len(tree.Mdat) != 1 {
		t.Fatalf("moov=%v mdat=%d warnings=%+v", tree.Moov != nil, len(tree.Mdat), tree.Warnings)
	}
	if tree.Movie == nil || len(tree.Movie.Tracks) != 2 {
		t.Fatalf("movie tracks, warnings=%+v", tree.Warnings)
	}
	if len(tree.Warnings) != 0 {
		t.Fatalf("clean seed warnings = %+v", tree.Warnings)
	}
}

type spyAt struct {
	hdr  [8]byte
	size int64
	max  int64
}

func (s *spyAt) ReadAt(p []byte, off int64) (int, error) {
	end := off + int64(len(p))
	if end > s.max {
		s.max = end
	}
	for i := range p {
		at := off + int64(i)
		if at >= 0 && at < int64(len(s.hdr)) {
			p[i] = s.hdr[at]
		} else {
			p[i] = 0
		}
	}
	if off >= s.size {
		return 0, os.ErrClosed
	}
	return len(p), nil
}

func box(typ string, payload []byte) []byte {
	out := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(out[:4], uint32(len(out)))
	copy(out[4:8], typ)
	copy(out[8:], payload)
	return out
}
