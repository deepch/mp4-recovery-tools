package remux

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
	"github.com/deepch/mp4-recovery-tools/internal/check"
	"github.com/deepch/mp4-recovery-tools/internal/rebuild"
	"github.com/deepch/mp4-recovery-tools/internal/report"
	"github.com/deepch/mp4-recovery-tools/internal/salvage"
	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/codec/opusparser"
	"github.com/deepch/vdk/format/mp4/mp4io"
)

func TestWriteOpusUsesChannelCount(t *testing.T) {
	media := salvage.Media{
		Tracks: []salvage.Track{{
			Kind:   "audio",
			Codec:  opusparser.NewCodecData(1),
			FourCC: "Opus",
			Samples: []salvage.Sample{{
				Data:      []byte{0x04, 0x00},
				Ticks:     960,
				Timescale: 48000,
				TimeKnown: true,
			}},
			Timescale:  48000,
			FrameTicks: 960,
		}},
	}
	f, err := os.CreateTemp(t.TempDir(), "opus-*.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := Write(f, media); err != nil {
		t.Fatal(err)
	}
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := check.File(f, info.Size()); err != nil {
		t.Fatal(err)
	}
	out := make([]byte, info.Size())
	if _, err := f.ReadAt(out, 0); err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(out, []byte("dOps"))
	if i < 4 {
		t.Fatal("output has no dOps")
	}
	box := out[i-4:]
	spec, err := mp4io.ParseOpusSpecific(box)
	if err != nil {
		t.Fatal(err)
	}
	if spec.OutputChannelCount != 1 {
		t.Fatalf("channels %d", spec.OutputChannelCount)
	}
	if bytes.Contains(out, []byte("esds")) {
		t.Fatal("opus was written as AAC")
	}
}

func TestRecoverOpusFromDOps(t *testing.T) {
	// 0x04 would be a stereo packet. dOps says one channel.
	file := opusFile(t, opusEntry(1), []byte{0x04, 0x00})
	tree, err := boxtree.Walk(bytes.NewReader(file), int64(len(file)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	media := salvage.Collect(bytes.NewReader(file), int64(len(file)), tree)
	if len(media.Tracks) != 1 || media.Tracks[0].FourCC != "Opus" || media.Tracks[0].Codec.Type() != av.OPUS {
		t.Fatalf("tracks %#v warnings %#v", media.Tracks, media.Warnings)
	}
	if media.Tracks[0].Codec.(*opusparser.CodecData).Channels != 1 {
		t.Fatal("channel count did not come from dOps")
	}
	built := rebuild.Apply(media, tree, int64(len(file)))
	f, err := os.CreateTemp(t.TempDir(), "opus-*.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := Write(f, built.Media); err != nil {
		t.Fatal(err)
	}
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := check.File(f, info.Size()); err != nil {
		t.Fatal(err)
	}

	bare := opusFile(t, opusEntryWithoutDOps(), []byte{0x04, 0x00})
	tree, err = boxtree.Walk(bytes.NewReader(bare), int64(len(bare)), boxtree.Options{})
	if err != nil {
		t.Fatal(err)
	}
	media = salvage.Collect(bytes.NewReader(bare), int64(len(bare)), tree)
	if len(media.Tracks) != 0 || !report.Has(media.Warnings, report.WarnCodecUnsupported) {
		t.Fatalf("tracks %#v warnings %#v", media.Tracks, media.Warnings)
	}
}

func opusEntryWithoutDOps() []byte {
	raw := append([]byte{}, opusEntry(1)[:36]...)
	binary.BigEndian.PutUint32(raw, uint32(len(raw)))
	return raw
}

func opusFile(t *testing.T, entry, sample []byte) []byte {
	t.Helper()
	ftyp := []byte{
		0, 0, 0, 20, 'f', 't', 'y', 'p',
		'i', 's', 'o', 'm', 0, 0, 2, 0,
		'i', 's', 'o', 'm',
	}
	mdat := append([]byte{0, 0, 0, 0, 'm', 'd', 'a', 't'}, sample...)
	binary.BigEndian.PutUint32(mdat, uint32(len(mdat)))
	off := len(ftyp) + 8
	moov := &mp4io.Movie{
		Header: &mp4io.MovieHeader{
			PreferredRate:   1,
			PreferredVolume: 1,
			Matrix:          [9]int32{0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000},
			TimeScale:       1000,
			Duration:        20,
			NextTrackId:     2,
		},
		Tracks: []*mp4io.Track{{
			Header: &mp4io.TrackHeader{
				Flags:    0x0003,
				Volume:   1,
				Duration: 20,
				Matrix:   [9]int32{0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000},
			},
			Media: &mp4io.Media{
				Header: &mp4io.MediaHeader{
					TimeScale: 48000,
					Duration:  960,
					Language:  21956,
				},
				Handler: &mp4io.HandlerRefer{
					SubType: [4]byte{'s', 'o', 'u', 'n'},
					Name:    []byte("Sound Handler"),
				},
				Info: &mp4io.MediaInfo{
					Sound: &mp4io.SoundMediaInfo{},
					Data: &mp4io.DataInfo{
						Refer: &mp4io.DataRefer{Url: &mp4io.DataReferUrl{Flags: 0x000001}},
					},
					Sample: &mp4io.SampleTable{
						SampleDesc: &mp4io.SampleDesc{
							Unknowns: []mp4io.Atom{&mp4io.Dummy{Tag_: mp4io.StringToTag("Opus"), Data: entry}},
						},
						TimeToSample: &mp4io.TimeToSample{
							Entries: []mp4io.TimeToSampleEntry{{Count: 1, Duration: 960}},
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
					},
				},
			},
		}},
	}
	mb := make([]byte, moov.Len())
	moov.Marshal(mb)
	return append(append(ftyp, mdat...), mb...)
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
