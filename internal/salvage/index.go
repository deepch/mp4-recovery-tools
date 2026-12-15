package salvage

import (
	"encoding/binary"
	"slices"
	"sort"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/vdk/codec/aacparser"
	"github.com/deepch/vdk/codec/h264parser"
)

const (
	payloadReadMax    = 32 << 20
	slideMax          = 64 << 10
	nalLenMax         = 2 << 20
	videoScale        = 90000
	absurdTicks       = videoScale * 60
	defaultVideoTicks = 3000
	aacFrameSamples   = 1024
	minAudioRun       = 2
)

// indexUnit is one access unit or one ADTS frame inside an mdat payload.
type indexUnit struct {
	isVideo bool
	nals    [][]byte
	vcl     byte
	raw     []byte
	cfg     aacparser.MPEG4AudioConfig
	span    int
	keep    bool
}

// indexWalk is one reading of an mdat payload.
type indexWalk struct {
	units    []indexUnit
	covered  int
	hasParam bool
	hasIDR   bool
}

// scanElementary rebuilds samples from mdat payloads when no table yielded any.
func (c *collector) scanElementary() {
	var units []indexUnit
	for _, m := range c.tree.Mdat {
		body := c.mdatPayload(m)
		if len(body) == 0 {
			continue
		}
		units = append(units, chooseWalk(body, slideMax).units...)
	}
	c.finishIndex(units)
}

func (c *collector) mdatPayload(m *boxtree.Node) []byte {
	if m == nil {
		return nil
	}
	n := m.Actual - int64(m.HeaderLen)
	if n <= 0 {
		return nil
	}
	if n > payloadReadMax {
		c.warn(report.WarnTruncatedMdat, "mdat")
		n = payloadReadMax
	}
	b, err := readExact(c.r, m.Offset+int64(m.HeaderLen), n)
	if err != nil {
		c.warn(report.WarnTruncatedMdat, "mdat")
		return nil
	}
	return b
}

func chooseWalk(body []byte, slide int) indexWalk {
	lengthWalk := walkPayload(body, false, slide)
	annexWalk := walkPayload(body, true, slide)
	if !annexEligible(body, lengthWalk, annexWalk) {
		return lengthWalk
	}
	lengthBoth := lengthWalk.hasParam && lengthWalk.hasIDR
	annexBoth := annexWalk.hasParam && annexWalk.hasIDR
	switch {
	case lengthBoth && annexBoth:
		if startsWithStartCode(body) {
			return annexWalk
		}
		return lengthWalk
	case annexBoth:
		return annexWalk
	case lengthBoth:
		return lengthWalk
	case annexWalk.covered > lengthWalk.covered:
		return annexWalk
	default:
		return lengthWalk
	}
}

// annexEligible is true when the payload is start-code delimited.
// A start code inside a length-prefixed NAL does not switch the reading
// once length prefixes already account for bytes.
func annexEligible(body []byte, lengthWalk, annexWalk indexWalk) bool {
	if len(annexWalk.units) == 0 {
		return false
	}
	if startsWithStartCode(body) {
		return true
	}
	return lengthWalk.covered == 0
}

func startsWithStartCode(body []byte) bool {
	return startCode(body, 0) > 0
}

func walkPayload(body []byte, annex bool, slide int) indexWalk {
	var w indexWalk
	off := 0
	for off < len(body) {
		if end, nals, ok := parseAccessUnit(body, off, annex, true); ok {
			u := indexUnit{isVideo: true, nals: nals, vcl: nals[len(nals)-1][0] & 0x1f, span: end - off}
			noteVideo(&w, nals)
			w.units = append(w.units, u)
			w.covered += u.span
			off = end
			continue
		}
		if end, raw, cfg, ok := adtsFrame(body, off); ok {
			u := indexUnit{raw: raw, cfg: cfg, span: end - off}
			w.units = append(w.units, u)
			w.covered += u.span
			off = end
			continue
		}
		next, ok := nextSample(body, off, annex, slide)
		if !ok {
			break
		}
		off = next
	}
	return w
}

