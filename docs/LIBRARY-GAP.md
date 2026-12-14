# format/mp4 gaps for MP4 recovery

Recovery builds a playable MP4 from a damaged file. Container parsing belongs in `github.com/deepch/vdk`, and every addition has to leave current callers alone: streaming servers already import `format/mp4`, `format/mp4f`, and `format/fmp4`. This note records what those packages do on `master`, which boxes, codecs, and calls recovery still needs, and which decisions stay in `mp4-recovery-tools`.

Identifiers below are the names in the `vdk` tree.

## What was read

Module `github.com/deepch/vdk`. On GitHub `master`, `go.mod` says `go 1.26.0`, commit `f8f81bedd421c6d7e82bf0dfc7f371a3d98c74e3` (2026-12-13).

The working copy at `/Users/deepweb/Desktop/work/src/github.com/deepch/vdk` is commit `dc22c36964d28a8c83f5781b3ac7b74d7000ae68`. Its `go.mod` says `go 1.18`, and the copy is behind `master`. Since that commit, `format/mp4` gained G.711 (`alaw` / `ulaw`) and a `ReadPacket` change that skips a track which has already ended. The box set in `mp4io/atoms.go` is the same. The description below is `master`. The next pull request to `vdk` starts from `master`. The working copy was left untouched.

Files:

- `format/mp4/demuxer.go`, `muxer.go`, `stream.go`, `handler.go`, `g711_test.go`
- `format/mp4/mp4io/mp4io.go`, `atoms.go`, `g711.go`
- `format/mp4f/muxer.go`, `stream.go`, `fd.go`, `mp4fio/`
- `format/mp4m/demuxer.go`, `muxer.go`, `handler.go`, `stream.go`, `mp4io/mp4io.go`, `mp4io/atoms.go`
- `format/fmp4/fmp4io/` (the fragment writer streaming already uses)
- `format/format.go`, `format/mse/muxer.go`, `codec/h264parser`, `codec/h265parser`, `codec/aacparser`, `codec/opusparser`, `av/av.go`
- `README.md` on `master` (the package table)

## What format/mp4 and mp4io do today

### Top-level boxes

`mp4io.ReadFileAtoms` reads an `io.ReadSeeker`. It decodes two box types:

| Fourcc | Type |
| --- | --- |
| `moov` | `Movie` |
| `moof` | `MovieFrag` |

Every other top-level box becomes a `Dummy`: offset and declared size are kept, and the body is skipped. That is how `ftyp`, `styp`, `free`, `skip`, `mdat`, `uuid`, `sidx`, and `wide` pass through.

`FileType` and `SegmentType` implement `Marshal` and `Unmarshal` for `ftyp` and `styp`. `ReadFileAtoms` never constructs them. The muxer writes no `ftyp`.

A declared size above `5242880` returns a `ParseError` whose text is `len` and whose offset is `5242880`. The limit applies to `mdat`. A file this `Muxer` wrote with an `mdat` larger than 5 MiB does not open in `Demuxer`: `mdat` is the first box, so the error arrives before `moov`.

A size of `0` (the box runs to the end of the file) is under that limit. For any box other than `moov` and `moof`, the code `Seek`s by `size-8`, eight bytes backward, and the loop does not finish. For `moov` and `moof`, a size below 8, including `0` and largesize `1`, panics: the body buffer has length `size`, then the code reads `b[8:]`. A size of `1` on any other box does not read the 64-bit length and `Seek`s by `-7`. A header cut short, with fewer than 8 bytes left in the file, returns `io.ErrUnexpectedEOF`. A clean `io.EOF` exactly on a box boundary becomes `nil`.

### The moov tree

`Movie.Unmarshal` knows `mvhd`, `mvex`, and `trak`. An unknown child is stored in `Unknowns` as a `Dummy` until there are 100 of them. The 101st returns `too many unknowns`. The same cap sits on `trak`, `mdia`, `minf`, `dinf`, `stsd`, and on tracks inside `moof`.

Boxes that are decoded:

