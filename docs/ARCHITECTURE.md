# Architecture of mp4-recovery-tools

This document specifies the program so later changes can be written from it. It is the architecture. The repair engine, the HTTP service, and the desktop app are not implemented here.

Repository: `github.com/deepch/mp4-recovery-tools`. License: MIT. This document does not change `README.md` or `LICENSE`.

## Decisions already made

The product recovers the maximum playable video and audio from a broken MP4 and reports what was saved. A truncated file is not presented as complete.

One engine, three fronts:

| Front | How people use it |
| --- | --- |
| HTTP service | The main product. It will later sit on a domain. This document does not choose the domain. |
| macOS, Windows, Linux | A window with a Browse button. |
| CLI | `mp4recover repair input.mp4 -o output.mp4` |

The container is read and written through the module `github.com/deepch/vdk`, packages `format/mp4` and `format/mp4/mp4io`. The repair binary does not import `format/mp4f` or `format/mp4m`. Fragments are read with the existing `mp4io.MovieFrag` type. `format/mp4m` is a copy of `format/mp4` without HEVC and with the same Go package name `mp4`. Streaming servers keep calling the existing vdk functions. This document does not edit the vdk tree.

Documents are in English. Package names, type names, flags, and API sketches are in English.

The vdk tree checked on this machine is `/Users/deepweb/Desktop/work/src/github.com/deepch/vdk`, commit `dc22c36964d28a8c83f5781b3ac7b74d7000ae68`. That checkout is 114 commits behind `origin/master` and contains uncommitted files. The vdk facts below were read from that commit. Before editing vdk, read the current `origin/master`. Development does not use the dirty tree.

On the machine where this document was written, `go version` prints `go1.27.4`. The task named Go 1.26.0 for the vdk tree. That tree's `go.mod` says `go 1.18`. This module sets `go 1.26`, which both 1.26 and 1.27.4 can compile.

## Goals

1. Accept a file that still looks like ISO BMFF (MP4) when box sizes and offsets are wrong, when `moov` is truncated or missing, and when `mdat` is cut.
2. Build a new progressive MP4 in which every kept sample lies inside `mdat`, and `stts`, `stsc`, `stsz`, `stco`/`co64`, and `stss` describe exactly those bytes.
3. Return a report: media bytes kept, a duration estimate, tracks, and warnings. When the tail was cut or the duration was invented, the report says so.
4. Give the same engine to the service, the CLI, and the desktop window.
5. Tell "this is not an MP4" apart from "this is an MP4, and nothing playable is left".

A successful repair is a file that passes `internal/check`, plus a report. Success does not mean every byte of the original file was kept.

## Non-goals

- Repair of a bare elementary stream (Annex B, ADTS, IVF) with no ISO BMFF box. That file is the error `not_mp4`.
- Decryption. Boxes `sinf`, `tenc`, `senc`, and `pssh`, and sample entries `encv` / `enca`, are detected. The program does not accept a key.
- Media that lives elsewhere through `dref`. A track whose `url` does not point at this file (the self-reference flag `0x000001` is absent) is dropped with the warning `external_data`.
- Subtitles, chapters, timed metadata, HEIF/HEIC/AVIF, and C2PA. Those boxes stay in the tree as raw nodes and are not copied into the output.
- Transcoding. Sample bytes are copied. The codec is not re-encoded.
- Choosing a domain, accounts, payment, or a queue across machines. One process, local disk.
- Editing `docs/REPAIR-SCENARIOS.md`, `docs/LIBRARY-GAP.md`, `docs/PRODUCT.md`, or `web/preview`. Other tasks own those files. The product UI lives in `web/ui` and does not import `web/preview`.

## Pipeline

```text
identify → boxtree → salvage → rebuild → remux → check → report
```

The engine input is a file on disk, not a stream of unknown length. HTTP first reads the upload into a temporary file. The CLI and the desktop open a path. All three then call one function:

```go
// internal/repair
func Run(ctx context.Context, in Input, dst io.WriteSeeker) (report.Report, error)

type Input struct {
    R    io.ReaderAt
    Size int64
    Name string // base name for the report and the download name; may be empty
}
```

`dst` is a file that supports `Seek`, because the `mdat` size is known only after the samples are written. The whole input is not held in memory: `mdat` is read in windows.

An engine error has a code. HTTP, the CLI, and the window show that code. The contract is the code, not the text of `err.Error()`.

```go
// internal/report
type CodeError struct {
    Code string
    Err  error
}

func (e *CodeError) Error() string { return e.Code + ": " + e.Err.Error() }
func (e *CodeError) Unwrap() error { return e.Err }
```

Failure codes for which the output file is not published (the temporary `dst` is removed):

| Code | When |
| --- | --- |
| `not_mp4` | There is no ISO BMFF signature. |
| `nothing_kept` | There is no complete sample of a supported codec. |
| `encrypted` | The only tracks are encrypted. |
| `inconsistent_output` | `internal/check` rejected the file that was built. |
| `file_too_large` | A sample offset in the output does not fit in `stco` (`> 0xFFFFFFFF`). Until vdk has `co64`, this is a failure. A silent `stco` with a truncated offset is not written. |
| `canceled` | `ctx` ended. |

Warnings may already have been collected. They are attached to `CodeError` only when the caller kept a partial report. On failure, public HTTP and the CLI return no file body. The failure JSON contains `error.code` and the warnings gathered so far (field `warnings`, an array, possibly empty).

### 1. identify

Package `internal/identify`. It does not call vdk.

`format/mp4.Handler` looks only at bytes `[4:8]` and compares them with `moov`, `ftyp`, `free`, `mdat`, and `moof`. That is too little: `ftyp` may not be first, the header may be the long form (`size == 1`), and a file shorter than 8 bytes makes that look undefined. Our sniffer reads up to 1 MiB and looks for a box header.

A header is plausible when:

- 8 bytes are available at offset `off`;
- the fourcc bytes are all in `0x20..0x7E`;
- `size` is the `uint32` in the first four bytes, and one of the following holds: `size == 0` (the box runs to the end of the file), `size == 1` and the next 8 bytes are a `largesize >= 16`, or `size >= 8`.

The file is an MP4 when the first 1 MiB contains at least one plausible header whose fourcc is in the top-level set:

```text
ftyp styp moov moof mdat free skip wide uuid sidx mfra pdin meta emsg prft
```

The file is also an MP4 when the first 8 bytes are a plausible box, even if that fourcc is not in the set. That keeps a rare but real top-level box the sniffer does not know yet. If, in the same first 1 MiB, no known fourcc appears and the size chain from the start of the file breaks on the first box, the result is `not_mp4`.

Foreign signatures at the start of the file are `not_mp4` immediately, with no further box search:

