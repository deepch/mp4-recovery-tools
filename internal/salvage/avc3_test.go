package salvage

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
)

func TestAVC3RetaggedToAVC1(t *testing.T) {
	seed, err := os.ReadFile(filepath.Join("..", "..", "testdata", "seed", "minimal.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := boxtree.Walk(bytes.NewReader(seed), int64(len(seed)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	stsd := findFour(tree.Moov, "stsd")
	if stsd == nil {
		t.Fatal("stsd")
	}
	off := int(stsd.Offset) + 20
	if string(seed[off:off+4]) != "avc1" {
		t.Fatalf("sample entry %q", seed[off:off+4])
	}
	in := append([]byte{}, seed...)
	in[off+3] = '3'
	tree, err = boxtree.Walk(bytes.NewReader(in), int64(len(in)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	media := Collect(bytes.NewReader(in), int64(len(in)), tree)
	var video *Track
	for i := range media.Tracks {
		if media.Tracks[i].Kind == "video" {
			video = &media.Tracks[i]
		}
	}
	if video == nil {
		t.Fatal("video dropped")
	}
	if video.FourCC != "avc1" {
		t.Fatalf("fourcc %s", video.FourCC)
	}
	if len(video.Samples) != 10 {
		t.Fatalf("samples %d", len(video.Samples))
	}
}