| Fourcc | Type | What the fields actually hold |
| --- | --- | --- |
| `mvhd` | `MovieHeader` | version is stored; times and duration are always read as 32-bit |
| `trak` | `Track` | `tkhd`, `mdia` |
| `tkhd` | `TrackHeader` | version 1 is read with the version 0 layout |
| `mdia` | `Media` | `mdhd`, `hdlr`, `minf` |
| `mdhd` | `MediaHeader` | timescale and duration as 32-bit |
| `hdlr` | `HandlerRefer` | subtype `vide` / `soun` and the name |
| `minf` | `MediaInfo` | `vmhd`, `smhd`, `dinf`, `stbl` |
| `vmhd` | `VideoMediaInfo` | flags, graphics mode, opcolor |
| `smhd` | `SoundMediaInfo` | balance |
| `dinf` / `dref` / `url ` | `DataInfo`, `DataRefer`, `DataReferUrl` | self-reference flags |
| `stbl` | `SampleTable` | see below |
| `stsd` | `SampleDesc` | `avc1`, `hvc1`, `mp4a`, `alaw`, `ulaw` |
| `avc1` | `AVC1Desc` | visual sample entry, with `avcC` inside |
| `avcC` | `AVC1Conf` | raw decoder-config bytes |
| `hvc1` | `HV1Desc` | the constant is named `HEV1` and its value is `0x68766331` |
| `hvcC` | `HV1Conf` | raw bytes |
| `mp4a` | `MP4ADesc` | audio sample entry |
| `esds` | `ElemStreamDesc` | `DecConfig` taken from the MPEG-4 descriptor |
| `alaw`, `ulaw` | `G711Desc` | sound sample entry, version 0 |
| `stts` | `TimeToSample` | count and duration, both `uint32` |
| `ctts` | `CompositionOffset` | `Offset` is a `uint32` |
| `stsc` | `SampleToChunk` | first chunk, sample description id, samples per chunk |
| `stss` | `SyncSample` | sync-sample numbers |
| `stco` | `ChunkOffset` | `uint32` offsets |
| `stsz` | `SampleSize` | one shared size, or a table |
| `mvex` | `MovieExtend` | |
| `trex` | `TrackExtend` | default duration, size, flags |

`stbl` does not keep an unknown child. There is no `default` branch: the box is skipped and the loop advances by the declared size. `co64`, `stz2`, `cslg`, `sdtp`, and `subs` disappear that way. `stss` is decoded; it is `SyncSample`. A child whose size is `0` makes `Unmarshal` loop forever. A child that extends past its parent returns `ParseError` `TagSizeInvalid`, and the whole `moov` fails.

`edts` / `elst`, `meta`, `udta`, `iods`, `mehd`, `sidx`, `saiz`, `saio`, `senc`, `sinf`, `schi`, `schm`, `tenc`, `pssh`, `colr`, `pasp`, `btrt`, and `clap` have no type of their own in `mp4io`. `pasp` exists only in `format/fmp4/fmp4io`. Inside `avc1` and `hvc1`, an unknown box is kept in `Unknowns` and written back when the caller `Marshal`s that sample entry. `Muxer` builds a fresh sample entry and does not copy `Unknowns`.

### Fragment boxes that already exist

`MovieFrag` decodes `mfhd`, `traf`, and unknown children. `TrackFrag` decodes `tfhd`, `tfdt`, and `trun`. The `tfhd` and `trun` flags are declared: `TFHD_BASE_DATA_OFFSET`, `TFHD_STSD_ID`, `TFHD_DEFAULT_DURATION`, `TFHD_DEFAULT_SIZE`, `TFHD_DEFAULT_FLAGS`, `TFHD_DURATION_IS_EMPTY`, `TFHD_DEFAULT_BASE_IS_MOOF`, `TRUN_DATA_OFFSET`, `TRUN_FIRST_SAMPLE_FLAGS`, `TRUN_SAMPLE_DURATION`, `TRUN_SAMPLE_SIZE`, `TRUN_SAMPLE_FLAGS`, `TRUN_SAMPLE_CTS`.

`TrackFragRun.Unmarshal` gates the first sample on `FirstSampleFlags` and the later samples on the box flags. In ISO/IEC 14496-12 the box flags say, for every sample, whether duration, size, flags, and composition time are present. `FirstSampleFlags` only replaces the flags value of the first sample. The first field is then left unread, the cursor slips, and `pio.U32BE` does not check the length, so a short buffer panics. `Demuxer` still does not read samples out of `moof`.

