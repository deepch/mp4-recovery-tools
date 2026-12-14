package boxtree

import (
	"encoding/binary"
	"io"

	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

// clampMoof rewrites a trun sample_count that claims more entries than the
// box can hold, so Unmarshal does not read past the box.
func clampMoof(b []byte) bool {
	if len(b) < 8 {
		return false
	}
	return clampChildren(b, 8, len(b))
}

func clampChildren(b []byte, start, end int) bool {
	hit := false
	pos := start
	for pos+8 <= end {
		sz := int(binary.BigEndian.Uint32(b[pos:]))
		if sz < 8 || pos+sz > end {
			return hit
		}
		switch string(b[pos+4 : pos+8]) {
		case "trun":
			if clampTrun(b[pos : pos+sz]) {
				hit = true
			}
		case "traf", "moof":
			if clampChildren(b, pos+8, pos+sz) {
				hit = true
			}
		}
		pos += sz
	}
	return hit
}

func clampTrun(b []byte) bool {
	if len(b) < 16 {
		return false
	}
	flags := uint32(b[9])<<16 | uint32(b[10])<<8 | uint32(b[11])
	count := binary.BigEndian.Uint32(b[12:16])
	n := 16
	var first uint32
	if flags&0x1 != 0 {
		n += 4
	}
	if flags&0x4 != 0 {
		if n+4 > len(b) {
			return false
		}
		first = binary.BigEndian.Uint32(b[n : n+4])
		n += 4
	}
	if n > len(b) {
		return false
	}
	fit := 0
	pos := n
	for i := 0; i < int(count); i++ {
		f := flags
		if i == 0 {
			// The first entry's fields follow FirstSampleFlags, matching Unmarshal.
			f = first
		}
		need := 0
		if f&0x100 != 0 {
			need += 4
		}
		if f&0x200 != 0 {
			need += 4
		}
		if f&0x400 != 0 {
			need += 4
		}
		if f&0x800 != 0 {
			need += 4
		}
		if need == 0 {
			fit++
			continue
		}
		if pos+need > len(b) {
			break
		}
		pos += need
		fit++
	}
	if uint32(fit) == count {
		return false
	}
	binary.BigEndian.PutUint32(b[12:16], uint32(fit))
	return true
}

func unmarshalMoof(b []byte, offset int) (mf *mp4io.MovieFrag, err error) {
	defer func() {
		if recover() != nil {
			mf = nil
			err = report.Errorf(report.WarnFragmentTruncated, "sample_count")
		}
	}()
	mf = &mp4io.MovieFrag{}
	_, err = mf.Unmarshal(b, offset)
	return mf, err
}

func moofSeq(r io.ReaderAt, n *Node) uint32 {
	if n == nil || n.Actual < 16 {
		return 0
	}
	nread := n.Actual
	if nread > 4096 {
		nread = 4096
	}
	b, err := readSpan(r, n.Offset, nread)
	if err != nil {
		return 0
	}
	return mfhdSeq(b)
}

func mfhdSeq(b []byte) uint32 {
	pos := 0
	if len(b) >= 8 && string(b[4:8]) == "moof" {
		pos = 8
	}
	for pos+16 <= len(b) {
		sz := int(binary.BigEndian.Uint32(b[pos:]))
		if sz < 8 {
			return 0
		}
		if string(b[pos+4:pos+8]) == "mfhd" {
			return binary.BigEndian.Uint32(b[pos+12:])
		}
		if pos+sz > len(b) {
			return 0
		}
		pos += sz
	}
	return 0
}