func noteVideo(w *indexWalk, nals [][]byte) {
	for _, nal := range nals {
		if len(nal) == 0 {
			continue
		}
		switch nal[0] & 0x1f {
		case 7:
			if _, err := h264parser.ParseSPS(nal); err == nil {
				w.hasParam = true
			}
		case 8:
			w.hasParam = true
		case 5:
			w.hasIDR = true
		}
	}
}

func nextSample(body []byte, off int, annex bool, slide int) (int, bool) {
	if slide < 1 {
		slide = slideMax
	}
	limit := off + 1 + slide
	if limit > len(body) {
		limit = len(body)
	}
	for i := off + 1; i < limit; i++ {
		if _, _, ok := parseAccessUnit(body, i, annex, true); ok {
			return i, true
		}
		if _, _, _, ok := adtsFrame(body, i); ok {
			return i, true
		}
	}
	return 0, false
}

func parseAccessUnit(body []byte, off int, annex, splitADTS bool) (int, [][]byte, bool) {
	var nals [][]byte
	pos := off
	for pos < len(body) {
		nal, next, ok := parseNAL(body, pos, annex, splitADTS)
		if !ok {
			break
		}
		nals = append(nals, nal)
		pos = next
		if nal[0]&0x1f == 1 || nal[0]&0x1f == 5 {
			return pos, nals, true
		}
	}
	return 0, nil, false
}

func parseNAL(body []byte, off int, annex, splitADTS bool) ([]byte, int, bool) {
	if annex {
		sc := startCode(body, off)
		if sc == 0 {
			return nil, 0, false
		}
		start := off + sc
		end := annexEnd(body, start, splitADTS)
		if end <= start || end > len(body) {
			return nil, 0, false
		}
		nal := body[start:end]
		if !nalAllowed(nal) {
			return nil, 0, false
		}
		return slices.Clone(nal), end, true
	}
	n, ok := lengthOf(body, off)
	if !ok {
		return nil, 0, false
	}
	start := off + 4
	nal := body[start : start+n]
	if !nalAllowed(nal) {
		return nil, 0, false
	}
	return slices.Clone(nal), start + n, true
}

func annexEnd(body []byte, start int, splitADTS bool) int {
	for i := start + 1; i < len(body); i++ {
		if startCode(body, i) > 0 {
			return i
		}
		if splitADTS && adtsBoundsNAL(body, i) {
			return i
		}
	}
	return len(body)
}

func startCode(body []byte, i int) int {
	if i < 0 || i+3 > len(body) {
		return 0
	}
	if i+4 <= len(body) && body[i] == 0 && body[i+1] == 0 && body[i+2] == 0 && body[i+3] == 1 {
		return 4
	}
	if body[i] == 0 && body[i+1] == 0 && body[i+2] == 1 {
		return 3
	}
	return 0
}

func lengthOf(body []byte, off int) (int, bool) {
	if off < 0 || off+4 > len(body) {
		return 0, false
	}
	n := int64(binary.BigEndian.Uint32(body[off:]))
	if n < 1 || n > nalLenMax {
		return 0, false
	}
	if int64(off)+4+n > int64(len(body)) {
		return 0, false
	}
	return int(n), true
}

func nalAllowed(nal []byte) bool {
	if len(nal) == 0 || nal[0]&0x80 != 0 {
		return false
	}
	switch nal[0] & 0x1f {
	case 1, 5, 6, 7, 8, 9:
		return true
	default:
		return false
	}
}

func looksLikeADTS(body []byte, off int) bool {
	return off >= 0 && off+7 <= len(body) && body[off] == 0xff && body[off+1]&0xf6 == 0xf0
}

// adtsFrame is one AAC frame. The bytes after it may be another frame, a video
// sample, the end of the payload, or a gap the walk slides across.
func adtsFrame(body []byte, off int) (int, []byte, aacparser.MPEG4AudioConfig, bool) {
	cfg, hdr, frame, ok := adtsHeader(body, off)
	if !ok {
		return 0, nil, aacparser.MPEG4AudioConfig{}, false
	}
	return off + frame, slices.Clone(body[off+hdr : off+frame]), cfg, true
}