`format/fmp4/fmp4io.TrackFragRun.Unmarshal` applies the `trun` flags to every sample and, when version is greater than 0, reads composition time as `int32`. The streaming muxer already writes that type. Recovery can call that `Unmarshal` on `moof` bytes. The first pull requests leave `mp4io.TrackFragRun.Unmarshal` as it is, because `ReadFileAtoms` calls it for every `moof` of at most 5 MiB.

### Demuxer

`NewDemuxer` takes an `io.ReadSeeker`. `Streams` and `ReadPacket` call `probe`.

`probe` requires `moov`. Otherwise the error is `mp4: 'moov' atom not found`. A track needs `mdia.minf.stbl` and `mdhd`, or the error is `mp4: sample table not found`. If `Sample` is set and `Header` is nil, the read of `TimeScale` panics.

A track becomes a stream only in these cases:

- `Track.GetAVC1Conf` found `avcC`, and `h264parser.NewCodecDataFromAVCDecoderConfRecord` accepted the bytes. The codec is `av.H264`.
- Otherwise `GetElemStreamDesc` found `esds`, and `aacparser.NewCodecDataFromMPEG4AudioConfigBytes` accepted `DecConfig`. The codec is `av.AAC`.
- Otherwise `g711CodecData`: a `G711Desc` with one channel, sample rate 8000, and an `stsz` whose uniform size is 0 (each sample has its own size). `ulaw` becomes `codec.NewPCMMulawCodecData`. `alaw` becomes `codec.NewPCMAlawCodecData`.

`hvc1` is stored in the tree and is not turned into `av.CodecData`: `probe` does not call `h265parser`. The fourcc `hev1` (`0x68657631`) is not a case in `SampleDesc` and stays a `Dummy`. `avc3`, `av01`, `vp09`, `Opus`, `encv`, and `enca` stay `Dummy` too, and the track is dropped with no error.

When the filter leaves no streams, `ReadPacket` returns `mp4: no streams available while trying to read a packet`.

Sample reads walk `stco`, `stsc`, `stsz`, `stts`, `ctts`, and `stss`. Track time is in `mdhd` ticks. The packet comes from the track with the smallest DTS. On `master`, a track that has ended is skipped, and `io.EOF` is returned when none remain. The working copy `dc22c36` does not skip: any track can be chosen, and the end comes from `readPacket`.

When `stsz` has a uniform size (`SampleSize != 0`), `Stream.isSampleValid` compares the index with `len(Entries)`. `Unmarshal` leaves that table empty, the length is 0, and the first sample is treated as the end. `g711CodecData` therefore skips G.711 that stores one byte per sample, and `ReadPacket` returns no samples for any other uniform-size stream. `sampleCount` for a uniform size returns `len(Entries)`, which is 0.

A sample that extends past the end of the file fails in `io.ReadFull` with `io.ErrUnexpectedEOF`. The tail is not clipped. A hole in `stts`, `stsc`, or `ctts` returns `fmt.Errorf` of the form `mp4: stream[%d]: cannot locate sample index ...`. A short `stsc` or `stsz` panics on the next step by indexing the slice. `SeekToTime` seeks the video track to the previous sync sample, then moves the other tracks to that time.

`Handler` registers the extension `.mp4`. `avutil.Open` sends a file with that extension straight to `NewDemuxer`, and does not call `Probe`. `Probe` looks at bytes 4..8 and recognizes `moov`, `ftyp`, `free`, `mdat`, and `moof`. It runs when the extension did not select a handler. A slice shorter than 8 bytes panics in `Probe`. The path with no extension reads 1024 bytes first, so a shorter file fails in `ReadFull` before `Probe`. `CodecTypes` on `master` are `av.H264`, `av.AAC`, `av.PCM_ALAW`, and `av.PCM_MULAW`. `av.H265` is absent from that list, and the muxer still writes it.

### Muxer

`NewMuxer` takes an `io.WriteSeeker`. `WriteHeader` writes an 8-byte `mdat` header whose size field is zero, and stores the streams. `WriteTrailer` flushes the last packet, builds `moov`, appends it, seeks to the start, and writes the `mdat` size. There is no `ftyp`. `NextTrackId` in `mvhd` is always 2, including when the file has more tracks. The movie timescale is 10000. Video timescale is 90000. The `mdhd` language is 21956, which is `und`.

