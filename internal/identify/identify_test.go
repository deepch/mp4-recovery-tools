package identify

import (
	"bytes"
	"errors"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/report"
)

func TestJPEGRejected(t *testing.T) {
	data := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0, 0, 0, 0, 0, 0}
	_, err := SniffRead(bytes.NewReader(data), int64(len(data)))
	var ce *report.CodeError
	if !errors.As(err, &ce) || ce.Code != report.ErrNotMP4 {
		t.Fatalf("got %v", err)
	}
}

func TestForeignSignatures(t *testing.T) {
	cases := [][]byte{
		{0x1a, 0x45, 0xdf, 0xa3, 0, 0, 0, 0},
		{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a},
		[]byte("OggSxxxx"),
		[]byte("RIFF...."),
		[]byte("FLV\x01...."),
		[]byte("ID3\x03...."),
		[]byte("hello!!!"),
	}
	for _, c := range cases {
		_, err := SniffRead(bytes.NewReader(c), int64(len(c)))
		var ce *report.CodeError
		if !errors.As(err, &ce) || ce.Code != report.ErrNotMP4 {
			t.Fatalf("%q: %v", c, err)
		}
	}
}

func TestShortFile(t *testing.T) {
	data := []byte{0, 0, 0, 1, 'f'}
	_, err := SniffRead(bytes.NewReader(data), int64(len(data)))
	var ce *report.CodeError
	if !errors.As(err, &ce) || ce.Code != report.ErrNotMP4 {
		t.Fatalf("got %v", err)
	}
}

func TestContentOffsetSkipsPrefix(t *testing.T) {
	body := makeBox("ftyp", []byte("isom"))
	if ContentOffset(bytes.NewReader(body), int64(len(body))) != 0 {
		t.Fatal("a file that starts on ftyp has no prefix")
	}
	pref := append(bytes.Repeat([]byte{0xAA}, 512), body...)
	if got := ContentOffset(bytes.NewReader(pref), int64(len(pref))); got != 512 {
		t.Fatalf("prefix %d", got)
	}
}

func TestFtypIsMP4(t *testing.T) {
	data := makeBox("ftyp", []byte("isom"))
	sn, err := SniffRead(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if sn.Kind == "" {
		t.Fatal("empty kind")
	}
}

func makeBox(typ string, payload []byte) []byte {
	b := make([]byte, 8+len(payload))
	n := uint32(len(b))
	b[0] = byte(n >> 24)
	b[1] = byte(n >> 16)
	b[2] = byte(n >> 8)
	b[3] = byte(n)
	copy(b[4:], typ)
	copy(b[8:], payload)
	return b
}
