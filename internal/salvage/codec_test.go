package salvage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/codec/h264parser"
	"github.com/deepch/vdk/codec/opusparser"
	"github.com/deepch/vdk/format/mp4"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

func TestCodecOfAVC1UsesTrackRecord(t *testing.T) {
	trak := seedVideo(t)
	want, err := mp4.CodecDataFromTrack(trak)
	if err != nil {
		t.Fatal(err)
	}
	got, fourcc, kind, err := codecOf(trak)
	if err != nil {
		t.Fatal(err)
	}
	if fourcc != "avc1" || kind != "video" {
		t.Fatalf("fourcc %s kind %s", fourcc, kind)
	}
	if !bytes.Equal(h264Record(t, got), h264Record(t, want)) {
		t.Fatal("avcC bytes differ from CodecDataFromTrack")
	}
}

func TestCodecOfAVC3UsesTrackRecord(t *testing.T) {
	trak := seedVideo(t)
	want, err := mp4.CodecDataFromTrack(trak)
	if err != nil {
		t.Fatal(err)
	}
	rec := h264Record(t, want)
	entry := visualEntry("avc3", rec)
	// A box before avcC must still yield the same record.
	pasp := []byte{0, 0, 0, 8, 'p', 'a', 's', 'p'}
	body := append(append([]byte{}, entry[8:86]...), pasp...)
	avcc := append([]byte{0, 0, 0, 0, 'a', 'v', 'c', 'C'}, rec...)
	binary.BigEndian.PutUint32(avcc, uint32(len(avcc)))
	body = append(body, avcc...)
	raw := append([]byte{0, 0, 0, 0, 'a', 'v', 'c', '3'}, body...)
	binary.BigEndian.PutUint32(raw, uint32(len(raw)))
	got, fourcc, kind, err := codecOf(unknownEntry("avc3", raw))
	if err != nil {
		t.Fatal(err)
	}
	if fourcc != "avc1" || kind != "video" {
		t.Fatalf("fourcc %s kind %s", fourcc, kind)
	}
	if !bytes.Equal(h264Record(t, got), rec) {
		t.Fatal("avc3 avcC bytes differ from CodecDataFromTrack")
	}
}

func TestCodecOfAVC3InBandKeepsParamScan(t *testing.T) {
	_, fourcc, kind, err := codecOf(unknownEntry("avc3", shortAVC3()))
	var ce *report.CodeError
	if !errors.As(err, &ce) || ce.Code != report.WarnParamSetsMissing {
		t.Fatalf("err %v, want param sets missing", err)
	}
	if fourcc != "avc1" || kind != "video" {
		t.Fatalf("fourcc %s kind %s", fourcc, kind)
	}
}