`newStream` accepts `av.H264`, `av.H265`, `av.AAC`, `av.PCM_ALAW`, and `av.PCM_MULAW`. Any other type returns `mp4: codec type=%v is not supported`.

H.264 writes `avc1` and `avcC` from `h264parser.CodecData.AVCDecoderConfRecordBytes`, plus `stss` and `ctts`. H.265 writes `hvc1` and `hvcC` from `h265parser.CodecData.AVCDecoderConfRecordBytes` (the method name is shared with AVC; the H.265 bytes are the HEVC config). AAC writes `mp4a` and `esds`. `esds` `Marshal` hardcodes object type id `0x40` and stream type `0x15`. G.711 writes `alaw` or `ulaw`, the timescale is the sample rate, and the last packet's duration comes from `PacketDuration`. For video and AAC the last packet's duration is 0.

A negative duration between packets returns an error unless `NegativeTsMakeZero` is set. The chunk offset is stored as `uint32(wpos)`, so a file past 4 GiB does not fit. Each chunk holds one sample.

### format/mp4f

Package `mp4f` writes fragments for Media Source Extensions. `NewMuxer` takes an `*os.File`. On `master`, `maxFrames` defaults to 5. Codecs are H.264, H.265, and AAC. G.711 is written only after `SetG711(true)`. While the flag is off, that track is skipped: `WriteHeader` logs the error and continues, and the init segment and the fragments keep the other tracks. `format/mse` depends on that default, because browser Media Source Extensions do not play G.711.

The track header is built with `mp4io` types. The `moof` is built with `mp4fio` and `fmp4io` types. `trak` contains fixed `hdlr` bytes and a fixed `edts`/`elst` byte block, not structs. There is no demuxer. Nothing fills `Stream.demuxer` (`*mp4.Demuxer`) by reading a file.

New functions that `mp4f` does not call leave this path unchanged. A new field whose zero value `Marshal`s to today's bytes also leaves Media Source Extensions unchanged.

### format/mp4m

Directory `format/mp4m`, package name `mp4`. `format.RegisterAll` does not register it. Nothing in the `vdk` tree imports `format/mp4m`. The `master` README lists it with the special-purpose writers, next to `format/mp4f`.

`demuxer.go`, `handler.go`, and `stream.go` match `format/mp4` at working-copy commit `dc22c36`: no G.711, and no skip of a finished track. They import `github.com/deepch/vdk/format/mp4/mp4io`, the shared package with the 5 MiB limit. The demuxer does not call the copy under `format/mp4m/mp4io`. That copy's `ReadFileAtoms` differs: size `0` returns `bad hdr size`, there is no 5 MiB limit, and largesize is still unread.

`muxer.go` writes one `mdat` and a trailing `moov`, like `format/mp4`, and accepts only `av.H264` and `av.AAC`. H.265 and G.711 are absent.

Recovery does not add API here. The directory is a second copy. A streaming caller that still imports it from outside the module must see the same symbols and the same output.

### The neighboring format/fmp4

`format/fmp4` already writes fragments for HLS and Media Source Extensions: H.264, H.265, AAC, Opus, and G.711. `fmp4io` has `ftyp`, `styp`, `sidx`, `mvex`, `trex`, `moof`, `mfhd`, `traf`, `tfhd`, `tfdt`, `trun`, `avc1`, `avcC`, `mp4a`, `esds`, `Opus`, `pasp`, `alaw`, and `ulaw`. It has no whole-file reader. The first pull requests leave the package alone, because `format/hls` and browsers already consume its output.

## What recovery needs

Recovery has to walk a damaged box tree and take the samples that are still in `mdat`. The choice of which samples to drop stays in the product. The list below is what `format/mp4` does not yet give that job.

### A walk that survives a damaged file

Recovery needs a top-level walk over an `io.ReaderAt` plus the file size. It records offset, declared size, and header length. It does not load an `mdat` body. A declared size past the bytes that remain is a property of that box, and the walk continues at the bytes that do exist. A container that fails is split into children so the error sits on the smallest box.

`ReadFileAtoms` stops the whole call on one large `mdat`, a truncated `moov`, or a panic inside `trun`, and the caller never sees the boxes already read.