| Signature | Format |
| --- | --- |
| `1A 45 DF A3` | Matroska / WebM |
| `FF D8 FF` | JPEG |
| `89 50 4E 47` | PNG |
| `47` at every 188th byte in the first 188×4 bytes | MPEG-TS |
| `OggS`, `RIFF`, `FLV`, `ID3` | not MP4 |

An `ftyp` whose major brand is `qt  ` takes the same path as `isom`. QuickTime is the same container for this program. The brand does not get its own warning.

Result:

```go
type Kind string

const (
    KindProgressive Kind = "progressive"
    KindFragmented  Kind = "fragmented" // a moof, styp, or mvex was seen
    KindUnknown     Kind = "unknown"    // boxes exist; moov/moof are not classified yet
)

type Sniff struct {
    Kind Kind
}
```

The full walk may correct the `fragmented` class. The sniffer exists so the service can reject a file before enqueueing a job.

### 2. boxtree

Package `internal/boxtree`. The walk is ours. `mp4io.ReadFileAtoms` is not called.

On commit `dc22c36` that function is the wrong tool for a broken file:

- any box larger than 5 MiB (`5242880`) stops the read with an error;
- the demuxer returns on any `ReadFileAtoms` error and does not look at a `moov` already read;
- `size == 0` and `size == 1` (64-bit size) are not parsed;
- an error in a child box inside `moov` aborts `Unmarshal` of the whole box;
- payload is not separated from the header: a large box is read in full when it is `moov` or `moof`.

The walk has these rules. It does not stop at the first broken box. The error is recorded on the smallest box that failed. The position is stored on the node. The `mdat` body is not read into memory.

```go
type Node struct {
    FourCC    [4]byte
    Offset    int64  // first byte of the header
    Declared  int64  // size from the header; for size==0, bytes until the parent or the file ends
    HeaderLen int    // 8 or 16
    Actual    int64  // bytes actually present, including the header
    Truncated bool
    Err       string // empty when the header was accepted
    Children  []*Node
}

type Tree struct {
    Root     []*Node
    Moov     *Node
    Mdat     []*Node
    Moof     []*Node
    Warnings []report.Warning
}
```

Top-level algorithm. The parent is the whole file `[0, Size)`:

1. Depth greater than 32, or more than 10000 boxes at one level: the node gets `Err = "box_too_deep"`, warning `box_too_deep`, and the walk does not descend. A real movie fits in about fifteen levels. The sibling cap stops one level from being read without bound.
2. Read the header. An implausible header at the top level: move forward 1 byte and keep searching. Warning `resync` is written once per hole. `offset` is the first byte of the hole, not every discarded byte. Inside `moov`, `trak`, `mdia`, `minf`, `stbl`, `dinf`, `edts`, `mvex`, `moof`, `traf`, and `udta`, a bad child header does not end the parent. The walk moves forward 1 byte and accepts the next header only when it is a known child of that container and its declared size lands on the next header or on the end of the parent. The warning names the first byte of the hole and the gap length. A size that still fits the parent but lands inside the next child is cut back to that child, warning `bad_box_size`. A declared size above 5242880 is not damage by itself. `mdat`, sample bytes, and boxes that are not containers are not scanned for a fourcc.
3. `size == 1`: the header is 16 bytes and the size comes from `largesize`. `largesize < 16` is `bad_box_size`.
4. `size == 0` is allowed only when the bytes through the end of the parent do not themselves look like a header. Otherwise `bad_box_size`, and the top level resynchronizes.
5. When the declared end runs past the parent or past EOF, first scan the bytes of this box that are actually present, and only at the top level. Look for a plausible header with fourcc `ftyp`, `moov`, `moof`, `mdat`, `free`, or `sidx`. A candidate counts when its own size is at least the header length and either it ends exactly at EOF or the next bytes are another plausible header. The first such candidate ends the current box: `bad_box_size`, and the walk continues at the candidate. No candidate: the box is cut at the available bytes, `Truncated = true`, same warning. For `mdat`, also add `truncated_mdat`. Inside a healthy box whose declared end lies in the file, media bytes are not scanned for a fourcc. A chance `moov` string inside a frame must not split `mdat`.
6. Containers we descend into: `moov`, `trak`, `mdia`, `minf`, `stbl`, `dinf`, `edts`, `mvex`, `moof`, `traf`, `udta`. `free` and `skip` are descended only when the body starts with a box header that fits inside the parent, so a nest of them hits the depth limit. Children of a container are parsed even when one child is broken. Every other fourcc is a leaf. A leaf body is not read, except for the typed parse below. Step 5 does not search `mdat` or a leaf for a sibling fourcc. A container whose child header is broken is searched one byte at a time, and only a known child of that container is accepted.
7. `mdat` and `wide` are leaves with a span. `free` and `skip` keep a span too. Their body is not read as media. Padding that does not start with a box stays a leaf.
8. `uuid` is a leaf. The 16-byte UUID is read into the node (it is not media) so encryption can be recognized and C2PA can be left behind. The rest is not read.

A second pass parses typed boxes only when `Truncated == false` and `Actual == Declared`:

- a complete `moov` goes to `(*mp4io.Movie).Unmarshal(boxBytes, int(boxOffset))`;
- a complete `moof` goes to `(*mp4io.MovieFrag).Unmarshal(boxBytes, int(boxOffset))`.

On the tree that was read, the signature is `Unmarshal(b []byte, offset int) (n int, err error)`. `b` is the whole box, header included.

A failed `Unmarshal` does not fail the file. The tree node stays. The warning is `moov_truncated` or `fragment_truncated`. Samples are then found by the scanner, not by the tables.

`moov` and `moof` are usually small and are held in memory in full. `mdat` is never passed to `Unmarshal`.

### 3. salvage

Package `internal/salvage`. The output is tracks of samples in decode order, plus `av.CodecData` for the codecs we can write.

```go
type Sample struct {
    Track          int
    DecodeTime     time.Duration // 0 when the file had no time
    CompositionOff time.Duration
    Duration       time.Duration // 0 when unknown
    Keyframe       bool
    TimeKnown      bool
    Data           []byte // already in the form written to MP4: AVCC for AVC/HEVC, a raw AAC frame without ADTS
}

type Track struct {
    Kind    string // "video" or "audio"
    Codec   av.CodecData
    FourCC  string // "avc1", "hvc1", "mp4a"
    Samples []Sample
    Dropped int
}

type Media struct {
    Tracks   []Track
    Warnings []report.Warning
}
```

Decision order for each `trak`:

