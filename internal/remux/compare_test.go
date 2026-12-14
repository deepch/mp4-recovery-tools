package remux

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/rebuild"
	"github.com/deepch/mp4-recovery-tools/internal/salvage"
	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/format/mp4"
)

func TestMatchesMuxerExceptFtypAndLastDuration(t *testing.T) {
	seed, err := os.ReadFile(filepath.Join("..", "..", "testdata", "seed", "minimal.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	if len(seed) >= 5<<20 {
		t.Fatal("seed is too large for the comparison")
	}
	tree, err := boxtree.Walk(bytes.NewReader(seed), int64(len(seed)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	media := salvage.Collect(bytes.NewReader(seed), int64(len(seed)), tree)
	if len(media.Tracks) < 2 || len(media.Tracks[0].Samples) < 2 {
		t.Fatalf("tracks %#v", media.Tracks)
	}
	built := rebuild.Apply(media, tree, int64(len(seed)))
	ours := writeTemp(t, func(f *os.File) {
		if err := Write(f, built.Media); err != nil {
			t.Fatal(err)
		}
	})
	theirs := writeTemp(t, func(f *os.File) {
		mux := mp4.NewMuxer(f)
		var codecs []av.CodecData
		for _, tr := range media.Tracks {
			codecs = append(codecs, tr.Codec)
		}
		if err := mux.WriteHeader(codecs); err != nil {
			t.Fatal(err)
		}
		for i, tr := range media.Tracks {
			for _, s := range tr.Samples {
				pkt := av.Packet{
					Idx:             int8(i),
					Data:            s.Data,
					IsKeyFrame:      s.Keyframe,
					Time:            s.DecodeTime,
					CompositionTime: s.CompositionOff,
				}
				if err := mux.WritePacket(pkt); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := mux.WriteTrailer(); err != nil {
			t.Fatal(err)
		}
	})
	if len(ours) >= 5<<20 {
		t.Fatalf("output %d", len(ours))
	}
	ourCC := fourccs(t, ours)
	theirCC := fourccs(t, theirs)
	if !ourCC["ftyp"] || theirCC["ftyp"] {
		t.Fatalf("ftyp ours %v theirs %v", ourCC["ftyp"], theirCC["ftyp"])
	}
	delete(ourCC, "ftyp")
	if len(ourCC) != len(theirCC) {
		t.Fatalf("fourccs ours %v theirs %v", keys(ourCC), keys(theirCC))
	}
	for k := range theirCC {
		if !ourCC[k] {
			t.Errorf("missing fourcc %s", k)
		}
	}
	oc := sampleCounts(t, ours)
	tc := sampleCounts(t, theirs)
	if len(oc) != len(tc) {
		t.Fatalf("counts %v vs %v", oc, tc)
	}
	for i := range oc {
		if oc[i] != tc[i] {
			t.Fatalf("track %d samples %d vs %d", i, oc[i], tc[i])
		}
	}
	if lastDuration(t, ours) == 0 {
		t.Fatal("last sample duration is 0")
	}
}

func writeTemp(t *testing.T, fn func(*os.File)) []byte {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "mux-*.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fn(f)
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func fourccs(t *testing.T, b []byte) map[string]bool {
	t.Helper()
	tree, err := boxtree.Walk(bytes.NewReader(b), int64(len(b)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	set := map[string]bool{}
	var walk func(*boxtree.Node)
	walk = func(n *boxtree.Node) {
		if n == nil {
			return
		}
		set[string(n.FourCC[:])] = true
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, n := range tree.Root {
		walk(n)
	}
	return set
}

func sampleCounts(t *testing.T, b []byte) []int {
	t.Helper()
	tree, err := boxtree.Walk(bytes.NewReader(b), int64(len(b)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if tree.Movie == nil {
		t.Fatal("no movie")
	}
	var out []int
	for _, tr := range tree.Movie.Tracks {
		st := tr.Media.Info.Sample
		out = append(out, len(st.SampleSize.Entries))
	}
	return out
}

func lastDuration(t *testing.T, b []byte) uint32 {
	t.Helper()
	tree, err := boxtree.Walk(bytes.NewReader(b), int64(len(b)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	entries := tree.Movie.Tracks[0].Media.Info.Sample.TimeToSample.Entries
	return entries[len(entries)-1].Duration
}

func keys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