A crashed recording often leaves size `0`, meaning the body runs to the end of the file. Recovery needs that size to become one span covering the tail. `ReadFileAtoms` loops or panics on it. Largesize (header size `1` plus 8 bytes of length) has to be read for every box, including an `mdat` past 4 GiB.

### Tables required to find a sample

| Box | What recovery needs | What `format/mp4` does |
| --- | --- | --- |
| `stco` | chunk offsets | `ChunkOffset`, `uint32` |
| `co64` | offsets past 4 GiB | dropped inside `stbl` |
| `stts` | decode times, including a table cut off mid-entry | `TimeToSample`; a short table fails the whole `moov` |
| `stsc` | samples per chunk, including a short table | `SampleToChunk` |
| `stsz` | per-sample sizes and one shared size | `SampleSize`; the demuxer does not read a shared size |
| `stss` | sync samples | `SyncSample` |
| `ctts` | composition offsets, including negative version 1 values | `Offset uint32` |
| `elst` / `edts` | empty edit and start shift | no type; `mp4f` embeds one fixed `edts` byte block |
| `mvhd`, `tkhd`, `mdhd` version 1 | 64-bit time and duration | version is stored; the layout read is always 32-bit |
| `cslg` | composition-to-decode shift | no type |

`stz2` is not parsed. The first library changes do not add it. A file whose only sample-size box is `stz2` is a later decision.

### Fragments from a live recording

A crashed live file is an init `moov` plus `moof`/`mdat` pairs, and the last pair is often short. Recovery needs sample locations from `mfhd`, `traf`, `tfhd`, `tfdt`, `trun`, and `trex`, plus `mehd`, `sidx`, and `styp` when they are present. `mp4io` already has types for `moof`, `traf`, and `trun`. The 5 MiB walk rejects a normal `mdat`, the first `trun` sample is read from the wrong flags, and `Demuxer` ignores the fragment. The correct `trun` read already lives in `fmp4io` and is used when writing, not when recovering.

### Codecs a damaged file still needs

Video that must become `av.CodecData` for a playable rebuild, and what `format/mp4` does today:

| Codec | Sample entry | Config | Today |
| --- | --- | --- | --- |
| AVC | `avc1`, `avc3` | `avcC` | the demuxer accepts `avc1` plus `avcC` only. `avc3` is absent. NAL parsing is already in `h264parser` |
| HEVC | `hvc1`, `hev1` | `hvcC` | the muxer writes `hvc1`. The demuxer drops the track. `hev1` is absent. `h265parser.NewCodecDataFromAVCDecoderConfRecord` and `NewCodecDataFromVPSAndSPSAndPPS` already exist |
| MV-HEVC | `hvc1`, `hev1` | `hvcC`, `lhvC` | no `lhvC` |
| Dolby Vision | `dvh1`, `dvhe` | `hvcC`, `dvcC`, `dvvC`, `dvwC` | no types. The base HEVC layer can be played when the raw `hvcC` is kept |
| AV1 | `av01` | `av1C` | `av.AV1` exists. There is no box and no parser |
| VP8, VP9 | `vp08`, `vp09` | `vpcC` | `av.VP8` and `av.VP9` exist and are not written into MP4 |
| VVC | `vvc1`, `vvi1` | `vvcC` | no types |
| Motion JPEG | `mjpg`, `jpeg`, `mp4v` | `jpgC`, `esds` | `codec/mjpeg` and `av.MJPEG` exist and are not wired into MP4 |
| ProRes | `apch`, `apcn`, `apcs`, `apco`, `ap4h`, `ap4x` | no config box | no types |

Audio:

| Codec | Sample entry | Config | Today |
| --- | --- | --- | --- |
| AAC, including HE-AAC and xHE-AAC | `mp4a` | `esds` | the demuxer passes `DecConfig` to `aacparser`. There is no separate USAC parser |
| AC-3, E-AC-3, AC-4 | `ac-3`, `ec-3`, `ac-4` | `dac3`, `dec3`, `dac4` | no types |
| Opus | `Opus` | `dOps` | `codec/opusparser` and the `fmp4io` writer exist. `format/mp4` does not read or write Opus |
| FLAC | `fLaC` | `dfLa` | no types |
| ALAC | `alac` | `alac` | no types |
| PCM and older sound entries | `lpcm`, `twos`, `sowt`, `in24`, `in32`, `fl32`, `fl64`, `ima4`, `.mp3` | `wave`, `frma`, `chan` | no types |
| G.711 | `alaw`, `ulaw` | no config box | on `master`, only 8 kHz, mono, with a per-sample `stsz` |
| MPEG-H, IAMF | `mha1`, `mha2`, `mhm1`, `mhm2`, `iamf` | `mhaC`, `iacb` | no types |