1. Encrypted (`encv`, `enca`, a child `sinf`, or a `pssh` or `senc` that belongs to this track): samples are not copied, warning `encrypted`. The original codec from `frma` is written in the warning `detail`. It is not written into the output as if the bytes were clear.
2. `dref` is not self-contained: `external_data`, the track is empty.
3. The sample entry is not in the list below: `codec_unsupported`, with the fourcc in `detail`. The track is empty. A foreign sample entry is not disguised as `avc1`.
4. Tables `stsc`, `stsz` (constant size or a table), and `stco` or `co64` agree, and `stts`, `stss`, and `ctts` agree when they are present: table mode.
5. Otherwise: scanner mode over the `mdat` body.

Table consistency: each sample gets a half-open range `[offset, offset+size)`. The sample is kept only when the range lies entirely inside some `mdat` and entirely inside `Input.Size`. Otherwise the sample counts in `Dropped`, with warning `sample_out_of_range` once per track, and the count in `samples_dropped`. When the `stsz` sum and the `mdat` length disagree but some ranges still lie inside, the good samples stay, with warning `sample_table_inconsistent`.

`stts` is converted to time with the track timescale from `mdhd`. No `stts` means `TimeKnown = false`. A video keyframe comes from `stss`. Numbers in the file are 1-based, and only kept samples are listed. No `stss` means a keyframe is set where the parser found an IDR (AVC, NAL type 5) or an IRAP (HEVC, types 16–21). If no keyframe remains, the video track is empty and the code is `no_keyframe`. `param_sets_missing` is not used for that case. It means only that SPS/PPS or VPS/SPS/PPS are missing.

Scanner mode also runs when `moov` is absent or `Unmarshal` failed. One `mdat`, or several in file order, is then split by the heuristic below.

AVC, when the first 64 KiB of the body contains a start code `00 00 01` or `00 00 00 01`: split with `h264parser.SplitNALUs` in 1 MiB windows with a 4-byte overlap, and do not break a NAL on a window boundary. Otherwise the NAL length is 4 bytes, matching `LengthSizeMinusOne = 3` in `NewCodecDataFromSPSAndPPS`. If three plausible NALs in a row are not found, try length 2, then length 1. A NAL is plausible when `forbidden_zero_bit` is 0 and the length is from 1 to 2 MiB. A length that runs past EOF is a cut tail: the NAL is dropped, warning `truncated_mdat`, and the scanner stops.

AVC NAL types used by repair: 7 SPS, 8 PPS, 5 IDR, 1 non-IDR slice, 9 AUD. SPS and PPS are lifted into `avcC` through `h264parser.NewCodecDataFromSPSAndPPS`. They are not placed in samples. Missing SPS or missing PPS leaves the video empty, warning `param_sets_missing`.

A sample in scanner mode is one access unit. The boundary is an AUD (type 9), or the next VCL when there is no AUD. A VCL without an AUD becomes its own sample. That can split an access unit, warning `access_unit_split` once. Time is unknown in this mode.

HEVC uses the same rule through `h265parser.SplitNALUs` and `h265parser.NewCodecDataFromVPSAndSPSAndPPS`. VPS (type 32), SPS (33), and PPS (34) are required. A keyframe is an IRAP, types 16–21. On `CodecData` the configuration method is named `AVCDecoderConfRecordBytes` even for HEVC. The writer takes those bytes and puts them in `hvcC`. vdk has no method named `HVCDecoderConfRecordBytes`.

AAC: when the body contains ADTS (syncword `0xFFF`), frames are cut with `aacparser.ParseADTSHeader`. The sample payload has no header. The first frame's configuration goes to `aacparser.NewCodecDataFromMPEG4AudioConfig`. A later frame with a different configuration stops the track, warning `aac_config_changed`, and the frames already accepted stay. Neither ADTS nor `esds` means `aac_config_missing` and empty audio.

When the tables are intact, `SplitNALUs` is called on the bytes of one sample, not on the whole `mdat`. Start codes inside a table sample are rewritten as 4-byte lengths. ADTS inside a table AAC sample is stripped.

A track with no kept sample is omitted from the output and from `tracks` in the report. Its warning stays in the report.

A fragmented file (`moof` and the `mdat` that follows it): a sample is taken from `trun` only when `moof` was parsed by `Unmarshal` and the sample bytes lie entirely in the paired `mdat`. The offset base is computed as follows. When `base-data-offset` is set (`tfhd` flag `0x01`), the base is that field. Otherwise the base of the first `traf` in the `moof` is the start of the `moof`, including when default-base-is-moof (`0x020000`) is set. The base of the next `traf` is the end of the previous data. The signed `data_offset` from `trun` is added to the base when `trun` has flag `0x01`. When that flag is absent, the first sample starts at the base and later samples follow contiguously. A range that does not fit in the paired `mdat` drops the whole fragment: warning `fragment_truncated`, and earlier complete fragments stay. Parsed fragments are joined into one progressive track in file order. Warning `fragmented_flattened` is always set when the input had at least one `moof`.

Several `mdat` boxes in a progressive file are one byte stream in file order. Table offsets are already absolute.

A sample `Duration` comes from `stts` when that table exists and the sample was kept. Otherwise it is 0 until the rebuild step.

### 4. rebuild

Package `internal/rebuild`. Durations that were not in the input are filled here. The writer receives `Sample.Duration` values that are already set, and the report flags.

Time rules:

- Video is written on timescale 90000. Audio is written on the timescale equal to the sample rate from `CodecData`.
- When a sample has `TimeKnown` and `Duration > 0`, those values are kept. Decode order is made non-decreasing: a negative delta is replaced with 0, warning `duration_estimated`.
- When time is missing, video gets 3000 ticks (30 frames per second). AAC gets the frame duration from the configuration (`1024` samples for AAC-LC, whatever ADTS or `esds` returned). `duration_estimated = true`, warning `duration_estimated`.
- `CodecData.PacketDuration` for H.264 is not called when `FPS() == 0`. An SPS often has no timing, and on commit `dc22c36` that function can divide by zero. The 30 frame per second estimate is set by rebuild itself.
- Track duration is the sum of the durations of the kept samples. That is the length of what was saved, not the length of the original file.
- The last sample does not keep a zero duration. When it has none, it receives the median of the previous non-zero durations on that track, or the default step above.

`truncated = true` when any of the following happened: `Truncated` on any node, `truncated_mdat`, `sample_out_of_range`, `fragment_truncated`, `moov_missing`, or an input size smaller than the sum of the declared sizes of the top-level boxes. `moov_missing` is set when there is no `moov` node.

The two flags are independent. A complete file that was rewritten has `truncated = false` and `duration_estimated = false`.

### 5. remux

Package `internal/remux`. The output is one progressive MP4: `ftyp`, then `mdat`, then `moov`. Fragments are not written.

`ftyp`: major brand `isom`, or `mp42` when the progressive input major is `mp42`. Minor version `0x200`. Compatible brands `isom`, `iso2`, `mp41`, plus `avc1` only when an AVC track survives. `avc1` is not copied when the surviving video is HEVC or only audio remains. `iso5`, `iso6`, and `dash` are not copied onto the progressive file. The major becomes `isom`, and warning `brand_substituted` names the old brand and `isom`.

