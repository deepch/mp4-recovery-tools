package salvage

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/vdk/codec/aacparser"
	"github.com/deepch/vdk/codec/h264parser"
	"github.com/deepch/vdk/codec/h265parser"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

func (c *collector) scanElementary() {
	var body []byte
	for _, m := range c.tree.Mdat {
		n := m.Actual - int64(m.HeaderLen)
		if n <= 0 {
			continue
		}
		if n > 32<<20 {
			c.warn(report.WarnTruncatedMdat, "mdat")
			n = 32 << 20
		}
		b, err := readExact(c.r, m.Offset+int64(m.HeaderLen), n)
		if err != nil {
			c.warn(report.WarnTruncatedMdat, "mdat")
			continue
		}
		body = append(body, b...)
	}
	if c.scanAVC(body) == nil {
		c.warn(report.WarnParamSetsMissing, "avc")
	}
	if c.scanAAC(body) == nil {
		c.warn(report.WarnAACConfigMissing, "aac")
	}
}

func (c *collector) scanAVC(body []byte) *Track {
	nals, cut := splitAVC(body)
	if cut {
		c.warn(report.WarnTruncatedMdat, "nal")
	}
	var sps, pps []byte
	var vcl [][]byte
	sawAUD := false
	for _, n := range nals {
		if len(n) == 0 {
			continue
		}
		switch n[0] & 0x1f {
		case 7:
			if sps == nil {
				sps = n
			}
		case 8:
			if pps == nil {
				pps = n
			}
		case 9:
			sawAUD = true
		case 1, 5:
			vcl = append(vcl, n)
		}
	}
	if sps == nil || pps == nil || len(vcl) == 0 {
		return nil
	}
	cd, err := h264parser.NewCodecDataFromSPSAndPPS(sps, pps)
	if err != nil {
		return nil
	}
	if !sawAUD {
		c.warn(report.WarnAccessUnitSplit, "avc")
	}
	tr := Track{Kind: "video", Codec: cd, FourCC: "avc1", Timescale: 0, FrameTicks: 3000}
	for _, n := range vcl {
		var l [4]byte
		binary.BigEndian.PutUint32(l[:], uint32(len(n)))
		data := append(append([]byte{}, l[:]...), n...)
		tr.Samples = append(tr.Samples, Sample{
			Data:     data,
			Keyframe: n[0]&0x1f == 5,
		})
	}
	if !anyKey(tr.Samples) {
		c.warn(report.WarnNoKeyframe, "avc1")
		return nil
	}
	c.out.Tracks = append(c.out.Tracks, tr)
	return &tr
}

func splitAVC(body []byte) ([][]byte, bool) {
	window := body
	if len(window) > 64<<10 {
		window = body[:64<<10]
	}
	if bytes.Contains(window, []byte{0, 0, 1}) {
		var all [][]byte
		const win = 1 << 20
		for off := 0; off < len(body); {
			end := off + win
			if end > len(body) {
				end = len(body)
			}
			chunk := body[off:end]
			nalus, typ := h264parser.SplitNALUs(chunk)
			if typ != h264parser.NALU_ANNEXB {
				break
			}
			if end < len(body) && len(nalus) > 0 {
				nalus = nalus[:len(nalus)-1]
			}
			all = append(all, nalus...)
			if end == len(body) {
				break
			}
			next := end - 4
			if next <= off {
				next = end
			}
			off = next
		}
		if len(all) > 0 {
			return all, false
		}
	}
	for _, ls := range []int{4, 2, 1} {
		nals, ok, cut := lengthNALs(body, ls)
		if ok {
			return nals, cut
		}
	}
	return nil, false
}

func lengthNALs(body []byte, ls int) ([][]byte, bool, bool) {
	var nals [][]byte
	off := 0
	for off+ls <= len(body) && len(nals) < 3 {
		sz := readLen(body[off:], ls)
		off += ls
		if !plausibleNAL(body, off, sz) {
			return nil, false, false
		}
		nals = append(nals, append([]byte{}, body[off:off+sz]...))
		off += sz
	}
	if len(nals) < 3 {
		return nil, false, false
	}
	for off+ls <= len(body) {
		sz := readLen(body[off:], ls)
		if off+ls+sz > len(body) {
			return nals, true, true
		}
		off += ls
		if !plausibleNAL(body, off, sz) {
			break
		}
		nals = append(nals, append([]byte{}, body[off:off+sz]...))
		off += sz
	}
	return nals, true, false
}

