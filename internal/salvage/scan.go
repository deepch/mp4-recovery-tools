package salvage

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/vdk/codec/aacparser"
	"github.com/deepch/vdk/codec/h264parser"
	"github.com/deepch/vdk/codec/h265parser"
	"github.com/deepch/vdk/format/mp4"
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

func (c *collector) fromFragments() {
	kept := 0
	saw := false
	for _, fr := range c.tree.Frags {
		if fr.Node != nil {
			saw = true
		}
		if !moofUsable(fr.Node) {
			continue
		}
		seq := fragSeq(fr)
		mdat := pairMdat(c.tree, fr.Node)
		if mdat == nil || mdatShort(mdat) {
			c.warn(report.WarnFragmentTruncated, fmt.Sprintf("fragment %d cut_offset %d", seq, c.size))
			continue
		}
		raw, err := readExact(c.r, fr.Node.Offset, fr.Node.Actual)
		if err != nil {
			c.warn(report.WarnFragmentTruncated, fmt.Sprintf("fragment %d cut_offset %d", seq, c.size))
			continue
		}
		got := false
		for i, run := range c.fragRuns(raw, fr.Node.Offset) {
			if i >= len(c.tree.Movie.Tracks) {
				break
			}
			info, _ := c.inspect(c.tree.Movie.Tracks[i], nil)
			if info.encrypted || info.unsupported || info.external || info.codec == nil {
				continue
			}
			samples, full := c.takeRefs(run, info, mdat)
			if !full {
				c.warn(report.WarnFragmentTruncated, fmt.Sprintf("fragment %d data_offset", seq))
			}
			if i >= len(c.out.Tracks) || c.out.Tracks[i].Codec == nil || len(samples) == 0 {
				continue
			}
			c.out.Tracks[i].Samples = append(c.out.Tracks[i].Samples, samples...)
			if wroteComposition(samples) {
				c.out.Tracks[i].WriteCtts = true
			}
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

// moofUsable is a moof box whose bytes are complete. A cut moof stays
// dropped. A trun that ends inside a complete moof is still read.
func moofUsable(n *boxtree.Node) bool {
	if n == nil || n.Truncated || n.Err != "" || n.Actual != n.Declared || n.Actual <= 8 {
		return false
	}
	return n.Actual <= 32<<20
}

func fragSeq(fr boxtree.Frag) uint32 {
	if fr.Movie != nil && fr.Movie.Header != nil {
		return fr.Movie.Header.Seqnum
	}
	return 0
}

type fragRun struct {
	refs []mp4.SampleRef
	durs []int64
}

// fragRuns reads one moof with SamplesFromFrag, one traf at a time so
// each track can supply its own trex. A traf with no base of its own is
// read at the previous traf's data end, which is the base SamplesFromFrag
// uses for the next traf inside one moof.
func (c *collector) fragRuns(moof []byte, moofOffset int64) []fragRun {
	base := moofOffset
	haveEnd := false
	var runs []fragRun
	for _, raw := range childBoxes(moof, "traf") {
		traf := c.shiftFragBase(isoTraf(raw))
		trex := trexFor(c.tree.Movie, tfhdTrackID(traf))
		offset := moofOffset
		if !tfhdOwnBase(traf) && haveEnd {
			offset = base
		}
		refs, _ := mp4.SamplesFromFrag(sizedBox("moof", traf), offset, trex)
		runs = append(runs, fragRun{refs: refs, durs: durationsFor(traf, trex, refs)})
		if len(refs) == 0 {
			continue
		}
		last := refs[len(refs)-1]
		next := last.Offset + int64(last.Size)
		if next < last.Offset {
			continue
		}
		base = next
		haveEnd = true
	}
	return runs
}

func (c *collector) takeRefs(run fragRun, info entryInfo, mdat *boxtree.Node) ([]Sample, bool) {
	if len(run.refs) == 0 {
		return nil, true
	}
	var out []Sample
	var clock int64
	for i, ref := range run.refs {
		if ref.Size == 0 || ref.Offset < 0 {
			return out, false
		}
		pos := ref.Offset
		sz := int64(ref.Size)
		if !inside(c.tree, pos, sz, c.size) || !inNode(mdat, pos, sz) {
			return out, false
		}
		buf := make([]byte, ref.Size)
		n, err := c.r.ReadAt(buf, pos)
		if err != nil || n != len(buf) {
			return out, false
		}
		buf = normalize(buf, info.kind, info.fourcc)
		s := Sample{Data: buf, Timescale: info.timescale}
		if info.kind == "video" {
			s.Keyframe = keyframeNAL(buf, info.fourcc)
		}
		comp := ref.CTS - ref.DTS
		if comp != 0 {
			s.CttsTicks = comp
			if info.timescale > 0 {
				s.CompositionOff = ticksToDur(comp, int64(info.timescale))
			}
		}
		dur := int64(0)
		if i < len(run.durs) {
			dur = run.durs[i]
		}
		if dur > 0 && info.timescale > 0 {
			s.TimeKnown = true
			s.Ticks = dur
			s.Duration = ticksToDur(s.Ticks, int64(info.timescale))
			s.DecodeTime = ticksToDur(clock, int64(info.timescale))
			clock += s.Ticks
		}
		out = append(out, s)
	}
	return out, true
}

func wroteComposition(samples []Sample) bool {
	for _, s := range samples {
		if s.CttsTicks != 0 {
			return true
		}
	}
	return false
}

func trexFor(movie *mp4io.Movie, trackID uint32) *mp4io.TrackExtend {
	if movie == nil || movie.MovieExtend == nil || trackID == 0 {
		return nil
	}
	for _, tx := range movie.MovieExtend.Tracks {
		if tx != nil && tx.TrackId == trackID {
			return tx
		}
	}
	return nil
}

func childBoxes(b []byte, tag string) [][]byte {
	var out [][]byte
	for _, c := range boxes(b) {
		if boxTag(c) == tag {
			out = append(out, c)
		}
	}
	return out
}

func boxes(b []byte) [][]byte {
	body := boxBody(b)
	var out [][]byte
	for len(body) >= 8 {
		total, header, _, ok := boxHeader(body)
		if !ok || header > len(body) || header > total {
			break
		}
		n := total
		cut := n > len(body)
		if cut {
			n = len(body)
		}
		out = append(out, append([]byte(nil), body[:n]...))
		if cut {
			break
		}
		body = body[n:]
	}
	return out
}

func boxBody(b []byte) []byte {
	total, header, _, ok := boxHeader(b)
	if !ok || header > len(b) || header > total {
		return nil
	}
	if total > len(b) {
		total = len(b)
	}
	return b[header:total]
}

func boxHeader(b []byte) (total, header int, tag string, ok bool) {
	if len(b) < 8 {
		return 0, 0, "", false
	}
	tag = string(b[4:8])
	size := binary.BigEndian.Uint32(b[:4])
	switch size {
	case 0:
		return len(b), 8, tag, true
	case 1:
		if len(b) < 16 {
			return 0, 0, "", false
		}
		raw := binary.BigEndian.Uint64(b[8:16])
		if raw < 16 || raw > uint64(math.MaxInt) {
			return 0, 0, "", false
		}
		return int(raw), 16, tag, true
	default:
		if size < 8 {
			return 0, 0, "", false
		}
		return int(size), 8, tag, true
	}
}

func boxTag(b []byte) string {
	if len(b) < 8 {
		return ""
	}
	return string(b[4:8])
}

func sizedBox(tag string, children ...[]byte) []byte {
	n := 8
	for _, c := range children {
		n += len(c)
	}
	out := make([]byte, n)
	binary.BigEndian.PutUint32(out[:4], uint32(n))
	copy(out[4:8], tag)
	p := 8
	for _, c := range children {
		copy(out[p:], c)
		p += len(c)
	}
	return out
}

// isoTraf inserts a zero track_ID into a track fragment header that was
// stored without that field. SamplesFromFrag reads the field before the
// other defaults. A header that already contains it is left as it is.
func isoTraf(raw []byte) []byte {
	if boxTag(raw) != "traf" {
		return raw
	}
	var kids [][]byte
	changed := false
	for _, child := range boxes(raw) {
		if boxTag(child) == "tfhd" {
			if next, ok := isoTfhd(child); ok {
				child = next
				changed = true
			}
		}
		kids = append(kids, child)
	}
	if !changed {
		return raw
	}
	return sizedBox("traf", kids...)
}

func isoTfhd(box []byte) ([]byte, bool) {
	total, header, tag, ok := boxHeader(box)
	if !ok || tag != "tfhd" || header != 8 || total != len(box) || len(box) < 12 {
		return box, false
	}
	flags := be24(box[9:12])
	short := 12 + tfhdFieldLen(flags)
	if total != short {
		return box, false
	}
	out := make([]byte, short+4)
	copy(out[:12], box[:12])
	copy(out[16:], box[12:])
	binary.BigEndian.PutUint32(out[:4], uint32(len(out)))
	return out, true
}

func tfhdFieldLen(flags uint32) int {
	n := 0
	if flags&mp4io.TFHD_BASE_DATA_OFFSET != 0 {
		n += 8
	}
	if flags&mp4io.TFHD_STSD_ID != 0 {
		n += 4
	}
	if flags&mp4io.TFHD_DEFAULT_DURATION != 0 {
		n += 4
	}
	if flags&mp4io.TFHD_DEFAULT_SIZE != 0 {
		n += 4
	}
	if flags&mp4io.TFHD_DEFAULT_FLAGS != 0 {
		n += 4
	}
	return n
}

func tfhdOwnBase(traf []byte) bool {
	for _, b := range childBoxes(traf, "tfhd") {
		flags, ok := tfhdFlags(b)
		if !ok {
			return false
		}
		if flags&mp4io.TFHD_BASE_DATA_OFFSET != 0 || flags&mp4io.TFHD_DEFAULT_BASE_IS_MOOF != 0 {
			return true
		}
		return false
	}
	return false
}

func tfhdTrackID(traf []byte) uint32 {
	for _, b := range childBoxes(traf, "tfhd") {
		_, header, _, ok := boxHeader(b)
		if !ok || header+8 > len(b) {
			return 0
		}
		return binary.BigEndian.Uint32(b[header+4 : header+8])
	}
	return 0
}

func tfhdFlags(b []byte) (uint32, bool) {
	_, header, tag, ok := boxHeader(b)
	if !ok || tag != "tfhd" || header+4 > len(b) {
		return 0, false
	}
	return be24(b[header+1 : header+4]), true
}

func be24(b []byte) uint32 {
	return uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2])
}

// durationsFor uses the decode-time gap for every sample except the last.
// The last duration is read with the trun flags on every sample, then the
// track fragment header, then trex. A short run repeats the previous gap.
func durationsFor(traf []byte, trex *mp4io.TrackExtend, refs []mp4.SampleRef) []int64 {
	if len(refs) == 0 {
		return nil
	}
	durs := make([]int64, len(refs))
	for i := 0; i+1 < len(refs); i++ {
		d := refs[i+1].DTS - refs[i].DTS
		if d < 0 {
			d = 0
		}
		durs[i] = d
	}
	parsed := runDurations(traf, trex)
	last := len(durs) - 1
	if last < len(parsed) {
		durs[last] = int64(parsed[last])
	} else if last > 0 {
		durs[last] = durs[last-1]
	}
	return durs
}

type fragDefaults struct {
	dur    uint32
	hasDur bool
	empty  bool
}

func runDurations(traf []byte, trex *mp4io.TrackExtend) []uint32 {
	var def fragDefaults
	var out []uint32
	for _, child := range boxes(traf) {
		switch boxTag(child) {
		case "tfhd":
			applyTfhd(child, &def)
		case "trun":
			out = appendTrunDurations(child, def, trex, out)
		}
	}
	return out
}

func applyTfhd(box []byte, d *fragDefaults) {
	_, header, _, ok := boxHeader(box)
	if !ok || header+8 > len(box) {
		return
	}
	flags := be24(box[header+1 : header+4])
	d.empty = flags&mp4io.TFHD_DURATION_IS_EMPTY != 0
	d.hasDur = false
	n := header + 8
	if flags&mp4io.TFHD_BASE_DATA_OFFSET != 0 {
		n += 8
	}
	if flags&mp4io.TFHD_STSD_ID != 0 {
		n += 4
	}
	if flags&mp4io.TFHD_DEFAULT_DURATION == 0 || n+4 > len(box) {
		return
	}
	d.dur = binary.BigEndian.Uint32(box[n:])
	d.hasDur = true
}

func appendTrunDurations(box []byte, d fragDefaults, trex *mp4io.TrackExtend, out []uint32) []uint32 {
	_, header, _, ok := boxHeader(box)
	if !ok || header+8 > len(box) {
		return out
	}
	flags := be24(box[header+1 : header+4])
	count := binary.BigEndian.Uint32(box[header+4 : header+8])
	n := header + 8
	if flags&mp4io.TRUN_DATA_OFFSET != 0 {
		if n+4 > len(box) {
			return out
		}
		n += 4
	}
	if flags&mp4io.TRUN_FIRST_SAMPLE_FLAGS != 0 {
		if n+4 > len(box) {
			return out
		}
		n += 4
	}
	for range count {
		dur, next, ok := oneSampleDuration(box, n, flags, d, trex)
		if !ok {
			return out
		}
		out = append(out, dur)
		n = next
	}
	return out
}

func oneSampleDuration(box []byte, n int, flags uint32, d fragDefaults, trex *mp4io.TrackExtend) (uint32, int, bool) {
	var dur uint32
	if flags&mp4io.TRUN_SAMPLE_DURATION != 0 {
		if n+4 > len(box) {
			return 0, n, false
		}
		dur = binary.BigEndian.Uint32(box[n:])
		n += 4
	} else if d.empty {
		dur = 0
	} else if d.hasDur {
		dur = d.dur
	} else if trex != nil {
		dur = trex.DefaultSampleDuration
	}
	for _, bit := range []uint32{mp4io.TRUN_SAMPLE_SIZE, mp4io.TRUN_SAMPLE_FLAGS, mp4io.TRUN_SAMPLE_CTS} {
		if flags&bit == 0 {
			continue
		}
		if n+4 > len(box) {
			return 0, n, false
		}
		n += 4
	}
	return dur, n, true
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