The box order inside `moov` matches what `format/mp4.Muxer` builds on commit `dc22c36`, so a short file stays recognizable to the existing demuxer:

- `mvhd` with matrix `{0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000}`, timescale `10000`, duration equal to the maximum track in that scale;
- for each track, `trak` / `tkhd` (flags `0x0003`, enabled and in movie) / `mdia` / `mdhd` / `hdlr` (`vide` or `soun`) / `minf` / `stbl`;
- `stsd`: AVC is `avc1` and `avcC` from `CodecData.AVCDecoderConfRecordBytes()`; HEVC is `hvc1` and `hvcC` from the same method on `h265parser.CodecData`; AAC is `mp4a` and `esds` from `MPEG4AudioConfigBytes()`; G.711 is `ulaw` or `alaw` with the raw sample bytes and no `esds`;
- `stts`, `stsc` (one sample per chunk, `samples_per_chunk = 1`), `stsz`, `stco` or `co64`, and for video `stss` and `ctts`;
- `dref` / `url` with the self-reference flag `0x000001`.

`mp4.Muxer` is not used on the production path. On the same commit it has three properties that hurt repair and that streaming must keep:

- `WriteHeader` writes `mdat` immediately and does not write `ftyp`;
- a sample duration is the difference of neighboring `Time` values, and the last packet in `WriteTrailer` is written with duration 0; the writer ignores `Packet.Duration`;
- the `mdat` size is patched at the start as a `uint32`. A file whose position does not fit in 32 bits is corrupted quietly. Chunk offsets are also `uint32` (`stco`).

So `internal/remux` writes the bytes itself and calls constructors and `Marshal` on these `mp4io` types: `FileType`, `Movie`, `MovieHeader`, `Track`, `TrackHeader`, `Media`, `MediaHeader`, `HandlerRefer`, `MediaInfo`, `SampleTable`, `SampleDesc`, `AVC1Desc`, `AVC1Conf`, `HV1Desc`, `HV1Conf`, `MP4ADesc`, `ElemStreamDesc`, `TimeToSample`, `SampleToChunk`, `SampleSize`, `ChunkOffset`, `SyncSample`, `CompositionOffset`, `DataInfo`, `DataRefer`, `DataReferUrl`. Those types already exist. A missing box type is not given a private layout in this repository. It is added in vdk, or repair fails closed until it exists.

`co64` is missing on the tree that was read. Until that type exists, any sample offset `> 0xFFFFFFFF` is the failure `file_too_large`. Adding `co64` is an additive change in vdk.

The sample body is written into `mdat` as it is. The `mdat` size is a `uint32` when the whole box is `< 2^32`. Otherwise the failure is `file_too_large`, until vdk can write a 64-bit size of a top-level box through a separate function. The default upload limit is 2 GiB so the output, including headers, stays inside 32 bits.

After writing, `dst` is seeked to the start and passed to `internal/check`.

A test against `mp4.Muxer` stays on a short clip (more than one frame, file smaller than 5 MiB): the fourcc set and the sample count match. A difference in `ftyp` and in the last sample duration is expected in that test and is checked on its own: our file contains `ftyp`, and the last sample has a non-zero duration.

### 6. check

Package `internal/check`. It reads the output with the same `boxtree` in strict mode: resynchronization is forbidden, and any `bad_box_size` is the error `inconsistent_output`. Then:

- there is an `ftyp`, exactly one `mdat`, exactly one `moov`, and no `moof`;
- every sample of every track lies inside `mdat`;
- the `stsz` sum equals the number of sample bytes;
- `stco` is monotonic and points at those bytes;
- `stss` refers only to sample numbers that exist (numbers in the file start at 1, as in ISO BMFF);
- the `mvhd` duration equals the maximum track in the `mvhd` timescale;
- video has at least one `stss` entry;
- the file is not empty: at least one sample.

The check does not decode pixels and does not call `mp4.Demuxer`. On commit `dc22c36` the demuxer does not read HEVC, and it fails on an `mdat` larger than 5 MiB.

A failed check deletes the output. The caller receives `inconsistent_output`. This is the main guard against a file that only looks repaired.

### 7. report

Package `internal/report`.

```go
type Report struct {
    InputBytes         int64         `json:"input_bytes"`
    OutputBytes        int64         `json:"output_bytes"`
    BytesKept          int64         `json:"bytes_kept"`
    DurationEstimateMs int64         `json:"duration_estimate_ms"`
    DurationEstimated  bool          `json:"duration_estimated"`
    Truncated          bool          `json:"truncated"`
    Tracks             []TrackReport `json:"tracks"`
    Warnings           []Warning     `json:"warnings"`
}

type TrackReport struct {
    ID             int    `json:"id"` // from 1, in output-file order
    Kind           string `json:"kind"`
    Codec          string `json:"codec"`
    SamplesKept    int    `json:"samples_kept"`
    SamplesDropped int    `json:"samples_dropped"`
    Timescale      int    `json:"timescale"`
    DurationMs     int64  `json:"duration_ms"`
}

type Warning struct {
    Code   string `json:"code"`
    Offset int64  `json:"offset,omitempty"`
    Detail string `json:"detail,omitempty"`
}
```

`bytes_kept` is the sum of the lengths of the samples copied into the new `mdat`. `output_bytes` is the size of the finished file, including `ftyp` and `moov`. `duration_estimate_ms` is the maximum `duration_ms` of the tracks. There is no field that says the original duration was recovered.

Closed list of v1 warning codes:

```text
moov_missing
moov_truncated
bad_box_size
resync
box_too_deep
sample_out_of_range
sample_table_inconsistent
truncated_mdat
param_sets_missing
no_keyframe
access_unit_split
duration_estimated
fragmented_flattened
fragment_truncated
encrypted
codec_unsupported
aac_config_missing
aac_config_changed
external_data
brand_missing
brand_truncated
brand_substituted
moov_duplicate
stts_bad
free_skip
tail_extra
avcc_built
```

A new code is added to this list in the same change that sets it. `code` is not a free-form string.

Human text for the CLI and `web/ui` is built only from these fields:

- `truncated == true` or `duration_estimated == true`: heading `Saved in part`.
- both flags false: heading `Saved`.
- the UI and the CLI do not contain the phrase `fully restored`.

Example report for a file whose `mdat` was cut and whose `moov` is still present. The numbers are illustrative:

