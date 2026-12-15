package salvage

import (
	"bytes"
	"encoding/binary"

	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/codec/h264parser"
	"github.com/deepch/vdk/codec/h265parser"
)

const (
	// fewChainMax is the most table pictures that can still be an accident.
	// More than this, and the table is the video track.
	fewChainMax = 3
	// sampleChainMax is the largest sample whose length prefixes are checked.
	sampleChainMax = 8 << 20
)

// sampleChains reports whether every length prefix in the sample chains,
// and whether one of those NAL units is an IDR.
func (c *collector) sampleChains(off int64, size uint32, fourcc string) (bool, bool) {
	if c.tree == nil || size < 5 || off < 0 || int64(size) > sampleChainMax {
		return false, false
	}
	end := off + int64(size)
	if end < off || end > c.size {
		return false, false
	}
	if !inside(c.tree, off, int64(size), c.size) {
		return false, false
	}
	buf, err := readExact(c.r, off, int64(size))
	if err != nil {
		return false, false
	}
	return chainBytes(buf, fourcc)
}

// chainBytes is true when each 4-byte length fits in what remains, the
// forbidden bit is clear, the NAL type is one this repair accepts, and the
// lengths plus their headers add up to the sample size.
func chainBytes(sample []byte, fourcc string) (bool, bool) {
	if len(sample) < 5 {
		return false, false
	}
	hevc := fourcc == "hvc1" || fourcc == "hev1"
	pos := 0
	idr := false
	for pos < len(sample) {
		if pos+4 > len(sample) {
			return false, false
		}
		n := int(binary.BigEndian.Uint32(sample[pos : pos+4]))
		if n < 1 || n > nalLenMax || pos+4+n > len(sample) {
			return false, false
		}
		nal := sample[pos+4 : pos+4+n]
		if len(nal) == 0 || nal[0]&0x80 != 0 || !nalTypeOK(nal, hevc) {
			return false, false
		}
		if nalIsIDR(nal, hevc) {
			idr = true
		}
		pos += 4 + n
	}
	return true, idr
}

func nalTypeOK(nal []byte, hevc bool) bool {
	if hevc {
		return hevcTypeOK(nal)
	}
	return nalAllowed(nal)
}

// hevcTypeOK accepts VCL NAL units plus the parameter sets and SEI this
// repair already keeps. A prefix SEI (type 39) is part of a normal sample.
func hevcTypeOK(nal []byte) bool {
	if len(nal) == 0 || nal[0]&0x80 != 0 {
		return false
	}
	t := (nal[0] >> 1) & 0x3f
	if t <= 31 {
		return true
	}
	switch t {
	case 32, 33, 34, 35, 39, 40:
		return true
	default:
		return false
	}
}

func nalIsIDR(nal []byte, hevc bool) bool {
	if len(nal) == 0 {
		return false
	}
	if hevc {
		t := (nal[0] >> 1) & 0x3f
		return t >= 16 && t <= 21
	}
	return nal[0]&0x1f == 5
}

// preferParameters keeps a parameter set that already parses.
// A set that also appears as a NAL in a sample that chains wins.
// When no chaining sample carries one, the set from avcC or hvcC stays.
func preferParameters(codec av.CodecData, samples []Sample, fourcc string) av.CodecData {
	if codec == nil || len(samples) == 0 {
		return codec
	}
	switch fourcc {
	case "avc1", "avc3":
		return preferAVC(codec, samples)
	case "hvc1", "hev1":
		return preferHEVC(codec, samples)
	default:
		return codec
	}
}

func preferAVC(codec av.CodecData, samples []Sample) av.CodecData {
	saved, ok := codec.(h264parser.CodecData)
	if !ok {
		return codec
	}
	sps, pps := inbandAVC(samples)
	if sps == nil {
		return codec
	}
	if pps == nil {
		pps = saved.PPS()
	}
	if bytes.Equal(sps, saved.SPS()) && bytes.Equal(pps, saved.PPS()) {
		return codec
	}
	if len(sps) < 4 || len(pps) < 1 || bytes.Equal(pps, []byte{0}) {
		return codec
	}
	cd, err := h264parser.NewCodecDataFromSPSAndPPS(sps, pps)
	if err != nil {
		return codec
	}
	return cd
}

