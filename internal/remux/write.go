// Package remux writes one progressive MP4: ftyp, mdat, moov.
package remux

import (
	"encoding/binary"
	"io"
	"math"

	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/mp4-recovery-tools/internal/salvage"
	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/codec/aacparser"
	"github.com/deepch/vdk/codec/h264parser"
	"github.com/deepch/vdk/codec/h265parser"
	"github.com/deepch/vdk/codec/opusparser"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

// Write builds a new file. The original moov is not copied.
// A sample offset that does not fit in stco is file_too_large.
func Write(dst io.WriteSeeker, media salvage.Media) error {
	if dst == nil {
		return report.Errorf(report.ErrInconsistent, "no destination")
	}
	ft := fileType(media)
	var payload int64
	for _, tr := range media.Tracks {
		for _, s := range tr.Samples {
			payload += int64(len(s.Data))
		}
	}
	var kept int64
	for _, b := range media.UUIDs {
		kept += int64(len(b))
	}
	mdatSize := int64(8) + payload
	if mdatSize > 0xffffffff || int64(ft.Len())+kept > 0xffffffff {
		return report.Errorf(report.ErrTooLarge, "mdat does not fit in 32 bits")
	}
	// uuid boxes sit after ftyp. moov stays last so the written file still checks.
	base := int64(ft.Len()) + kept + 8
	var cursor int64
	offsets := make([][]uint32, len(media.Tracks))
	for i, tr := range media.Tracks {
		for _, s := range tr.Samples {
			at := base + cursor
			if at > 0xffffffff {
				return report.Errorf(report.ErrTooLarge, "sample offset does not fit in stco")
			}
			offsets[i] = append(offsets[i], uint32(at))
			cursor += int64(len(s.Data))
		}
	}
	moov, err := movie(media, offsets)
	if err != nil {
		return err
	}
	if _, err := dst.Seek(0, io.SeekStart); err != nil {
		return err
	}
	fb := make([]byte, ft.Len())
	ft.Marshal(fb)
	if _, err := dst.Write(fb); err != nil {
		return err
	}
	for _, b := range media.UUIDs {
		if _, err := dst.Write(b); err != nil {
			return err
		}
	}
	hdr := make([]byte, 8)
	putU32(hdr[:4], uint32(mdatSize))
	copy(hdr[4:], "mdat")
	if _, err := dst.Write(hdr); err != nil {
		return err
	}
	for _, tr := range media.Tracks {
		for _, s := range tr.Samples {
			if _, err := dst.Write(s.Data); err != nil {
				return err
			}
		}
	}
	mb := make([]byte, moov.Len())
	moov.Marshal(mb)
	if _, err := dst.Write(mb); err != nil {
		return err
	}
	_, err = dst.Seek(0, io.SeekStart)
	return err
}

func fileType(media salvage.Media) mp4io.FileType {
	major := "isom"
	if media.Major == "mp42" && !mediaFragmentBrand(media) {
		major = "mp42"
	}
	names := []string{"isom", "iso2"}
	if hasAVC(media) {
		names = append(names, "avc1")
	}
	names = append(names, "mp41")
	if major == "mp42" {
		names = append([]string{"mp42"}, names...)
	}
	brands := make([]uint32, len(names))
	for i, name := range names {
		brands[i] = uint32(mp4io.StringToTag(name))
	}
	return mp4io.FileType{
		MajorBrand:       uint32(mp4io.StringToTag(major)),
		MinorVersion:     0x200,
		CompatibleBrands: brands,
	}
}

func mediaFragmentBrand(media salvage.Media) bool {
	if fragmentBrandName(media.Major) {
		return true
	}
	for _, b := range media.Brands {
		if fragmentBrandName(b) {
			return true
		}
	}
	return false
}

func fragmentBrandName(b string) bool {
	switch b {
	case "iso5", "iso6", "dash":
		return true
	default:
		return false
	}
}

func hasAVC(media salvage.Media) bool {
	for _, tr := range media.Tracks {
		if tr.FourCC == "avc1" {
			return true
		}
	}
	return false
}

func movie(media salvage.Media, offsets [][]uint32) (*mp4io.Movie, error) {
	scale := int64(10000)
	var maxDur int64
	var durs []int64
	for _, tr := range media.Tracks {
		sum := int64(0)
		ts := int64(tr.Timescale)
		if ts <= 0 {
			ts = 90000
		}
		for _, s := range tr.Samples {
			sum += s.Ticks
		}
		d := rescale(sum, ts, scale)
		durs = append(durs, d)
		if d > maxDur {
			maxDur = d
		}
	}
	if maxDur > math.MaxInt32 {
		return nil, report.Errorf(report.ErrInconsistent, "movie duration does not fit")
	}
	moov := &mp4io.Movie{
		Header: &mp4io.MovieHeader{
			PreferredRate:   1,
			PreferredVolume: 1,
			Matrix:          matrix(),
			TimeScale:       int32(scale),
			Duration:        int32(maxDur),
			NextTrackId:     int32(len(media.Tracks) + 1),
		},
	}
	for i, tr := range media.Tracks {
		tk, err := track(tr, offsets[i], durs[i])
		if err != nil {
			return nil, err
		}
		tk.Header.TrackId = int32(i + 1)
		moov.Tracks = append(moov.Tracks, tk)
	}
	return moov, nil
}

func track(tr salvage.Track, offs []uint32, movieDur int64) (*mp4io.Track, error) {
	ts := int64(tr.Timescale)
	if ts <= 0 {
		return nil, report.Errorf(report.ErrInconsistent, "track timescale")
	}
	var sum int64
	for _, s := range tr.Samples {
		sum += s.Ticks
	}
	if sum > math.MaxInt32 || movieDur > math.MaxInt32 {
		return nil, report.Errorf(report.ErrInconsistent, "track duration does not fit")
	}
	tk := &mp4io.Track{
		Header: &mp4io.TrackHeader{
			TrackId:  0,
			Flags:    0x0003,
			Duration: int32(movieDur),
			Matrix:   matrix(),
		},
		Media: &mp4io.Media{
			Header: &mp4io.MediaHeader{
				TimeScale: int32(ts),
				Duration:  int32(sum),
				Language:  21956,
			},
			Info: &mp4io.MediaInfo{
				Sample: &mp4io.SampleTable{
					SampleDesc: &mp4io.SampleDesc{},
					TimeToSample: &mp4io.TimeToSample{
						Entries: runLength(tr.Samples),
					},
					SampleToChunk: &mp4io.SampleToChunk{
						Entries: []mp4io.SampleToChunkEntry{{
							FirstChunk:      1,
							SamplesPerChunk: 1,
							SampleDescId:    1,
						}},
					},
					SampleSize:  &mp4io.SampleSize{Entries: sizes(tr.Samples)},
					ChunkOffset: &mp4io.ChunkOffset{Entries: offs},
				},
				Data: &mp4io.DataInfo{
					Refer: &mp4io.DataRefer{
						Url: &mp4io.DataReferUrl{Flags: 0x000001},
					},
				},
			},
		},
	}
	if tr.Kind == "video" {
		w, h := videoSize(tr.Codec)
		tk.Header.TrackWidth = float64(w)
		tk.Header.TrackHeight = float64(h)
		tk.Media.Handler = &mp4io.HandlerRefer{
			SubType: [4]byte{'v', 'i', 'd', 'e'},
			Name:    []byte("Video Media Handler"),
		}
		tk.Media.Info.Video = &mp4io.VideoMediaInfo{Flags: 0x000001}
		tk.Media.Info.Sample.SyncSample = &mp4io.SyncSample{Entries: sync(tr.Samples)}
		if tr.WriteCtts {
			tk.Media.Info.Sample.CompositionOffset = &mp4io.CompositionOffset{
				Version: cttsVersion(tr.Samples),
				Entries: ctts(tr.Samples),
			}
		}
		if err := fillVideo(tk.Media.Info.Sample.SampleDesc, tr); err != nil {
			return nil, err
		}
	} else {
		tk.Header.Volume = 1
		tk.Header.AlternateGroup = 1
		tk.Media.Handler = &mp4io.HandlerRefer{
			SubType: [4]byte{'s', 'o', 'u', 'n'},
			Name:    []byte("Sound Handler"),
		}
		tk.Media.Info.Sound = &mp4io.SoundMediaInfo{}
		if err := fillAudio(tk.Media.Info.Sample.SampleDesc, tr); err != nil {
			return nil, err
		}
	}
	return tk, nil
}

func fillVideo(sd *mp4io.SampleDesc, tr salvage.Track) error {
	w, h := videoSize(tr.Codec)
	switch tr.FourCC {
	case "avc1":
		cd, ok := tr.Codec.(h264parser.CodecData)
		if !ok {
			return report.Errorf(report.ErrInconsistent, "avc codec")
		}
		sd.AVC1Desc = &mp4io.AVC1Desc{
			DataRefIdx:           1,
			HorizontalResolution: 72,
			VorizontalResolution: 72,
			Width:                int16(w),
			Height:               int16(h),
			FrameCount:           1,
			Depth:                24,
			ColorTableId:         -1,
			Conf:                 &mp4io.AVC1Conf{Data: cd.AVCDecoderConfRecordBytes()},
		}
	case "hvc1":
		cd, ok := tr.Codec.(h265parser.CodecData)
		if !ok {
			return report.Errorf(report.ErrInconsistent, "hevc codec")
		}
		sd.HV1Desc = &mp4io.HV1Desc{
			DataRefIdx:           1,
			HorizontalResolution: 72,
			VorizontalResolution: 72,
			Width:                int16(w),
			Height:               int16(h),
			FrameCount:           1,
			Depth:                24,
			ColorTableId:         -1,
			Conf:                 &mp4io.HV1Conf{Data: cd.AVCDecoderConfRecordBytes()},
		}
	default:
		return report.Errorf(report.ErrInconsistent, "video fourcc %s", tr.FourCC)
	}
	return nil
}

func fillAudio(sd *mp4io.SampleDesc, tr salvage.Track) error {
	if tr.FourCC == "Opus" {
		return fillOpus(sd, tr)
	}
	if tr.FourCC == "ulaw" || tr.FourCC == "alaw" {
		tag := mp4io.ULAW
		if tr.FourCC == "alaw" {
			tag = mp4io.ALAW
		}
		ch := 1
		rate := 8000.0
		if a, ok := tr.Codec.(av.AudioCodecData); ok {
			if n := a.ChannelLayout().Count(); n > 0 {
				ch = n
			}
			if a.SampleRate() > 0 {
				rate = float64(a.SampleRate())
			}
		}
		sd.G711Desc = &mp4io.G711Desc{
			Format:           tag,
			DataRefIdx:       1,
			NumberOfChannels: uint16(ch),
			SampleSize:       8,
			SampleRate:       rate,
		}
		return nil
	}
	cd, ok := tr.Codec.(aacparser.CodecData)
	if !ok {
		return report.Errorf(report.ErrInconsistent, "aac codec")
	}
	ch := cd.ChannelLayout().Count()
	if ch == 0 {
		ch = 1
	}
	sd.MP4ADesc = &mp4io.MP4ADesc{
		DataRefIdx:       1,
		NumberOfChannels: int16(ch),
		SampleSize:       int16(cd.SampleFormat().BytesPerSample()),
		SampleRate:       float64(cd.SampleRate()),
		Conf:             &mp4io.ElemStreamDesc{DecConfig: cd.MPEG4AudioConfigBytes()},
	}
	return nil
}

func fillOpus(sd *mp4io.SampleDesc, tr salvage.Track) error {
	cd, ok := tr.Codec.(*opusparser.CodecData)
	if !ok || cd == nil || (cd.Channels != 1 && cd.Channels != 2) {
		return report.Errorf(report.ErrInconsistent, "opus codec")
	}
	sd.Unknowns = []mp4io.Atom{&mp4io.Dummy{
		Tag_: mp4io.StringToTag("Opus"),
		Data: opusSampleEntry(cd.Channels),
	}}
	return nil
}

// opusSampleEntry writes an Opus sample entry and a dOps box.
// The channel count is the one read from dOps.
func opusSampleEntry(channels int) []byte {
	body := make([]byte, 28)
	binary.BigEndian.PutUint16(body[6:], 1)
	binary.BigEndian.PutUint16(body[16:], uint16(channels))
	binary.BigEndian.PutUint16(body[18:], 16)
	binary.BigEndian.PutUint32(body[24:], 48000<<16)
	dops := make([]byte, 19)
	binary.BigEndian.PutUint32(dops, uint32(len(dops)))
	copy(dops[4:8], "dOps")
	dops[9] = byte(channels)
	binary.BigEndian.PutUint32(dops[12:], 48000)
	raw := make([]byte, 8+len(body)+len(dops))
	binary.BigEndian.PutUint32(raw, uint32(len(raw)))
	copy(raw[4:8], "Opus")
	copy(raw[8:], body)
	copy(raw[8+len(body):], dops)
	return raw
}

func videoSize(c av.CodecData) (int, int) {
	switch v := c.(type) {
	case h264parser.CodecData:
		return v.Width(), v.Height()
	case h265parser.CodecData:
		return v.Width(), v.Height()
	default:
		return 0, 0
	}
}

func runLength(samples []salvage.Sample) []mp4io.TimeToSampleEntry {
	var out []mp4io.TimeToSampleEntry
	for _, s := range samples {
		d := uint32(s.Ticks)
		if len(out) == 0 || out[len(out)-1].Duration != d {
			out = append(out, mp4io.TimeToSampleEntry{Count: 1, Duration: d})
			continue
		}
		out[len(out)-1].Count++
	}
	return out
}

func cttsVersion(samples []salvage.Sample) uint8 {
	for _, s := range samples {
		if s.CttsTicks < 0 {
			return 1
		}
	}
	return 0
}

func ctts(samples []salvage.Sample) []mp4io.CompositionOffsetEntry {
	var out []mp4io.CompositionOffsetEntry
	for _, s := range samples {
		d := uint32(s.CttsTicks)
		if len(out) == 0 || out[len(out)-1].Offset != d {
			out = append(out, mp4io.CompositionOffsetEntry{Count: 1, Offset: d})
			continue
		}
		out[len(out)-1].Count++
	}
	return out
}

func sizes(samples []salvage.Sample) []uint32 {
	out := make([]uint32, len(samples))
	for i, s := range samples {
		out[i] = uint32(len(s.Data))
	}
	return out
}

func sync(samples []salvage.Sample) []uint32 {
	var out []uint32
	for i, s := range samples {
		if s.Keyframe {
			out = append(out, uint32(i+1))
		}
	}
	if len(out) == 0 && len(samples) > 0 {
		out = append(out, 1)
	}
	return out
}

func matrix() [9]int32 {
	return [9]int32{0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000}
}

func rescale(v, from, to int64) int64 {
	if from == 0 || v == 0 {
		return 0
	}
	return v/from*to + (v%from)*to/from
}

func putU32(b []byte, v uint32) {
	b[0] = byte(v >> 24)
	b[1] = byte(v >> 16)
	b[2] = byte(v >> 8)
	b[3] = byte(v)
}