```json
{
  "input_bytes": 40000000,
  "output_bytes": 12400000,
  "bytes_kept": 12350000,
  "duration_estimate_ms": 72000,
  "duration_estimated": false,
  "truncated": true,
  "tracks": [
    {
      "id": 1,
      "kind": "video",
      "codec": "avc1",
      "samples_kept": 1800,
      "samples_dropped": 40,
      "timescale": 90000,
      "duration_ms": 72000
    },
    {
      "id": 2,
      "kind": "audio",
      "codec": "mp4a",
      "samples_kept": 3400,
      "samples_dropped": 12,
      "timescale": 48000,
      "duration_ms": 72533
    }
  ],
  "warnings": [
    {"code": "truncated_mdat", "offset": 28000000},
    {"code": "sample_out_of_range"}
  ]
}
```

## Package layout

There is no dependency-injection framework. `main` wires objects by hand. `wire`, `fx`, and `dig` are not used.

```text
cmd/mp4recover/main.go            flags, calls internal/cli
cmd/mp4recover-svc/main.go        environment, calls internal/httpapi
cmd/mp4recover-desktop/main.go    build tag desktop, Wails window

internal/repair/repair.go         Run, stage order
internal/identify/identify.go
internal/boxtree/walk.go
internal/salvage/salvage.go
internal/rebuild/time.go
internal/remux/write.go
internal/check/check.go
internal/report/report.go
internal/scenario/damage.go       damage the synthetic seed for tests
internal/cli/cli.go
internal/job/store.go
internal/httpapi/server.go
internal/httpapi/static.go        //go:embed web/ui

web/ui/                           UI shared by the service and the desktop app
testdata/seed/make.sh             how to rebuild the seed with ffmpeg
testdata/seed/minimal.mp4         committed seed, one second, 16×16
```

`go test ./...` does not require the `desktop` tag and does not open a window. The package `cmd/mp4recover-desktop` is entirely under `//go:build desktop`.

The directory `web/preview` is not part of the build.

Module:

```go
module github.com/deepch/mp4-recovery-tools

go 1.26
```

vdk is required with a normal `require` of a pinned commit or tag from the public repository. A `replace` that points at a local path is not committed. A local link is a `go.work` next to the module. `go.work` is already in `.gitignore`.

```go
go 1.26

use .
use /Users/deepweb/Desktop/work/src/github.com/deepch/vdk
```

That `use` is valid only on a machine whose vdk tree is clean and matches the required commit. The dirty tree `dc22c36` is not used with `go.work`.

Logs go to stdout through `log/slog`. `MP4RECOVER_LOG=json` switches on the JSON handler. There is no config file.

## Which packages call vdk

| Package in this repo | vdk call |
| --- | --- |
| `identify` | none |
| `boxtree` | none during the header walk. A complete `moov`: `(*mp4io.Movie).Unmarshal`. A complete `moof`: `(*mp4io.MovieFrag).Unmarshal` |
| `salvage` | `h264parser.SplitNALUs`, `NewCodecDataFromSPSAndPPS`, `NewCodecDataFromAVCDecoderConfRecord`, `ParseSPS` when width is needed; `h265parser.SplitNALUs`, `NewCodecDataFromVPSAndSPSAndPPS`; `aacparser.ParseADTSHeader`, `ParseMPEG4AudioConfigBytes`, `NewCodecDataFromMPEG4AudioConfig`, `NewCodecDataFromMPEG4AudioConfigBytes` |
| `rebuild` | reads `SampleRate()` and `ChannelLayout()` on `av.AudioCodecData`. Does not call `PacketDuration` for video |
| `remux` | `Marshal` of the `mp4io` types listed in the remux section. `mp4.NewMuxer` only from the comparison test |
| `check` | none |
| `cli`, `httpapi`, `job` | none, only `repair.Run` |

`format/mp4.Demuxer` is not called on the input file. It needs a complete `moov`, it understands only `avcC` and AAC `esds`, and it drops the file when `ReadFileAtoms` hits a large `mdat`.

`format/mp4f` is not imported by the repair binary. `format/mse` imports it as the fragment writer for streaming. Fragments are read through `mp4io.MovieFrag`, which already lives in `format/mp4/mp4io`.

`format/mp4m` is not imported. It is a close copy of `format/mp4` without HEVC writing, and it uses the same Go package name `mp4`. Importing both in one file collides on that name. The line we use is `format/mp4`.

`format/fmp4` is not imported. It builds live fragments for servers. Repair output is a progressive file.

`av.Packet` is used in the test that feeds `mp4.Muxer`. The production path writes sample bytes from `salvage.Sample`.

## Boundary: what changes in vdk, what stays here

vdk remains the streaming library. Repair is a guest. Old functions keep their behavior. New behavior is added beside them.

In vdk, as separate changes, not in this repository:

1. A new atom reader next to `ReadFileAtoms`, with explicit options (`MaxBoxSize uint64`, where zero means no cap; do not read the `mdat` body). `ReadFileAtoms` keeps the 5 MiB cap and the abort on error. Servers keep calling the old function.
2. Header parsing of `size == 0` and `size == 1` inside the new reader. The old `Unmarshal` of boxes that servers write does not change its byte layout.
3. The `format/mp4` demuxer reads `hvc1` / `hev1` through the existing `h265parser`. An unknown sample entry skips the track and does not fail the file. Today a missing sample table returns an error for the whole file, and `Demuxer.Streams` keeps that contract. Skipping an unknown track is a new method, so the old streaming path still reports that error.
4. The muxer grows branches for `av.AV1` (`av01` + `av1C`) and Opus (`Opus` + `dOps`) in `newStream`. The `H264`, `H265`, and `AAC` branches do not change their bytes. An unsupported codec is still an error.
5. Box `co64` as a new type. `stco` is left as it is. A 64-bit size of the top-level `mdat` is a separate write function, not a replacement of the current `uint32` in `WriteTrailer`.
6. Tests sit next to the new functions. The bytes streaming already writes for H264/AAC stay green with no change to expected bytes.

Until items 4 and 5 exist, this repository does not write AV1, Opus, or files whose offsets need more than 32 bits. HEVC can be written now: `h265parser` and `mp4io.HV1Desc` exist on the tree that was read, and the production writer is ours.

This repository keeps the following even after vdk grows a tolerant reader:

- resynchronization when a size is wrong and the next fourcc has to be found;
- the NAL and ADTS scanner when `moov` is missing;
- the choice of which sample to drop;
- building a new `moov`, and refusing to present a cut file as complete;
- the report, HTTP, the CLI, and the window;
- refusing to decrypt.

`internal/boxtree` may later call the new vdk reader for a complete `moov`. Resynchronization, and the rule that the `mdat` body is not read, stay here until the vdk API promises them. The first repair version does not wait for that API.

Codec tiers:

