// Package identify decides whether a file is an ISO BMFF container.
// It does not call vdk.
package identify

import (
	"encoding/binary"
	"io"

	"github.com/deepch/mp4-recovery-tools/internal/report"
)

// Kind is the container class seen while sniffing.
type Kind string

const (
	KindProgressive Kind = "progressive"
	KindFragmented  Kind = "fragmented"
	KindUnknown     Kind = "unknown"
)

// Sniff is the result of a successful identification.
type Sniff struct {
	Kind Kind
}

const sniffLimit = 1 << 20

var topLevel = map[[4]byte]struct{}{
	{'f', 't', 'y', 'p'}: {},
	{'s', 't', 'y', 'p'}: {},
	{'m', 'o', 'o', 'v'}: {},
	{'m', 'o', 'o', 'f'}: {},
	{'m', 'd', 'a', 't'}: {},
	{'f', 'r', 'e', 'e'}: {},
	{'s', 'k', 'i', 'p'}: {},
	{'w', 'i', 'd', 'e'}: {},
	{'u', 'u', 'i', 'd'}: {},
	{'s', 'i', 'd', 'x'}: {},
	{'m', 'f', 'r', 'a'}: {},
	{'p', 'd', 'i', 'n'}: {},
	{'m', 'e', 't', 'a'}: {},
	{'e', 'm', 's', 'g'}: {},
	{'p', 'r', 'f', 't'}: {},
}

// SniffRead reports whether r looks like MP4. A foreign signature or a
// missing box header returns not_mp4.
func SniffRead(r io.ReaderAt, size int64) (Sniff, error) {
	if r == nil || size < 8 {
		return Sniff{}, report.Errorf(report.ErrNotMP4, "no ISO BMFF box header in the first 1MiB")
	}
	n := size
	if n > sniffLimit {
		n = sniffLimit
	}
	buf := make([]byte, n)
	got, err := r.ReadAt(buf, 0)
	if got < 8 {
		if err != nil && err != io.EOF {
			return Sniff{}, err
		}
		return Sniff{}, report.Errorf(report.ErrNotMP4, "no ISO BMFF box header in the first 1MiB")
	}
	buf = buf[:got]
	if foreign(buf) {
		return Sniff{}, report.Errorf(report.ErrNotMP4, "not an ISO BMFF file")
	}

	var foundKnown bool
	var fragmented bool
	var sawMoov bool
	for off := 0; off+8 <= len(buf); off++ {
		h, ok := peek(buf[off:])
		if !ok {
			continue
		}
		cc := [4]byte{h.four[0], h.four[1], h.four[2], h.four[3]}
		if _, known := topLevel[cc]; known {
			foundKnown = true
		}
		switch string(h.four[:]) {
		case "moof", "styp", "mvex":
			fragmented = true
		case "moov":
			sawMoov = true
		}
	}
	first, firstOK := peek(buf)
	if !foundKnown {
		if !firstOK {
			return Sniff{}, report.Errorf(report.ErrNotMP4, "no ISO BMFF box header in the first 1MiB")
		}
		// A plausible first box of an unknown type is MP4 only when the
		// size chain from the start does not break on that box.
		if !chainHolds(buf) {
			return Sniff{}, report.Errorf(report.ErrNotMP4, "no ISO BMFF box header in the first 1MiB")
		}
	}
	out := Sniff{Kind: KindUnknown}
	switch {
	case fragmented:
		out.Kind = KindFragmented
	case sawMoov || (firstOK && string(first.four[:]) == "mdat"):
		// mdat/ftyp without moov stays unknown unless moov was seen.
		if sawMoov {
			out.Kind = KindProgressive
		}
	}
	if sawMoov && !fragmented {
		out.Kind = KindProgressive
	}
	return out, nil
}

type header struct {
	four   [4]byte
	size   int64
	hdrLen int
}

func peek(b []byte) (header, bool) {
	if len(b) < 8 {
		return header{}, false
	}
	var four [4]byte
	copy(four[:], b[4:8])
	if !printable(four) {
		return header{}, false
	}
	sz := binary.BigEndian.Uint32(b[:4])
	switch sz {
	case 0:
		return header{four: four, size: 0, hdrLen: 8}, true
	case 1:
		if len(b) < 16 {
			return header{}, false
		}
		large := binary.BigEndian.Uint64(b[8:16])
		if large < 16 {
			return header{}, false
		}
		return header{four: four, size: int64(large), hdrLen: 16}, true
	default:
		if sz < 8 {
			return header{}, false
		}
		return header{four: four, size: int64(sz), hdrLen: 8}, true
	}
}

func printable(cc [4]byte) bool {
	for _, c := range cc {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

// chainHolds reports whether the first box ends on EOF or on another header.
func chainHolds(b []byte) bool {
	h, ok := peek(b)
	if !ok || h.size == 0 {
		return false
	}
	if h.size > int64(len(b)) {
		return false
	}
	if h.size == int64(len(b)) {
		return true
	}
	_, ok = peek(b[h.size:])
	return ok
}

func foreign(b []byte) bool {
	if len(b) >= 4 && b[0] == 0x1a && b[1] == 0x45 && b[2] == 0xdf && b[3] == 0xa3 {
		return true
	}
	if len(b) >= 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff {
		return true
	}
	if len(b) >= 4 && b[0] == 0x89 && b[1] == 0x50 && b[2] == 0x4e && b[3] == 0x47 {
		return true
	}
	if len(b) >= 4 {
		s := string(b[:4])
		switch s {
		case "OggS", "RIFF", "FLV\x01", "ID3\x02", "ID3\x03", "ID3\x04":
			return true
		}
		if s[:3] == "FLV" || s[:3] == "ID3" {
			return true
		}
	}
	// MPEG-TS: 0x47 every 188 bytes in the first four packets.
	if len(b) >= 188*3+1 && b[0] == 0x47 && b[188] == 0x47 && b[376] == 0x47 && b[564] == 0x47 {
		return true
	}
	return false
}

// ContentOffset is where the first top-level box starts.
// A file that already starts on a known box returns 0.
// Bytes before a later ftyp, moov, moof, or mdat are a prefix.
func ContentOffset(r io.ReaderAt, size int64) int64 {
	if r == nil || size < 8 {
		return 0
	}
	headN := int64(16)
	if headN > size {
		headN = size
	}
	head := make([]byte, headN)
	got, _ := r.ReadAt(head, 0)
	if got >= 8 && knownTop(head[:got]) {
		return 0
	}
	n := size
	if n > sniffLimit {
		n = sniffLimit
	}
	buf := make([]byte, n)
	got, _ = r.ReadAt(buf, 0)
	if got < 8 {
		return 0
	}
	buf = buf[:got]
	for off := 1; off+8 <= len(buf); off++ {
		if boxStart(buf, off, size) {
			return int64(off)
		}
	}
	return 0
}

func knownTop(b []byte) bool {
	h, ok := peek(b)
	if !ok {
		return false
	}
	_, ok = topLevel[h.four]
	return ok
}

func boxStart(buf []byte, off int, fileSize int64) bool {
	h, ok := peek(buf[off:])
	if !ok || h.size < int64(h.hdrLen) {
		return false
	}
	switch string(h.four[:]) {
	case "ftyp", "styp", "moov", "moof", "mdat":
	default:
		return false
	}
	end := int64(off) + h.size
	if end == fileSize {
		return true
	}
	if end > fileSize || end < 0 {
		return false
	}
	if end > int64(len(buf)) {
		return true
	}
	_, ok = peek(buf[end:])
	return ok
}