Subtitles and timed events stay out of the first repairs: `wvtt`, `stpp`, `tx3g`, `text`, `evte`, `tmcd`, `mebx`. Encrypted tracks use `encv` / `enca` plus `sinf`, `frma`, `schm`, `schi`, `tenc`, `pssh`, `senc`, `saiz`, and `saio`. Decryption is not added to `vdk`. Recovery only needs to recognize `encv` / `enca` and tell the product the track is encrypted.

The first library changes cover the walk, the sample tables, HEVC, `avc3`, Opus, fragments, and the edit list. Dolby Vision, ProRes, VVC, AC-3, FLAC, ALAC, and the subtitle boxes wait until a damaged file of that kind shows up.

## Additive API

New names. Existing `Demuxer.Streams`, `ReadPacket`, `SeekToTime`, `Muxer.WriteHeader`, `WritePacket`, `WriteTrailer`, `Handler`, `mp4f.SetG711`, and the `fmp4` writers stay as they are and do not call the new functions. A caller that never touches the new names gets the same bytes and the same errors.

### File walk

File `format/mp4/mp4io/scan.go`.

```go
type BoxSpan struct {
    Offset     int64
    Size       int64
    HeaderSize int
    Tag        Tag
    SizeIsEOF  bool // header size was 0; Size is the rest of the file
    Truncated  bool // declared Size extends past fileSize
    HeaderOnly bool // fewer than 8 bytes left, or the 8 largesize bytes are missing
}

func ScanBoxes(r io.ReaderAt, fileSize int64) ([]BoxSpan, error)
```

The function reads top-level headers only. An `mdat` body is not loaded. Size `0` means the rest of the file and sets `SizeIsEOF`. Size `1` reads the 64-bit length when those 8 bytes are present. There is no 5 MiB cap. An error from `ReaderAt` is returned. A short tail yields a final `BoxSpan` with `HeaderOnly` and a nil error. `ReadFileAtoms` keeps today's cap and today's size-`0` loop, so the streaming `Demuxer` keeps calling it as it does now.

### A truncated table

File `format/mp4/mp4io/prefix.go`.

```go
func (self *TimeToSample) UnmarshalPrefix(b []byte, offset int) (n int, truncated bool, err error)
func (self *SampleToChunk) UnmarshalPrefix(b []byte, offset int) (n int, truncated bool, err error)
func (self *SampleSize) UnmarshalPrefix(b []byte, offset int) (n int, truncated bool, err error)
func (self *ChunkOffset) UnmarshalPrefix(b []byte, offset int) (n int, truncated bool, err error)
func (self *SyncSample) UnmarshalPrefix(b []byte, offset int) (n int, truncated bool, err error)
func (self *CompositionOffset) UnmarshalPrefix(b []byte, offset int) (n int, truncated bool, err error)
func (self *FileType) UnmarshalPrefix(b []byte, offset int) (n int, truncated bool, err error)
```

Each method fills the entries that fit entirely in `b`, and sets `truncated` when the declared entry count runs past the buffer. The existing `Unmarshal` still returns `ParseError` on a short table. `Muxer` calls `Marshal`, not these methods.

For `ctts` version 1, the prefix method writes the signed offset into a new entry field `OffsetS int32` and sets `HasOffsetS`. The old `Offset uint32` is filled by the prefix method only for version 0. The strict `Unmarshal` keeps writing `Offset` as it does today.

### Samples, co64, and clipping

File `format/mp4/mp4io/co64.go`.

```go
const CO64 = Tag(0x636f3634)

type ChunkOffset64 struct {
    Version uint8
    Flags   uint32
    Entries []uint64
    AtomPos
}
```