| Tier | Codec | v1 behavior |
| --- | --- | --- |
| 1 | AVC (`avc1`, `avc3`) and AAC (`mp4a`) | Samples are written. |
| 1 | HEVC (`hvc1`, `hev1`) | Samples are written by our remux and `h265parser`. The vdk demuxer is not required for that. |
| 2 | AV1 (`av01`), Opus (`Opus`) | Warning `codec_unsupported`, the track is not written. They are enabled after the additive muxer change in vdk. |
| 3 | Anything else we do not parse in v1 (VVC, VP9, AC-3, FLAC, subtitles) | The same `codec_unsupported`. v1 does not add parsers for them. |

`avc3` and `hev1` (parameter sets in the bitstream, not only in the configuration) are accepted when SPS/PPS or VPS/SPS/PPS are found. The output always writes `avc1` or `hvc1` with the parameters in `avcC` / `hvcC`.

## Container rules

- The walk continues after a bad box. The error is stored on the smallest box that failed. The `mdat` body is not read during the walk.
- A fragment is a `moof` and the following `mdat`. An initialization is `ftyp` and `moov`. Joining fragments into one progressive file sets `fragmented_flattened`.
- Sample numbers in the file start at 1. The JSON report exposes the counts `samples_kept` and `samples_dropped`, not ISO sample numbers.
- Video codecs written by this tool are AVC, HEVC, and AV1. Audio codecs are AAC, and Opus after the vdk muxer can write it. Common Encryption is recognized from `encv` / `enca` and `sinf`. The bytes are not decrypted.
- An unknown fourcc stays a node. It does not fail the whole file.

`docs/LIBRARY-GAP.md` lists the vdk gaps against the boxes this program needs. This document does not repeat that box list. If the two texts disagree, this file wins for the package boundary, and `LIBRARY-GAP.md` wins for the box table, once that file exists.

## HTTP

Package `internal/httpapi`. The service serves both JSON and `web/ui` from one origin. There is no separate CORS setup in v1.

It listens on `MP4RECOVER_ADDR`, default `:8080`. TLS ends at the outer proxy when a domain exists. The process does not read certificates.

Environment limits:

| Variable | Default | Meaning |
| --- | --- | --- |
| `MP4RECOVER_ADDR` | `:8080` | Address for `Listen`. |
| `MP4RECOVER_DIR` | `$TMPDIR/mp4recover` | Job directory, mode `0700`. |
| `MP4RECOVER_MAX_BYTES` | `2147483648` (2 GiB) | Limit on the upload body and the input file. |
| `MP4RECOVER_WORKERS` | `1` | How many `repair.Run` calls run at once. Further jobs stay `queued`. |
| `MP4RECOVER_TTL` | `24h` | A job directory is deleted after this age. |
| `MP4RECOVER_SHUTDOWN` | `30s` | How long to wait for the current `Run` after SIGINT or SIGTERM. |
| `MP4RECOVER_ALLOW_LOCAL_PATH` | unset, which means `false` | Allow JSON `local_path`. The public service leaves this `false`. |

The request body is limited with `http.MaxBytesReader` to `MP4RECOVER_MAX_BYTES`.

### Routes

`GET /healthz` returns `200` and the text `ok`.

`GET /v1/meta`

```json
{"shell":"server","allow_local_path":false,"max_bytes":2147483648}
```

On the desktop, `shell` is `desktop` and `allow_local_path` is `true`.

`POST /v1/jobs`

Two shapes, one handler.

Browser: `multipart/form-data`, file field name `file`.

Desktop: `Content-Type: application/json`

```json
{"local_path":"/Users/me/Videos/broken.mp4"}
```

Responses:

| State | HTTP | Body |
| --- | --- | --- |
| File accepted, job created | 202 | `{"id":"job_<32 hex>","status":"queued"}` |
| No `file` field and no path | 400 | `{"error":{"code":"bad_request","message":"..."}}` |
| `local_path` while the flag is off | 400 | `code: local_path_disabled` |
| Path is not a regular file | 400 | `code: local_path_invalid` |
| Body ended early | 400 | `code: upload_incomplete` |
| Over the limit | 413 | `code: too_large` |
| `identify` returned `not_mp4` | 415 | `code: not_mp4` |

On 400, 413, and 415 no job is created and the temporary file is removed. The id is `job_` plus 16 random bytes in hex (`crypto/rand`).

`GET /v1/jobs/{id}` returns `200`

```json
{
  "id": "job_0123456789abcdef0123456789abcdef",
  "status": "succeeded",
  "filename": "clip.recovered.mp4",
  "report": {},
  "error": null,
  "warnings": []
}
```

`status` is `queued`, `running`, `succeeded`, or `failed`. Until the status is `succeeded`, `report` is `null`. On `failed`, `error` is `{"code":"...","message":"..."}`, `report` is `null`, and `warnings` is an array. An unknown id is `404` with `code: not_found`.

`GET /v1/jobs/{id}/output`

- `succeeded`: `200`, `Content-Type: video/mp4`, `Content-Disposition: attachment; filename="clip.recovered.mp4"`, file body;
- the job exists and is not yet `succeeded`: `409`, `code: not_ready`;
- no job: `404`.

Download name: the base name of the upload, directories stripped, characters outside `[A-Za-z0-9._-]` replaced with `_`, then the suffix `.recovered.mp4`. An empty name becomes `recovered.mp4`. The original extension is stripped once.

`POST /v1/jobs/{id}/save` with JSON `{"local_path":"/Users/me/Movies/clip.recovered.mp4"}` copies the finished file to that path. Only when `allow_local_path` is set. Otherwise `400` and `local_path_disabled`. The status must be `succeeded`, or the response is `409`. The directory of the path must exist. The file is opened with `O_CREATE|O_EXCL`. If it exists, `409` and `code: exists`.

`DELETE /v1/jobs/{id}` returns `204`. The job directory is removed. A second DELETE of an unknown id is `404`.

Errors always have this shape:

```json
{"error":{"code":"not_mp4","message":"no ISO BMFF box header in the first 1MiB"}}
```

`message` is short English for the log. The UI builds the user text from `code`.

### Job on disk

`internal/job`:

```text
$MP4RECOVER_DIR/<id>/input
$MP4RECOVER_DIR/<id>/output.mp4
$MP4RECOVER_DIR/<id>/report.json
$MP4RECOVER_DIR/<id>/state.json
```

`state.json` is written in full to a temporary file in the same directory and then renamed. A sweeper every 10 minutes deletes directories older than the TTL. On exit, the desktop deletes jobs created by that process. The same sweeper covers a crash.

The queue is an in-memory channel plus the directories on disk. After a restart, unfinished `queued` and `running` jobs become `failed` with `code: interrupted`. They are not resumed in silence: the process already stopped `Run`.

Canceling the upload HTTP connection before the body is complete yields `upload_incomplete` and creates no job. After `202`, a dropped client does not cancel the repair. Download is a separate request.