func readLen(b []byte, ls int) int {
	switch ls {
	case 4:
		return int(binary.BigEndian.Uint32(b[:4]))
	case 2:
		return int(binary.BigEndian.Uint16(b[:2]))
	default:
		return int(b[0])
	}
}

func plausibleNAL(b []byte, off, sz int) bool {
	if sz < 1 || sz > 2<<20 || off < 0 || off+sz > len(b) {
		return false
	}
	return b[off]&0x80 == 0
}

func (c *collector) scanAAC(body []byte) *Track {
	var frames [][]byte
	var cfg aacparser.MPEG4AudioConfig
	var have bool
	for off := 0; off+7 < len(body); {
		if body[off] != 0xff || body[off+1]&0xf6 != 0xf0 {
			off++
			continue
		}
		conf, hdr, frame, _, err := aacparser.ParseADTSHeader(body[off:])
		if err != nil || frame < hdr || off+frame > len(body) {
			off++
			continue
		}
		if !have {
			cfg = conf
			have = true
		} else if conf.SampleRate != cfg.SampleRate || conf.ChannelConfig != cfg.ChannelConfig || conf.ObjectType != cfg.ObjectType {
			c.warn(report.WarnAACConfigChanged, "adts")
			break
		}
		frames = append(frames, append([]byte{}, body[off+hdr:off+frame]...))
		off += frame
	}
	if !have || len(frames) == 0 {
		return nil
	}
	cd, err := aacparser.NewCodecDataFromMPEG4AudioConfig(cfg)
	if err != nil {
		return nil
	}
	tr := Track{Kind: "audio", Codec: cd, FourCC: "mp4a", Timescale: cfg.SampleRate, FrameTicks: 1024}
	for _, f := range frames {
		tr.Samples = append(tr.Samples, Sample{Data: f})
	}
	c.out.Tracks = append(c.out.Tracks, tr)
	return &tr
}

type runFit int

const (
	runFull runFit = iota
	runPrefix
	runNone
)

func (c *collector) fromFragments() {
	kept := 0
	saw := false
	for _, fr := range c.tree.Frags {
		if fr.Node != nil {
			saw = true
		}
		if fr.Movie == nil || fr.Err != nil || fr.Node == nil {
			continue
		}
		seq := uint32(0)
		if fr.Movie.Header != nil {
			seq = fr.Movie.Header.Seqnum
		}
		mdat := pairMdat(c.tree, fr.Node)
		if mdat == nil || mdatShort(mdat) {
			c.warn(report.WarnFragmentTruncated, fmt.Sprintf("fragment %d cut_offset %d", seq, c.size))
			continue
		}
		end := int64(0)
		got := false
		for i, traf := range fr.Movie.Tracks {
			if i >= len(c.tree.Movie.Tracks) {
				break
			}
			samples, next, fit := c.trafSamples(fr.Node, traf, i, mdat, end)
			if next > end {
				end = next
			}
			if fit != runFull {
				c.warn(report.WarnFragmentTruncated, fmt.Sprintf("fragment %d data_offset", seq))
			}
			if i >= len(c.out.Tracks) || c.out.Tracks[i].Codec == nil || len(samples) == 0 {
				continue
			}
			c.out.Tracks[i].Samples = append(c.out.Tracks[i].Samples, samples...)
			got = true
		}
		if got {
			kept++
		}
	}
	if kept > 0 {
		c.warn(report.WarnFragmentedFlattened, fmt.Sprintf("fragments were gathered into a progressive file, %d", kept))
	}
	if saw {
		c.noteMFRA()
	}
}

// mdatShort is a fragment body that was cut. A complete mdat with a bad
// offset keeps a sample prefix instead.
func mdatShort(m *boxtree.Node) bool {
	if m == nil {
		return true
	}
	return m.Truncated || m.Declared > m.Actual
}

func (c *collector) noteMFRA() {
	var last *boxtree.Node
	for _, n := range c.tree.Root {
		if n == nil {
			continue
		}
		if string(n.FourCC[:]) == "mfra" {
			return
		}
		last = n
	}
	if last == nil || string(last.FourCC[:]) != "mdat" {
		return
	}
	c.warn(report.WarnMFRAAbsent, "mfra was absent and is not required for playback")
}