func preferHEVC(codec av.CodecData, samples []Sample) av.CodecData {
	saved, ok := codec.(h265parser.CodecData)
	if !ok {
		return codec
	}
	vps, sps, pps := inbandHEVC(samples)
	if sps == nil {
		return codec
	}
	savedVPS := hevcSet(saved.RecordInfo.VPS)
	savedSPS := hevcSet(saved.RecordInfo.SPS)
	savedPPS := hevcSet(saved.RecordInfo.PPS)
	if bytes.Equal(sps, savedSPS) {
		return codec
	}
	if vps == nil {
		vps = savedVPS
	}
	if pps == nil {
		pps = savedPPS
	}
	if len(vps) < 2 || len(sps) < 6 || len(pps) < 1 {
		return codec
	}
	cd, err := h265parser.NewCodecDataFromVPSAndSPSAndPPS(vps, sps, pps)
	if err != nil {
		return codec
	}
	return cd
}

func inbandAVC(samples []Sample) (sps, pps []byte) {
	for _, s := range samples {
		for _, n := range nalUnits(s.Data) {
			if len(n) == 0 {
				continue
			}
			switch n[0] & 0x1f {
			case 7:
				if sps == nil {
					if _, err := h264parser.ParseSPS(n); err == nil {
						sps = append([]byte{}, n...)
					}
				}
			case 8:
				if pps == nil {
					pps = append([]byte{}, n...)
				}
			}
		}
	}
	return sps, pps
}

func inbandHEVC(samples []Sample) (vps, sps, pps []byte) {
	for _, s := range samples {
		for _, n := range nalUnits(s.Data) {
			if len(n) < 2 {
				continue
			}
			switch (n[0] >> 1) & 0x3f {
			case 32:
				if vps == nil {
					vps = append([]byte{}, n...)
				}
			case 33:
				if sps == nil {
					if _, err := h265parser.ParseSPS(n); err == nil {
						sps = append([]byte{}, n...)
					}
				}
			case 34:
				if pps == nil {
					pps = append([]byte{}, n...)
				}
			}
		}
	}
	return vps, sps, pps
}

func hevcSet(sets [][]byte) []byte {
	if len(sets) == 0 || len(sets[0]) == 0 {
		return nil
	}
	return sets[0]
}

// recoverVideo rebuilds AVC from the media when the table kept no real video.
// Audio tracks that still belong to their own table stay.
func (c *collector) recoverVideo() {
	if c.videoCodec == nil || c.tree == nil {
		return
	}
	switch c.videoFour {
	case "avc1", "avc3":
	default:
		return
	}
	kept := keptVideo(c.out.Tracks)
	if len(kept) > fewChainMax {
		return
	}
	scanned, filled := c.videoFromIndex()
	if scanned == nil || len(scanned.Samples) == 0 {
		return
	}
	if !accidentalVideo(kept, scanned.Samples) {
		return
	}
	if filled {
		c.warn(report.WarnDurationEstimated, "")
	}
	c.replaceVideo(*scanned)
}

func (c *collector) videoFromIndex() (*Track, bool) {
	var units []indexUnit
	for _, m := range c.tree.Mdat {
		body := c.mdatPayload(m)
		if len(body) == 0 {
			continue
		}
		// avcC is already known, so a later picture is still worth the walk.
		// The blind scan stops after 64 KiB of noise. This one does not.
		units = append(units, chooseWalk(body, len(body)).units...)
	}
	videos := unitsFromIDR(videoUnits(units))
	if len(videos) == 0 {
		return nil, false
	}
	cd, ok := c.codecForScan(videos)
	if !ok {
		return nil, false
	}
	return c.videoTrack(videos, nil, videos, cd.SPS(), cd)
}