## CLI

Package `internal/cli`. Binary name `mp4recover`.

```text
mp4recover repair <input.mp4> -o <output.mp4>
mp4recover probe <input.mp4>
mp4recover version
```

`repair` flags:

| Flag | Required | Meaning |
| --- | --- | --- |
| `-o`, `--output` | yes | Where to write the MP4. |
| `--report` | no | Path of the JSON report. `-` means JSON on stdout and no human text. |
| `--force` | no | Allow overwrite of `-o` and of the `--report` file. |
| `--scan-limit` | no | How many bytes from the start to read while resynchronizing the top level. Default is the whole file. A smaller limit stops the `resync` search at the limit, and the tail counts as cut (`truncated`). |

`probe` only runs `identify` and `boxtree` and prints warnings. It does not write an output MP4. That is how a `not_mp4` rejection is checked without a repair.

Exit codes:

| Code | Case |
| --- | --- |
| 0 | The file was written. Warnings and `truncated: true` are still exit code 0. |
| 2 | Usage error: no `-o`, the file already exists without `--force`, or an extra argument. |
| 3 | `not_mp4`. For `probe` this is the only non-zero content code. |
| 4 | `nothing_kept`, or `encrypted` when no clear track remains. |
| 5 | `inconsistent_output`. |
| 6 | `file_too_large`, or the input is larger than `MP4RECOVER_MAX_BYTES` (the CLI uses the same variable, default 2 GiB). |
| 1 | Any other I/O error. |

Human text goes to stdout. JSON from `--report path` is written to the file, and the text stays on stdout. With `--report -`, stdout is JSON only. The slog log goes to stderr so it does not mix with JSON.

Success text, fields taken from the report:

```text
Saved in part
kept 12.4 MB of 40.0 MB from the input file
duration about 00:01:12
tracks: video avc1, samples 1800, dropped 40; audio mp4a, samples 3400, dropped 12
warning: truncated_mdat
warning: sample_out_of_range
```

`about` is printed only when `duration_estimated` is set. Otherwise the duration line has no `about`. The heading `Saved` is printed when both flags are false. The heading and the lines stop there.

On success, `probe` prints the class (`progressive` or `fragmented`) and the walk warnings. The exit code is 0 even when the file is cut: it is still an MP4.

## Desktop

