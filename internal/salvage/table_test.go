package salvage

import (
	"bytes"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

func TestCo64UsesChunkOffset64(t *testing.T) {
	box := mp4io.ChunkOffset64{Entries: []uint64{1000, 2000}}
	raw := make([]byte, box.Len())
	box.Marshal(raw)
	var strict mp4io.ChunkOffset64
	if _, err := strict.Unmarshal(raw, 40); err != nil {
		t.Fatal(err)
	}
	node := &boxtree.Node{
		FourCC: [4]byte{'c', 'o', '6', '4'},
		Actual: int64(len(raw)),
	}
	c := &collector{r: bytes.NewReader(raw)}
	got, ok := c.chunks(&mp4io.SampleTable{}, &boxtree.Node{Children: []*boxtree.Node{node}})
	if !ok || len(got) != 2 || got[0] != 1000 || got[1] != 2000 {
		t.Fatalf("offsets %v ok %v", got, ok)
	}
	if strict.Entries[0] != 1000 || strict.Entries[1] != 2000 {
		t.Fatalf("strict %+v", strict.Entries)
	}
}

func TestRangesFromTable(t *testing.T) {
	entries := []mp4io.SampleToChunkEntry{{
		FirstChunk: 1, SamplesPerChunk: 2, SampleDescId: 1,
	}}
	got, ok := rangesFromTable([]int64{100, 130}, entries, []uint32{10, 20, 5, 7})
	wantOff := []int64{100, 110, 130, 135}
	wantSize := []uint32{10, 20, 5, 7}
	if !ok || len(got) != len(wantOff) {
		t.Fatalf("ranges %v ok %v", got, ok)
	}
	for i := range got {
		if got[i].off != wantOff[i] || got[i].size != wantSize[i] || got[i].index != i {
			t.Fatalf("range %d %+v", i, got[i])
		}
	}
	if _, ok := rangesFromTable([]int64{1}, []mp4io.SampleToChunkEntry{{
		FirstChunk: 0, SamplesPerChunk: 1, SampleDescId: 1,
	}}, []uint32{1}); ok {
		t.Fatal("first chunk 0 produced ranges")
	}
}

func TestReadClippedPastEnd(t *testing.T) {
	r := bytes.NewReader([]byte("0123456789"))
	data, full := readSample(r, 8, 4, 10)
	if full || string(data) != "89" {
		t.Fatalf("clipped %q full %v", data, full)
	}
	data, full = readSample(r, 0, 4, 10)
	if !full || string(data) != "0123" {
		t.Fatalf("full %q %v", data, full)
	}
}

func TestRepairCttsKeepsSignedPrefix(t *testing.T) {
	c := &collector{}
	signed := &mp4io.CompositionOffset{
		Version: 1,
		Entries: []mp4io.CompositionOffsetEntry{{
			Count:   2,
			Offset:  0xFFFFFFE2,
			OffsetS: -30,
		}},
	}
	got, ok, fixed := c.repairCtts(signed, 2, 100000)
	if !ok || fixed || len(got) != 2 || got[0] != -30 || got[1] != -30 {
		t.Fatalf("signed %v ok %v fixed %v", got, ok, fixed)
	}

	high := &mp4io.CompositionOffset{
		Version: 0,
		Entries: []mp4io.CompositionOffsetEntry{{Count: 1, Offset: 0xFFFFFFFF}},
	}
	got, ok, fixed = c.repairCtts(high, 1, 100000)
	if !ok || !fixed || len(got) != 1 || got[0] != -1 {
		t.Fatalf("version 0 %v ok %v fixed %v", got, ok, fixed)
	}
	if len(c.out.Warnings) != 1 || c.out.Warnings[0].Detail != "version 1" {
		t.Fatalf("warnings %+v", c.out.Warnings)
	}
}

func TestRepairSttsKeepsLastZero(t *testing.T) {
	c := &collector{}
	got := c.repairStts(entryInfo{kind: "video", timescale: 10240}, []uint32{1024, 1024, 0}, 3)
	if len(got) != 3 || got[0] != 1024 || got[2] != 0 || len(c.out.Warnings) != 0 {
		t.Fatalf("durs %v warnings %+v", got, c.out.Warnings)
	}
}

func TestRepairSttsReplacesHuge(t *testing.T) {
	c := &collector{}
	got := c.repairStts(entryInfo{kind: "video", timescale: 10240}, []uint32{1024, 1024, 0x100000}, 3)
	if len(got) != 3 || got[0] != 1024 || got[1] != 1024 || got[2] != 1024 {
		t.Fatalf("durs %v", got)
	}
	if len(c.out.Warnings) != 1 || c.out.Warnings[0].Detail != "old sum 1050624, new sum 3072" {
		t.Fatalf("warnings %+v", c.out.Warnings)
	}
	kept := c.repairStts(entryInfo{kind: "video"}, []uint32{1024, 1024, 5000}, 3)
	if kept[2] != 5000 || len(c.out.Warnings) != 1 {
		t.Fatalf("moderate %v warnings %+v", kept, c.out.Warnings)
	}
}

func TestRepairSttsFillsShortTail(t *testing.T) {
	c := &collector{}
	got := c.repairStts(entryInfo{kind: "video", timescale: 10240}, []uint32{1024, 2048}, 4)
	if len(got) != 4 || got[0] != 1024 || got[1] != 2048 || got[2] != 2048 || got[3] != 2048 {
		t.Fatalf("durs %v", got)
	}
	if len(c.out.Warnings) != 1 || c.out.Warnings[0].Detail != "old sum 3072, new sum 7168" {
		t.Fatalf("warnings %+v", c.out.Warnings)
	}
}

func TestRepairCttsClampsPastMedia(t *testing.T) {
	c := &collector{}
	st := &mp4io.CompositionOffset{
		Version: 0,
		Entries: []mp4io.CompositionOffsetEntry{{Count: 2, Offset: 2048}},
	}
	got, ok, fixed := c.repairCtts(st, 2, 10240)
	if !ok || fixed || got[0] != 2048 || len(c.out.Warnings) != 0 {
		t.Fatalf("kept %v ok %v fixed %v warnings %+v", got, ok, fixed, c.out.Warnings)
	}
	far := &mp4io.CompositionOffset{
		Version: 0,
		Entries: []mp4io.CompositionOffsetEntry{{Count: 1, Offset: 0x00100000}},
	}
	got, ok, fixed = c.repairCtts(far, 1, 10240)
	if !ok || fixed || len(got) != 1 || got[0] != 0 {
		t.Fatalf("clamped %v ok %v fixed %v", got, ok, fixed)
	}
	if len(c.out.Warnings) != 1 {
		t.Fatalf("warnings %+v", c.out.Warnings)
	}
	d := c.out.Warnings[0].Detail
	if d == "" || !bytes.Contains([]byte(d), []byte("samples follow decode order")) || bytes.Contains([]byte(d), []byte("picture order")) {
		t.Fatalf("detail %q", d)
	}
}