func videoUnits(units []indexUnit) []indexUnit {
	var out []indexUnit
	for _, u := range units {
		if u.isVideo && len(u.nals) > 0 {
			out = append(out, u)
		}
	}
	return out
}

func unitsFromIDR(videos []indexUnit) []indexUnit {
	for i, u := range videos {
		if unitIDR(u) {
			return videos[i:]
		}
	}
	return nil
}

func unitIDR(u indexUnit) bool {
	if u.vcl == 5 {
		return true
	}
	for _, nal := range u.nals {
		if len(nal) > 0 && nal[0]&0x1f == 5 {
			return true
		}
	}
	return false
}

// codecForScan uses an in-band set that parses when a chaining picture
// carries one. Otherwise it uses avcC, which is already in the file.
func (c *collector) codecForScan(videos []indexUnit) (h264parser.CodecData, bool) {
	var pictureNals [][]byte
	for _, u := range videos {
		pictureNals = append(pictureNals, u.nals...)
	}
	sps, pps := nalsAVC(pictureNals)
	saved, haveSaved := c.videoCodec.(h264parser.CodecData)
	if haveSaved {
		if _, err := h264parser.ParseSPS(saved.SPS()); err != nil {
			haveSaved = false
		}
	}
	if sps == nil && pps == nil && haveSaved {
		return saved, true
	}
	if sps == nil && haveSaved {
		sps = append([]byte{}, saved.SPS()...)
	}
	if pps == nil && haveSaved {
		pps = append([]byte{}, saved.PPS()...)
	}
	if len(sps) < 4 || len(pps) < 1 || bytes.Equal(sps, []byte{0}) || bytes.Equal(pps, []byte{0}) {
		return h264parser.CodecData{}, false
	}
	if haveSaved && bytes.Equal(sps, saved.SPS()) && bytes.Equal(pps, saved.PPS()) {
		return saved, true
	}
	cd, err := h264parser.NewCodecDataFromSPSAndPPS(sps, pps)
	if err != nil {
		if haveSaved {
			return saved, true
		}
		return h264parser.CodecData{}, false
	}
	return cd, true
}

func nalsAVC(nals [][]byte) (sps, pps []byte) {
	for _, nal := range nals {
		if len(nal) == 0 {
			continue
		}
		switch nal[0] & 0x1f {
		case 7:
			if sps == nil {
				if _, err := h264parser.ParseSPS(nal); err == nil {
					sps = append([]byte{}, nal...)
				}
			}
		case 8:
			if pps == nil {
				pps = append([]byte{}, nal...)
			}
		}
	}
	return sps, pps
}

func keptVideo(tracks []Track) []Sample {
	for _, tr := range tracks {
		if tr.Kind == "video" {
			return tr.Samples
		}
	}
	return nil
}

// accidentalVideo is true when the table contributed no picture, or only a
// few chains that the media scan does not contain, while the scan itself
// found more pictures. A kept picture that the scan also found stays.
func accidentalVideo(kept, scanned []Sample) bool {
	if len(scanned) == 0 {
		return false
	}
	if len(kept) == 0 {
		return true
	}
	if len(kept) > fewChainMax || len(scanned) <= len(kept) {
		return false
	}
	for _, k := range kept {
		if sampleListed(scanned, k.Data) {
			return false
		}
	}
	return true
}

func sampleListed(samples []Sample, data []byte) bool {
	for _, s := range samples {
		if bytes.Equal(s.Data, data) {
			return true
		}
	}
	return false
}

func (c *collector) replaceVideo(tr Track) {
	c.out.Refusal = ""
	for i := range c.out.Tracks {
		if c.out.Tracks[i].Kind == "video" {
			c.out.Tracks[i] = tr
			return
		}
	}
	c.out.Tracks = append([]Track{tr}, c.out.Tracks...)
}