func TestCollectAVC3InBandKeepsSamples(t *testing.T) {
	seed := readSeed(t)
	tree, err := boxtree.Walk(bytes.NewReader(seed), int64(len(seed)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	base := Collect(bytes.NewReader(seed), int64(len(seed)), tree)
	var kept int
	for _, tr := range base.Tracks {
		if tr.Kind == "video" {
			kept = len(tr.Samples)
		}
	}
	if kept < 1 {
		t.Fatal("seed video was empty")
	}
	file := inBandAVC3(t, seed)
	tree, err = boxtree.Walk(bytes.NewReader(file), int64(len(file)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	media := Collect(bytes.NewReader(file), int64(len(file)), tree)
	var video *Track
	for i := range media.Tracks {
		if media.Tracks[i].Kind == "video" {
			video = &media.Tracks[i]
		}
	}
	if video == nil {
		t.Fatalf("in-band avc3 was dropped, warnings %#v", media.Warnings)
	}
	if video.FourCC != "avc1" || len(video.Samples) != 1 {
		t.Fatalf("fourcc %s samples %d", video.FourCC, len(video.Samples))
	}
	got := h264Codec(t, video.Codec)
	want := h264Codec(t, base.Tracks[0].Codec)
	if !bytes.Equal(got.SPS(), want.SPS()) || !bytes.Equal(got.PPS(), want.PPS()) {
		t.Fatal("in-band parameter sets were not the seed sets")
	}
}

func TestCodecOfG711UsesTrackCodec(t *testing.T) {
	trak := &mp4io.Track{
		Media: &mp4io.Media{
			Info: &mp4io.MediaInfo{
				Sample: &mp4io.SampleTable{
					SampleDesc: &mp4io.SampleDesc{
						G711Desc: &mp4io.G711Desc{
							Format:           mp4io.ALAW,
							NumberOfChannels: 1,
							SampleRate:       8000,
						},
					},
					SampleSize: &mp4io.SampleSize{SampleSize: 0, Entries: []uint32{1}},
				},
			},
		},
	}
	want, err := mp4.CodecDataFromTrack(trak)
	if err != nil {
		t.Fatal(err)
	}
	got, fourcc, kind, err := codecOf(trak)
	if err != nil {
		t.Fatal(err)
	}
	if fourcc != "alaw" || kind != "audio" {
		t.Fatalf("fourcc %s kind %s", fourcc, kind)
	}
	if got.(av.AudioCodecData).SampleFormat() != want.(av.AudioCodecData).SampleFormat() {
		t.Fatalf("sample format %v, want %v", got.(av.AudioCodecData).SampleFormat(), want.(av.AudioCodecData).SampleFormat())
	}
}

func TestCodecOfUniformG711StaysPlayable(t *testing.T) {
	trak := &mp4io.Track{
		Media: &mp4io.Media{
			Info: &mp4io.MediaInfo{
				Sample: &mp4io.SampleTable{
					SampleDesc: &mp4io.SampleDesc{
						G711Desc: &mp4io.G711Desc{
							Format:           mp4io.ULAW,
							NumberOfChannels: 1,
							SampleRate:       8000,
						},
					},
					SampleSize: &mp4io.SampleSize{SampleSize: 1},
				},
			},
		},
	}
	if _, err := mp4.CodecDataFromTrack(trak); !errors.Is(err, mp4.ErrUnsupportedSample) {
		t.Fatalf("library err %v, want ErrUnsupportedSample", err)
	}
	got, fourcc, kind, err := codecOf(trak)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || fourcc != "ulaw" || kind != "audio" {
		t.Fatalf("fourcc %s kind %s codec %v", fourcc, kind, got)
	}
}

func TestCodecOfOpusUsesDOps(t *testing.T) {
	raw := opusEntry(1)
	trak := unknownEntry("Opus", raw)
	want, err := mp4.CodecDataFromTrack(trak)
	if err != nil {
		t.Fatal(err)
	}
	got, fourcc, kind, err := codecOf(trak)
	if err != nil {
		t.Fatal(err)
	}
	if fourcc != "Opus" || kind != "audio" || got.Type() != av.OPUS {
		t.Fatalf("fourcc %s kind %s type %s", fourcc, kind, got.Type())
	}
	if got.(*opusparser.CodecData).Channels != want.(*opusparser.CodecData).Channels {
		t.Fatalf("channels %d, want %d", got.(*opusparser.CodecData).Channels, want.(*opusparser.CodecData).Channels)
	}
}

func TestCodecOfOpusWithoutDOpsStaysUnsupported(t *testing.T) {
	// The packet bit that would mean stereo is not a configuration.
	raw := opusEntry(1)
	raw = raw[:36]
	binary.BigEndian.PutUint32(raw, uint32(len(raw)))
	_, fourcc, _, err := codecOf(unknownEntry("Opus", raw))
	var ce *report.CodeError
	if !errors.As(err, &ce) || ce.Code != report.WarnCodecUnsupported {
		t.Fatalf("err %v, want unsupported", err)
	}
	if fourcc != "Opus" {
		t.Fatalf("fourcc %s", fourcc)
	}
	if errors.Is(err, mp4.ErrInBandConfig) {
		t.Fatal("missing dOps was treated as in-band parameter sets")
	}
}

func TestCodecOfEncryptedAndUnsupported(t *testing.T) {
	_, _, _, err := codecOf(unknownEntry("encv", []byte{0, 0, 0, 8, 'e', 'n', 'c', 'v'}))
	if !errors.Is(err, mp4.ErrEncrypted) {
		t.Fatalf("err %v, want ErrEncrypted", err)
	}
	_, fourcc, _, err := codecOf(unknownEntry("av01", []byte{0, 0, 0, 8, 'a', 'v', '0', '1'}))
	var ce *report.CodeError
	if !errors.As(err, &ce) || ce.Code != report.WarnCodecUnsupported || fourcc != "av01" {
		t.Fatalf("err %v fourcc %s", err, fourcc)
	}
}

func seedVideo(t *testing.T) *mp4io.Track {
	t.Helper()
	seed := readSeed(t)
	tree, err := boxtree.Walk(bytes.NewReader(seed), int64(len(seed)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if tree.Movie == nil || len(tree.Movie.Tracks) == 0 {
		t.Fatal("seed has no track")
	}
	return tree.Movie.Tracks[0]
}

func readSeed(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "seed", "minimal.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func h264Record(t *testing.T, cd av.CodecData) []byte {
	t.Helper()
	return h264Codec(t, cd).AVCDecoderConfRecordBytes()
}

func h264Codec(t *testing.T, cd av.CodecData) h264parser.CodecData {
	t.Helper()
	h, ok := cd.(h264parser.CodecData)
	if !ok {
		t.Fatalf("codec %T", cd)
	}
	return h
}

func unknownEntry(fourcc string, data []byte) *mp4io.Track {
	return &mp4io.Track{
		Media: &mp4io.Media{
			Info: &mp4io.MediaInfo{
				Sample: &mp4io.SampleTable{
					SampleDesc: &mp4io.SampleDesc{
						Unknowns: []mp4io.Atom{&mp4io.Dummy{Tag_: mp4io.StringToTag(fourcc), Data: data}},
					},
				},
			},
		},
	}
}

func visualEntry(fourcc string, conf []byte) []byte {
	desc := &mp4io.AVC1Desc{
		DataRefIdx:           1,
		Width:                16,
		Height:               16,
		HorizontalResolution: 72,
		VorizontalResolution: 72,
		FrameCount:           1,
		Depth:                24,
		ColorTableId:         -1,
		Conf:                 &mp4io.AVC1Conf{Data: conf},
	}
	buf := make([]byte, desc.Len())
	desc.Marshal(buf)
	copy(buf[4:8], fourcc)
	return buf
}

func opusEntry(channels int) []byte {
	body := make([]byte, 28)
	binary.BigEndian.PutUint16(body[6:], 1)
	binary.BigEndian.PutUint16(body[16:], uint16(channels))
	binary.BigEndian.PutUint16(body[18:], 16)
	binary.BigEndian.PutUint32(body[24:], 48000<<16)
	dops := make([]byte, 19)
	binary.BigEndian.PutUint32(dops, uint32(len(dops)))
	copy(dops[4:8], "dOps")
	dops[9] = byte(channels)
	binary.BigEndian.PutUint16(dops[10:], 312)
	binary.BigEndian.PutUint32(dops[12:], 48000)
	raw := make([]byte, 8+len(body)+len(dops))
	binary.BigEndian.PutUint32(raw, uint32(len(raw)))
	copy(raw[4:8], "Opus")
	copy(raw[8:], body)
	copy(raw[8+len(body):], dops)
	return raw
}

func inBandAVC3(t *testing.T, seed []byte) []byte {
	t.Helper()
	tree, err := boxtree.Walk(bytes.NewReader(seed), int64(len(seed)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	conf := tree.Movie.Tracks[0].Media.Info.Sample.SampleDesc.AVC1Desc.Conf.Data
	cd, err := h264parser.NewCodecDataFromAVCDecoderConfRecord(conf)
	if err != nil {
		t.Fatal(err)
	}
	sps := cd.SPS()
	pps := cd.PPS()
	if len(sps) < 4 || len(pps) < 4 {
		t.Fatal("seed record has no parameter set")
	}
	sample := append(append(nalLen(sps), nalLen(pps)...), nalLen([]byte{0x65, 0x88})...)
	ftyp := []byte{
		0, 0, 0, 20, 'f', 't', 'y', 'p',
		'i', 's', 'o', 'm', 0, 0, 2, 0,
		'i', 's', 'o', 'm',
	}
	mdat := append([]byte{0, 0, 0, 0, 'm', 'd', 'a', 't'}, sample...)
	binary.BigEndian.PutUint32(mdat, uint32(len(mdat)))
	off := len(ftyp) + 8
	entry := shortAVC3()
	moov := &mp4io.Movie{
		Header: &mp4io.MovieHeader{
			PreferredRate:   1,
			PreferredVolume: 1,
			Matrix:          [9]int32{0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000},
			TimeScale:       1000,
			Duration:        40,
			NextTrackId:     2,
		},
		Tracks: []*mp4io.Track{{
			Header: &mp4io.TrackHeader{
				Flags:       0x0003,
				Duration:    40,
				Matrix:      [9]int32{0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000},
				TrackWidth:  16,
				TrackHeight: 16,
			},
			Media: &mp4io.Media{
				Header: &mp4io.MediaHeader{
					TimeScale: 90000,
					Duration:  3000,
					Language:  21956,
				},
				Handler: &mp4io.HandlerRefer{
					SubType: [4]byte{'v', 'i', 'd', 'e'},
					Name:    []byte("VideoHandler"),
				},
				Info: &mp4io.MediaInfo{
					Video: &mp4io.VideoMediaInfo{Flags: 0x000001},
					Data: &mp4io.DataInfo{
						Refer: &mp4io.DataRefer{Url: &mp4io.DataReferUrl{Flags: 0x000001}},
					},
					Sample: &mp4io.SampleTable{
						SampleDesc: &mp4io.SampleDesc{
							Unknowns: []mp4io.Atom{&mp4io.Dummy{Tag_: mp4io.StringToTag("avc3"), Data: entry}},
						},
						TimeToSample: &mp4io.TimeToSample{
							Entries: []mp4io.TimeToSampleEntry{{Count: 1, Duration: 3000}},
						},
						SampleToChunk: &mp4io.SampleToChunk{
							Entries: []mp4io.SampleToChunkEntry{{
								FirstChunk:      1,
								SamplesPerChunk: 1,
								SampleDescId:    1,
							}},
						},
						SampleSize:  &mp4io.SampleSize{Entries: []uint32{uint32(len(sample))}},
						ChunkOffset: &mp4io.ChunkOffset{Entries: []uint32{uint32(off)}},
						SyncSample:  &mp4io.SyncSample{Entries: []uint32{1}},
					},
				},
			},
		}},
	}
	mb := make([]byte, moov.Len())
	moov.Marshal(mb)
	return append(append(ftyp, mdat...), mb...)
}

// shortAVC3 is longer than 8 bytes, so a sample description keeps it, and
// shorter than a visual sample entry, so it has no avcC.
func shortAVC3() []byte {
	raw := make([]byte, 32)
	binary.BigEndian.PutUint32(raw, uint32(len(raw)))
	copy(raw[4:8], "avc3")
	return raw
}

func nalLen(b []byte) []byte {
	out := make([]byte, 4+len(b))
	binary.BigEndian.PutUint32(out, uint32(len(b)))
	copy(out[4:], b)
	return out
}