// adtsBoundsNAL reports a real frame that ends on another frame, a start code, or the payload end.
// A header whose length runs into the following NAL does not end the NAL.
func adtsBoundsNAL(body []byte, off int) bool {
	_, _, frame, ok := adtsHeader(body, off)
	if !ok {
		return false
	}
	next := off + frame
	if next == len(body) || startCode(body, next) > 0 {
		return true
	}
	_, _, _, ok = adtsHeader(body, next)
	return ok
}

func adtsHeader(body []byte, off int) (aacparser.MPEG4AudioConfig, int, int, bool) {
	if !looksLikeADTS(body, off) {
		return aacparser.MPEG4AudioConfig{}, 0, 0, false
	}
	cfg, hdr, frame, _, err := aacparser.ParseADTSHeader(body[off:])
	if err != nil || cfg.SampleRateIndex > 11 || cfg.SampleRate <= 0 || cfg.ChannelConfig == 0 {
		return aacparser.MPEG4AudioConfig{}, 0, 0, false
	}
	if frame <= hdr || off+frame > len(body) {
		return aacparser.MPEG4AudioConfig{}, 0, 0, false
	}
	return cfg, hdr, frame, true
}

func (c *collector) finishIndex(units []indexUnit) {
	run := audioRun(c, units)
	sawVCL := false
	var firstSPS, spsBefore, firstPPS, ppsBefore []byte
	sawIDR := false
	var videos []indexUnit
	for i := range units {
		u := &units[i]
		if !u.isVideo {
			continue
		}
		sawVCL = true
		videos = append(videos, *u)
		for _, nal := range u.nals {
			if len(nal) == 0 {
				continue
			}
			switch nal[0] & 0x1f {
			case 7:
				if _, err := h264parser.ParseSPS(nal); err != nil {
					continue
				}
				if firstSPS == nil {
					firstSPS = nal
				}
				if !sawIDR {
					spsBefore = nal
				}
			case 8:
				if firstPPS == nil {
					firstPPS = nal
				}
				if !sawIDR {
					ppsBefore = nal
				}
			case 5:
				sawIDR = true
			}
		}
	}
	sps := spsBefore
	if sps == nil {
		sps = firstSPS
	}
	pps := ppsBefore
	if pps == nil {
		pps = firstPPS
	}
	var video *Track
	if len(videos) > 0 && sps != nil && pps != nil {
		if cd, err := h264parser.NewCodecDataFromSPSAndPPS(sps, pps); err == nil {
			built, filled := c.videoTrack(videos, run, units, sps, cd)
			if filled && built != nil {
				c.warn(report.WarnDurationEstimated, "")
			}
			video = built
		}
	}
	// Pictures with no parameter set in the media are not a video track,
	// and the audio in that same payload is not written either.
	if sawVCL && video == nil {
		c.warn(report.WarnParamSetsMissing, "avc")
		if len(run) < minAudioRun {
			c.warn(report.WarnAACConfigMissing, "aac")
		}
		return
	}
	if video != nil {
		c.out.Tracks = append(c.out.Tracks, *video)
	} else {
		c.warn(report.WarnParamSetsMissing, "avc")
	}
	if tr, ok := audioTrack(run); ok {
		c.out.Tracks = append(c.out.Tracks, tr)
	} else {
		c.warn(report.WarnAACConfigMissing, "aac")
	}
	if c.playable() {
		c.out.Refusal = ""
	}
}

func audioRun(c *collector, units []indexUnit) []indexUnit {
	var run []indexUnit
	var cfg aacparser.MPEG4AudioConfig
	have := false
	for i := range units {
		u := &units[i]
		if u.isVideo {
			continue
		}
		if !have {
			cfg = u.cfg
			have = true
			u.keep = true
			run = append(run, *u)
			continue
		}
		same := u.cfg.ObjectType == cfg.ObjectType && u.cfg.SampleRate == cfg.SampleRate && u.cfg.ChannelConfig == cfg.ChannelConfig
		if !same {
			c.warn(report.WarnAACConfigChanged, "adts")
			break
		}
		u.keep = true
		run = append(run, *u)
	}
	if len(run) < minAudioRun {
		for i := range units {
			units[i].keep = false
		}
		return nil
	}
	return run
}