`SampleTable.Unmarshal` still skips an unknown child, so `co64` does not land there by itself. Recovery calls `Unmarshal` on `ChunkOffset64` with the bytes from `ScanBoxes`.

File `format/mp4/samples.go`.

```go
type SampleRef struct {
    Offset  int64
    Size    uint32
    DTS     int64
    CTS     int64
    Key     bool
    Clipped bool
}

func SamplesFromTable(sample *mp4io.SampleTable, co64 *mp4io.ChunkOffset64) ([]SampleRef, error)

func ReadClipped(r io.ReaderAt, offset, want, fileSize int64) (data []byte, clipped bool, err error)
```

`SamplesFromTable` accepts `stco` and `co64`, a uniform `stsz`, and a size table. `ReadClipped` reads `min(want, fileSize-offset)` and sets `clipped` when fewer than `want` bytes remain. `Stream.readPacket` and `isSampleValid` stay unchanged, so today's demuxer still skips a uniform `stsz` and still skips `co64`.

### Version 1 movie headers

File `format/mp4/mp4io/version.go`.

```go
func ParseMovieHeader(b []byte) (version uint8, timescale uint32, duration uint64, nextTrackID uint32, err error)
func ParseTrackHeader(b []byte) (version uint8, trackID uint32, duration uint64, width, height float64, err error)
func ParseMediaHeader(b []byte) (version uint8, timescale uint32, duration uint64, language uint16, err error)
```

Both header versions. The existing `MovieHeader.Unmarshal`, `TrackHeader.Unmarshal`, and `MediaHeader.Unmarshal` stay 32-bit. `Demuxer.probe` still takes the `int32` timescale from the old `Unmarshal`.

### HEVC and the codecs already known, through a separate entry

In `format/mp4/mp4io/mp4io.go`, next to `GetAVC1Conf`:

```go
func (self *Track) GetHV1Conf() (conf *HV1Conf)
```

In `format/mp4/mp4io/atoms.go`. A new constant. The existing `HEV1` is not renamed: its value is already `hvc1`, and the muxer writes that value.

```go
const HEV1InBand = Tag(0x68657631) // 'hev1'
```

`HV1Desc` gains a `Format Tag` field. A zero `Format` still `Marshal`s as today's `hvc1`. `SampleDesc.Unmarshal` accepts both `HEV1` and `HEV1InBand` into the same `HV1Desc` and stores the fourcc in `Format`. A `hev1` track that used to sit in `Unknowns` then sits in `HV1Desc`. `Demuxer.probe` does not look at `HV1Desc`, so `Streams()` for an HEVC file still omits that track.

File `format/mp4/entries.go`.

```go
func CodecDataFromTrack(trak *mp4io.Track) (av.CodecData, error)
```

It builds `av.CodecData` as follows: `avc1` through `h264parser.NewCodecDataFromAVCDecoderConfRecord`, `hvc1` and `hev1` through `h265parser.NewCodecDataFromAVCDecoderConfRecord`, `mp4a` through `aacparser.NewCodecDataFromMPEG4AudioConfigBytes`, and `alaw` / `ulaw` under the same limits as `g711CodecData` (8 kHz, mono, per-sample `stsz`). `avc3` with no `avcC` returns `ErrInBandConfig`, and the product scans `mdat` for the SPS itself. `encv` and `enca` return `ErrEncrypted`. Opus, AV1, VP9, and AC-3 are unknown to this method at first and return `ErrUnsupportedSample`. `probe` does not call it.

### A fragment

File `format/mp4/frag.go`.

```go
func SamplesFromFrag(moof []byte, moofOffset int64, trex *mp4io.TrackExtend) ([]SampleRef, error)
```

It reads `trun` the way `fmp4io` does: the box flags decide which fields every sample has, and composition time is signed when version is greater than 0. Missing duration, size, and flags come from `tfhd`, then from `trex`. A `trun` cut off at the end returns the `SampleRef` values already built and `io.ErrUnexpectedEOF`. `mp4io.TrackFragRun.Unmarshal` stays as it is. The `fmp4` writer stays as it is.

### The edit list

File `format/mp4/mp4io/elst.go`.

```go
type Edit struct {
    Duration   uint64
    MediaTime  int64
    MediaRate  int16
}

func ParseEditList(b []byte) (version uint8, edits []Edit, err error)
```