One window on three systems: [Wails](https://github.com/wailsapp/wails) v2 (`github.com/wailsapp/wails/v2`). The window loads the same `web/ui` that the service serves.

The service is the main product, and it has one report screen. The window is a shell around that screen: the Browse button, progress, the report, and save. The heading `Saved in part` then stays the same in the browser and on all three systems. The engine stays in the Go process. A separate widget set per system would mean three report implementations and three chances to present a cut file as complete.

How the screen is shared:

1. The desktop process starts `internal/httpapi` on `127.0.0.1:0` with `allow_local_path = true` and the embedded `web/ui`.
2. The Wails window opens that URL. Repair and the report use ordinary `/v1/jobs` requests, the same as the browser.
3. There are two Wails bindings: `OpenFile() (string, error)` and `SaveFile(suggested string) (string, error)`. They open the system dialog. The bindings contain no other logic.
4. `GET /v1/meta` tells the UI `shell: desktop`. The Browse button then calls `OpenFile` and sends `POST /v1/jobs` with `local_path`. In the browser the same button opens `<input type="file">` and sends multipart, field `file`.
5. In the browser the save control is a link to `GET /v1/jobs/{id}/output`. In the shell it calls `SaveFile` and then `POST /v1/jobs/{id}/save`.

`web/ui` states:

| State | What is on screen |
| --- | --- |
| empty | A short explanation and a Browse button. The browser also accepts a file drop on the page. |
| working | The job is `queued` or `running`. A bar with no percentage: v1 does not report a fraction. |
| done | The heading from the report rules, bytes, duration, tracks, warnings, and a save control. |
| failed | `error.code` as human text. There is no link to a file. |

Dragging a file onto the window is not part of v1. The Browse button is enough.

The window is built with `wails build`. That build is not part of the service `go test`. The UI test at this step checks that `web/ui` contains a button labeled `Browse` and does not contain the phrase `fully restored`. The `internal/httpapi` package runs that check against the embedded files.

## How repair scenarios become tests

The human catalog is `docs/REPAIR-SCENARIOS.md`, owned by another task. The link between that catalog and the tests is the contract below.

A scenario id matches `[a-z][a-z0-9-]{0,40}`. In the catalog it is a whole second-level heading, for example `## mdat-truncated`. In code it is a function in `internal/scenario` that builds the input bytes from the seed.

`TestScenarios` calls each function, runs `repair.Run`, and checks the expectation. `TestCatalogCovered` reads `docs/REPAIR-SCENARIOS.md` only when that file already exists. It collects ids from `## ` headings and requires mutual coverage with the `internal/scenario` functions: every heading has a function, and every function is either in the catalog or in the minimum list in this document. When the catalog file is absent, the coverage test is skipped and the scenarios still run. The two tasks do not block each other.

The seed is `testdata/seed/minimal.mp4`: one second, a 16×16 picture, 10 frames per second, AVC and AAC, `moov` at the front (`+faststart`). `testdata/seed/make.sh` rebuilds it when `ffmpeg` is on `PATH`:

```sh
ffmpeg -f lavfi -i testsrc=size=16x16:rate=10:duration=1 \
  -f lavfi -i sine=frequency=440:sample_rate=48000:duration=1 \
  -c:v libx264 -pix_fmt yuv420p -g 10 -c:a aac \
  -movflags +faststart -y minimal.mp4
```

Other people's media is not committed. Until `ffmpeg` is available, tests use the seed that is already committed. CI checks the container and the report, not a pixel decoder. `MP4RECOVER_FFPROBE=1` additionally runs `ffprobe` when that binary exists and checks that the output duration is not longer than the seed duration. Ordinary CI leaves the variable unset.

A scenario expectation is a struct in the test, not free text:

```go
type Expect struct {
    NotMP4            bool
    OK                bool
    Truncated         bool
    DurationEstimated bool
    MinVideoSamples   int
    Codecs            []string
    WarningCodes      []string // every code must appear
    ExactWarnings     bool     // true: no other codes
    ErrorCode         string   // empty when OK
}
```

Minimum set that must arrive with the engine, even before the catalog:

| id | What to do to the seed | Expectation |
| --- | --- | --- |
| `valid-passthrough` | Leave it unchanged. | `OK`, both flags false, at least as many video samples as the seed. |
| `mdat-truncated` | Keep `moov` at the front and cut the `mdat` body to 70% of its length. | `OK`, `truncated`, `sample_out_of_range` or `truncated_mdat`, fewer video samples than the seed, and more than zero. |
| `moov-missing` | Cut out the `moov` box and concatenate `ftyp` and `mdat`. | `OK`, `moov_missing`, `duration_estimated`, `truncated`. |
| `moov-at-end-cut` | Rewrite the seed so `moov` is at the end, then cut the file at the start of `moov`. | Same as `moov-missing`: a partial download in which `moov` never arrived. |
| `moov-truncated` | Cut `moov` in the middle of `stbl`. | `OK`, or a real `nothing_kept`. When `OK`, `moov_truncated` and `truncated` are set. The output does not silently keep the original sample count. |
| `bad-box-size` | Write a top-level `size` larger than the file and leave the real next box in place. | `OK`, or a failure with warning `bad_box_size` or `resync`. If there is output, it passes `check`. |
| `stco-out-of-range` | Move chunk offsets past EOF. | Some samples dropped, `sample_out_of_range`, `truncated`. |
| `not-mp4` | The bytes `hello`, or a PNG header. | Error `not_mp4`, no file. |
| `fragmented-truncated` | Build two `moof`+`mdat` fragments from the seed (a test fragment writer on `mp4io` types) and cut the second `mdat`. | `OK`, `fragmented_flattened`, `fragment_truncated`, `truncated`. |
| `encrypted` | Add a `sinf` box under the sample entry and replace the track fourcc with `encv`. The bytes do not need to be encrypted: the check looks at boxes, not at a cipher. | Two checks in one function. Only video damaged, AAC intact: `OK`, warning `encrypted`, tracks contain only `mp4a`. Both tracks damaged: code `encrypted`, no file. |
| `unsupported-av1` | Replace the sample-entry fourcc with `av01` and leave the tables alone. | No video, `codec_unsupported`. If AAC is intact, `OK` and codec `mp4a`. Otherwise `nothing_kept`. The output `stsd` does not contain `av01`. |
| `size-one-mdat` | Write the `mdat` header as `size == 1` and an honest `largesize`. | `OK`, the walk sees the body, samples are in place. This tests `boxtree` and repair together. |

Every scenario with `OK` also runs `internal/check` on the output bytes. A scenario with an error checks that the writer left no non-empty file at the destination path. The CLI test checks that `-o` is absent.

Unit tests without the seed: a header shorter than 8 bytes; `size == 0` in the middle of the file yields `bad_box_size`; depth 65 yields `box_too_deep`; a JPEG input yields `not_mp4` already in `identify`.

## Risks

A file that only looks repaired. The expensive failure is a player that opens the file while durations and offsets are wrong, or a report that calls a cut file complete. Guards: the output is published only after `internal/check`; `truncated` and `duration_estimated` are required in the JSON; the last sample must not keep duration 0; the original `moov` is not copied to the output; the tests `mdat-truncated` and `moov-missing` require the flags; the texts do not contain the phrase `fully restored`.

A codec we cannot parse. AV1, Opus, and everything outside tier 1 become `codec_unsupported`. The track is not rewritten under some other fourcc. A file that still has an intact AAC track still returns the audio. A file that contains only an unknown codec is `nothing_kept`, with no empty MP4.

HEVC is easy to confuse with "the demuxer already reads it". On the commit that was read, the vdk demuxer does not read HEVC. The muxer writes HEVC, and our `remux` writes `hvcC` itself. An HEVC seed test is added when `make.sh` grows a second target. Until then an AVC test is not HEVC coverage.

Fragmented MP4. A `moof` without its pair, a cut `trun`, default-base-is-moof. The failure mode is quietly joining samples at the wrong offset. The rule: without a confident parse of a complete `moof`, the fragment is skipped with `fragment_truncated`. Samples are not placed at a guessed offset. The output is always progressive, with warning `fragmented_flattened`.

Encrypted boxes. Ciphertext presented as AVC looks like a successful file and does not play. Detecting `encv` / `enca` / `sinf` / `senc` / `pssh` drops the track before any bytes are copied. The API has no key.

A partial download with no `moov`. The common case is `ftyp` and a cut `mdat`, with the tables at the end never arriving (`moov-at-end-cut`). The NAL scanner must drop the incomplete trailing NAL, set `truncated` and `duration_estimated`, and must not invent an original duration that is not in the file. When SPS/PPS are not in the downloaded piece, the result is `param_sets_missing` and `nothing_kept`, not a file with an empty `avcC`.

A large `mdat` and the vdk cap. A repair that calls `ReadFileAtoms` or `Demuxer` by mistake stops at 5 MiB or, worse, accepts only the start. The production path does not call them. A `boxtree` test with an `mdat` header of 6 MiB (the body need not be meaningful media) checks that the node is built and that memory does not grow to the size of the body.

A dirty and stale vdk tree. The facts are tied to `dc22c36`, which is behind `origin/master`. The first change in vdk starts by reading the current `ReadFileAtoms` and `Muxer.WriteTrailer`. If upstream has already fixed the cap or the last sample, this document's boundary is updated to match.

`mp4m` and `mp4f`. Importing them for completeness pulls a second atom set and can break streaming if their writers are edited. They are not part of the repair module.

A desktop path on the public service. `local_path` on the public service would read an arbitrary file on the server. The flag defaults to off. The `httpapi` test starts the server without the flag and expects `local_path_disabled`. The shell turns the flag on only for `127.0.0.1`.

## Work after this document

Each step builds and tests on its own. Steps 2–6 do not edit vdk.

1. This document.
2. `go.mod`, packages `report`, `identify`, `boxtree`, and their tests on headers with no real video.
3. `salvage`, `rebuild`, `remux`, `check`, `repair.Run`, the seed, and the minimum scenarios, including `not-mp4`, `encrypted`, `mdat-truncated`, and `moov-missing`.
4. The `mp4recover` CLI with the exit codes from the table.
5. HTTP: upload, status, download, `415` for a non-MP4, and rejection of `local_path`.
6. `web/ui` and the Wails shell with the `desktop` tag. The Browse button and the report texts follow the rules above.
7. The fragmented scenario, if step 3 did not already cover it.
8. In the vdk repository, as separate changes: the new atom reader, HEVC in the demuxer, `co64`, then AV1 and Opus in the muxer. After each one, drop the matching failure or warning here.

## Choices fixed here

- The output file is always progressive, with `moov` at the end and `ftyp` at the front.
- The production writer is our `remux` on `mp4io` types, not `mp4.Muxer`.
- Video with no timestamps is estimated at 30 frames per second, timescale 90000. Audio uses the sample-rate timescale.
- The default input cap is 2 GiB until `co64` and a 64-bit `mdat` size exist.
- One repair runs at a time per process.
- There is one UI, in `web/ui`. The shell is Wails v2. The file dialog is the only binding to the window.
- v1 does not show a progress percentage.