func (c *collector) videoTrack(videos, run []indexUnit, units []indexUnit, sps []byte, cd h264parser.CodecData) (*Track, bool) {
	ticks, filled := videoDurations(units, run, sps)
	if len(ticks) != len(videos) {
		return nil, false
	}
	tr := Track{
		Kind:       "video",
		Codec:      cd,
		FourCC:     "avc1",
		Timescale:  videoScale,
		FrameTicks: defaultVideoTicks,
	}
	for i, u := range videos {
		tr.Samples = append(tr.Samples, Sample{
			Data:      avccSample(u.nals),
			Keyframe:  u.vcl == 5,
			TimeKnown: true,
			Ticks:     ticks[i],
			Timescale: videoScale,
		})
	}
	return &tr, filled
}

func audioTrack(run []indexUnit) (Track, bool) {
	if len(run) < minAudioRun {
		return Track{}, false
	}
	cfg := run[0].cfg
	cd, err := aacparser.NewCodecDataFromMPEG4AudioConfig(cfg)
	if err != nil {
		return Track{}, false
	}
	tr := Track{
		Kind:       "audio",
		Codec:      cd,
		FourCC:     "mp4a",
		Timescale:  cfg.SampleRate,
		FrameTicks: aacFrameSamples,
	}
	for _, u := range run {
		tr.Samples = append(tr.Samples, Sample{
			Data:      u.raw,
			TimeKnown: true,
			Ticks:     aacFrameSamples,
			Timescale: int32(cfg.SampleRate),
		})
	}
	return tr, true
}

func videoDurations(units, run []indexUnit, sps []byte) ([]int64, bool) {
	if len(run) < minAudioRun {
		n := 0
		for _, u := range units {
			if u.isVideo {
				n++
			}
		}
		ticks := make([]int64, n)
		step := spsTicks(sps)
		for i := range ticks {
			ticks[i] = step
		}
		return ticks, true
	}
	rate := run[0].cfg.SampleRate
	var ticks []int64
	pending := 0
	open := false
	for _, u := range units {
		if u.isVideo {
			if open {
				ticks = append(ticks, audioToVideo(pending, rate))
			}
			open = true
			pending = 0
			continue
		}
		if open && u.keep {
			pending++
		}
	}
	if open {
		ticks = append(ticks, 0)
	}
	return fillDurations(ticks, spsTicks(sps))
}

func audioToVideo(frames, rate int) int64 {
	if frames <= 0 || rate <= 0 {
		return 0
	}
	ticks := int64(frames) * aacFrameSamples * videoScale / int64(rate)
	if ticks < 1 {
		return 1
	}
	return ticks
}

func fillDurations(ticks []int64, fallback int64) ([]int64, bool) {
	filled := false
	var positive []int64
	for i, t := range ticks {
		if t <= 0 || t > absurdTicks {
			ticks[i] = 0
			filled = true
			continue
		}
		positive = append(positive, t)
	}
	med := medianPositive(positive)
	if med <= 0 {
		med = fallback
	}
	for i, t := range ticks {
		if t == 0 {
			ticks[i] = med
			filled = true
		}
	}
	return ticks, filled
}

func medianPositive(v []int64) int64 {
	if len(v) == 0 {
		return 0
	}
	sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	return v[len(v)/2]
}

func spsTicks(sps []byte) int64 {
	info, err := h264parser.ParseSPS(sps)
	if err != nil || info.FPS <= 1 {
		return defaultVideoTicks
	}
	ticks := videoScale / int64(info.FPS)
	if ticks < 1 {
		return defaultVideoTicks
	}
	return ticks
}

func avccSample(nals [][]byte) []byte {
	var out []byte
	for _, nal := range nals {
		var l [4]byte
		binary.BigEndian.PutUint32(l[:], uint32(len(nal)))
		out = append(out, l[:]...)
		out = append(out, nal...)
	}
	return out
}