It reads `elst` version 0 and version 1. The `format/mp4` muxer writes no edit list. The fixed byte block in `mp4f.buildEdts` stays as it is.

## What stays in mp4-recovery-tools

The library returns the tree, the tables, and the sample bytes. The product decides which file to write.

Only the product owns:

- Repair policy: cut the tail, drop a track, trust `stts` or trust the bytes actually in `mdat`, and where to start when `moov` is gone.
- The scan of NAL units in a raw `mdat` when the tables are missing. `h264parser.ParseSliceHeaderFromNALU` and `h265parser.ParseSliceHeaderFromNALU` already split one unit. The loop over the file, the rule for "this is still a frame", and the report text live in the product.
- The `ftyp` brands (`isom`, `iso2`, `mp41`, `avc1`), moving `moov` to the front, and rewriting `hev1` as `hvc1` in the output file.
- How to apply `elst`: shift the start, or drop an empty edit. The library parses the box. The product chooses the rule.
- The report of what was kept and what was lost.
- The HTTP upload, the `mp4recover repair` command, and the macOS, Windows, and Linux windows.
- Refusing an encrypted track, with no decryption step.
- Subtitles, Dolby Vision, ProRes, VVC, AC-3, FLAC, and ALAC. Their boxes are named above so they are not forgotten. Until a damaged file of that kind appears, they are not added to `vdk`.

`vdk` does not gain a CLI, HTTP handlers, report templates, or a rule for "this file plays".

The first pull requests leave behavior that streaming already observes:

- The `5242880` cap in `ReadFileAtoms`.
- `TrackFragRun.Unmarshal` and its panic on a short `trun`.
- `Stream.isSampleValid` for a uniform `stsz`.
- `Muxer.WriteTrailer`, including `NextTrackId` equal to 2 and the missing `ftyp`.
- The `format/mp4m` and `format/fmp4` trees.

Lifting the 5 MiB cap changes `Demuxer.Streams` for every file with a large `mdat`: today that call errors, and after the change it succeeds. That is its own pull request, with a comparison on a small H.264/AAC file. It is not one of the items below.

## First pull requests to deepch/vdk

Each item is one pull request from `master`. It adds files and symbols that the current muxer and demuxer do not call.

1. `ScanBoxes` and `BoxSpan` in `format/mp4/mp4io/scan.go`, with tests for size `0`, largesize, a truncated `mdat`, a short header, and `moov` after a large `mdat`. Leave `ReadFileAtoms` unchanged.
2. `UnmarshalPrefix` for `stts`, `stsc`, `stsz`, `stco`, `stss`, `ctts`, and `ftyp` in `format/mp4/mp4io/prefix.go`. Leave the strict `Unmarshal` unchanged. For `ctts` version 1, fill the new `OffsetS`.
3. `ChunkOffset64` in `format/mp4/mp4io/co64.go`, plus `SamplesFromTable` and `ReadClipped` in `format/mp4/samples.go`. Handle a uniform `stsz` here. Leave `readPacket` unchanged.
4. `ParseMovieHeader`, `ParseTrackHeader`, and `ParseMediaHeader` in `format/mp4/mp4io/version.go` for version 0 and version 1. Leave the old header `Unmarshal` methods unchanged.
5. Constant `HEV1InBand`, `HV1Desc.Format` that still writes today's bytes when zero, `Track.GetHV1Conf`, and `CodecDataFromTrack` for `avc1`, `hvc1`, `hev1`, `mp4a`, `alaw`, and `ulaw`, plus `ErrInBandConfig`, `ErrEncrypted`, and `ErrUnsupportedSample`. Leave `Demuxer.probe` unchanged.
6. `SamplesFromFrag` in `format/mp4/frag.go`, using the `fmp4io` flag rule. Leave `mp4io.TrackFragRun.Unmarshal` and the `fmp4` writer unchanged.
7. `ParseEditList` in `format/mp4/mp4io/elst.go`. Leave the `edts` bytes inside `mp4f` unchanged.
8. Extend `CodecDataFromTrack` with `avc3` (`ErrInBandConfig` when `avcC` is missing) and Opus: a new function reads `dOps`, and `opusparser.NewCodecData` builds the codec. The `fmp4` muxer that already writes Opus does not call that function.