func pairMdat(tree *boxtree.Tree, moof *boxtree.Node) *boxtree.Node {
	nextMoof := int64(1 << 62)
	for _, m := range tree.Moof {
		if m.Offset > moof.Offset && m.Offset < nextMoof {
			nextMoof = m.Offset
		}
	}
	var best *boxtree.Node
	for _, m := range tree.Mdat {
		if m.Offset > moof.Offset && m.Offset < nextMoof && (best == nil || m.Offset < best.Offset) {
			best = m
		}
	}
	return best
}

func (c *collector) trafSamples(moof *boxtree.Node, traf *mp4io.TrackFrag, index int, mdat *boxtree.Node, prevEnd int64) ([]Sample, int64, runFit) {
	if traf == nil || traf.Run == nil {
		return nil, prevEnd, runNone
	}
	tr := c.tree.Movie.Tracks[index]
	info, _ := c.inspect(tr, nil)
	if info.encrypted || info.unsupported || info.external || info.codec == nil {
		return nil, prevEnd, runFull
	}
	var best []Sample
	bestEnd := prevEnd
	for _, base := range runBases(moof, traf, index, prevEnd) {
		samples, end, full := c.takeRun(traf, info, mdat, base)
		if full {
			return samples, end, runFull
		}
		if len(samples) > len(best) {
			best = samples
			bestEnd = end
		}
	}
	if len(best) == 0 {
		return nil, prevEnd, runNone
	}
	return best, bestEnd, runPrefix
}

func runBases(moof *boxtree.Node, traf *mp4io.TrackFrag, index int, prevEnd int64) []int64 {
	implicit := moof.Offset
	if index > 0 {
		implicit = prevEnd
	}
	if traf.Header != nil && traf.Header.Flags&mp4io.TFHD_BASE_DATA_OFFSET != 0 {
		implicit = int64(traf.Header.BaseDataOffset)
	}
	raw := []int64{implicit}
	if traf.Header != nil && traf.Header.Flags&mp4io.TFHD_BASE_DATA_OFFSET != 0 {
		raw = append(raw, int64(traf.Header.BaseDataOffset))
	}
	raw = append(raw, moof.Offset, moof.Offset+moof.Actual)
	var out []int64
	seen := map[int64]bool{}
	for _, b := range raw {
		if seen[b] {
			continue
		}
		seen[b] = true
		out = append(out, b)
	}
	return out
}

func (c *collector) takeRun(traf *mp4io.TrackFrag, info entryInfo, mdat *boxtree.Node, base int64) ([]Sample, int64, bool) {
	run := traf.Run
	pos := base
	if run.Flags&mp4io.TRUN_DATA_OFFSET != 0 {
		pos = base + int64(int32(run.DataOffset))
	}
	var out []Sample
	var clock int64
	for _, e := range run.Entries {
		sz := e.Size
		dur := e.Duration
		if traf.Header != nil {
			if sz == 0 {
				sz = traf.Header.DefaultSize
			}
			if dur == 0 {
				dur = traf.Header.DefaultDuration
			}
		}
		if sz == 0 || !inside(c.tree, pos, int64(sz), c.size) || !inNode(mdat, pos, int64(sz)) {
			return out, pos, false
		}
		buf := make([]byte, sz)
		n, err := c.r.ReadAt(buf, pos)
		if err != nil || n != len(buf) {
			return out, pos, false
		}
		buf = normalize(buf, info.kind, info.fourcc)
		s := Sample{Data: buf, Timescale: info.timescale}
		if info.kind == "video" {
			s.Keyframe = keyframeNAL(buf, info.fourcc)
		}
		if dur > 0 && info.timescale > 0 {
			s.TimeKnown = true
			s.Ticks = int64(dur)
			s.Duration = ticksToDur(s.Ticks, int64(info.timescale))
			s.DecodeTime = ticksToDur(clock, int64(info.timescale))
			clock += s.Ticks
		}
		out = append(out, s)
		pos += int64(sz)
	}
	return out, pos, true
}

func inNode(n *boxtree.Node, start, size int64) bool {
	if n == nil || size < 0 {
		return false
	}
	p0 := n.Offset + int64(n.HeaderLen)
	p1 := n.Offset + n.Actual
	return start >= p0 && start+size <= p1
}

// silence unused import if a build tag drops a path
var _ = io.EOF
var _ = h265parser.NALU_RAW
