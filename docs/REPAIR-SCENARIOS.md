# MP4 repair scenario catalog

This document says which broken MP4 files the engine must recognize and what counts as success. The engine is not implemented here. The same decisions serve the web service, the macOS, Windows, and Linux apps, and the command `mp4recover repair`.

The input file is never modified. The result is a new progressive MP4 (`ftyp`, then `moov`, then `mdat`) or a refusal with no output file. A fragmented input that succeeds is also written as progressive, so an ordinary player can open it.

"Box" means an ISOBMFF box. Older texts call the same object an atom.

## Where the rules come from

Header and sample-table rules follow ISO/IEC 14496-12. Sample numbers, chunk numbers, and sample-description indexes in the tables start at 1.

The repair scanner uses these rules:

- `Handler.Probe` looks at bytes `[4:8]`. The repair search does not. A shifted `ftyp` is still an MP4 when the search below finds one.
- `ReadFileAtoms` walks the top level and fully parses only `moov` and `moof`. Everything else is skipped by the size field. A size above 5 MiB (`5242880`) fails that parse. The repair scanner does not call `ReadFileAtoms`. A normal `mdat` is larger than 5 MiB, and that size is not damage.
- Size `0` means the box runs to the end of the file. Size `1` is a 64-bit length immediately after the type. Seeking by `size-8` on size `0` is wrong. Until `largesize-64` is implemented, size `1` is `refused`, not repaired with a truncated length.
- A reader that requires `moov` and keeps a track only for `avcC` (H.264) or `esds` (AAC) is not the success check. H.265 is `hvc1` and `hvcC` (the Go constant is named `HEV1`; the four characters are `hvc1`). G.711 is a real track. Success is a progressive MP4 a player can open.
- Chunk offsets that fit in 32 bits are `stco` (`uint32`). `co64` is rewritten to `stco` when every offset fits, and kept when one does not.
- `WriteHeader` writes an `mdat` header with size `0`. `WriteTrailer` appends `moov` and only then fills in the size. A crash before the trailer is `moov-missing`: four zero bytes, type `mdat`, payload, end of file instead of `moov`. The last sample is written with duration `0`.
- More than 100 tracks or 100 unknown boxes in one `moov` is an error.

File shapes the repair uses:

- A progressive file has top-level `ftyp`, `moov`, and `mdat`. The walk records an `mdat` range and does not load the payload to find the next box. Sample bytes are read later by offset and size.
- A fragmented file is an init segment (`ftyp` and `moov`, sometimes `sidx`) plus media segments. A media segment may start with `styp` and one or more `sidx` boxes, then fragments. A fragment is one `moof` followed by one `mdat`.
- `mfra` is only an index at the end of the file. Its absence does not by itself break playback. A box that does not fit this shape does not make the rest of the file unreadable.
- An unknown box type is preserved and parsing continues. It is not a reason to stop.
- `dref` can say that sample bytes live in another file.
- Common Encryption uses `pssh`, `senc`, `saiz`, `saio`, and `sinf` (`schm`, `schi`, `tenc`), plus sample entries `encv` and `enca`. The schemes are `cenc` and `cbcs`. This repair has no keys.
- A HEIF, HEIC, or AVIF file has no `moov`. Pictures are items of `meta` (`pitm`, `iloc`, `iinf`, `iref`). That is not a truncated movie.

Success for H.265, G.711, and a file that used to be fragmented is a progressive MP4 a player can open.

## Shared report

All three entries show one report.

| Field | Meaning |
| --- | --- |
| `status` | `repaired` — the file was rewritten and something may have been dropped. `unchanged` — the input was already a whole progressive MP4 and nothing was lost. `refused` — there is no output file. |
| `reason` | One short sentence. |
| `kept` | Per track: id, `vide` or `soun`, codec, and the time range that remains. |
| `dropped` | What was removed: track, sample count, bytes, reason. |
| `cut_offset` | Offset where the file ended early, when it did. |
| `brands` | Which `ftyp` was written and how it differs from the input. |

`repaired` is allowed only when the output opens as picture or sound and contains at least one complete sample. An empty `moov` is `refused`, not success. `pssh` or `senc` cannot produce `repaired` or `unchanged`.

Durations in the report are milliseconds, computed from the file's own time scales. Movie time scale `10000` and media time scale `90000` are not applied to a file that uses other scales.

## Box header

Eight bytes: a big-endian `uint32` size, including the header itself, and four bytes of type.

- Size `0` means the box runs to the end of the file. Only the last top-level box may look like that, usually `mdat`.
- Size `1` means the next eight bytes are the real size (`largesize`). The header is 16 bytes. The size includes those 16 bytes.
- Type `uuid` means 16 bytes of user id follow the type (or follow `largesize`).
- A nested box must not end past its parent. Container depth above 32, or more than 10000 siblings at one level, is abuse. See `box-nesting-bomb`.

The `mdat` payload is not loaded whole. The scanner stores offset and length.

Search for a shifted start: in the first mebibyte, and if that is empty then across the whole file, look for type `ftyp`, `moov`, `mdat`, or `moof`. A plausible size must stand in front of the type. For `moov`, an `mvhd` must be visible inside. Four letters inside an H.264 frame are not a box by themselves.

## Golden files for fixtures

They do not exist yet. Each broken file is later built from a golden file, not from random bytes.

| File | Contents |
| --- | --- |
| `testdata/golden/avc-aac-moov-last.mp4` | H.264 + AAC, `mdat`, then `moov`. |
| `testdata/golden/avc-aac-faststart.mp4` | The same movie, `moov` moved to the front, `stco` pointing into `mdat`. |
| `testdata/golden/video-only-avc.mp4` | One `vide` / `avc1` track. |
| `testdata/golden/audio-only-aac.mp4` | One `soun` / `mp4a` + `esds` track. |
| `testdata/golden/hevc-aac.mp4` | `hvc1` + `hvcC` and AAC. |
| `testdata/golden/g711-ulaw.mp4` | `ulaw`, 8000 Hz, 1 channel, constant `stsz` size 1. |
| `testdata/golden/fragmented-avc.mp4` | `ftyp` brands `iso5` and `dash`, `moov` with `mvex`/`trex`, several `moof`+`mdat` pairs, `mfra` at the end. |
| `testdata/golden/fragmented-hevc.mp4` | The same for HEVC. |

A broken file is `testdata/repair/<id>.mp4`. The expected report `testdata/repair/<id>.report.json` will sit beside it later, with the fields above. Each scenario below says which golden file to damage and which bytes to write.

## Priority

The **first version** repairs five failures and knows when to refuse:

- no usable `moov` — `moov-missing`, `moov-truncated`, `mdat-no-index`;
- `mdat` cut short — `mdat-truncated`, and the same cut as a property of the file — `download-truncated`, `box-size-past-eof`;
- bad chunk offsets — `stco-bad`, `co64-bad`;
- `ftyp` not at the start — `ftyp-shifted`;
- success must not be claimed — `encrypt-senc-pssh`, `not-mp4`.

The other scenarios are marked "later". Their fixtures are described now so the report shape does not get painted into a corner. If the first version meets such a file and cannot repair it, the status is `refused` with reason "this kind of damage is not repaired yet", not `repaired`.

The combination "mdat size is 0 and there is no moov" is `moov-missing`, and the first version already does that. The separate `mdat-size-zero` scenario covers the other size-0 cases.

## Summary

| id | Group | Priority |
| --- | --- | --- |
| `ftyp-missing` | ftyp | later |
| `ftyp-truncated` | ftyp | later |
| `ftyp-zeroed` | ftyp | later |
| `ftyp-shifted` | ftyp | first version |
| `moov-missing` | moov | first version |
| `moov-before-mdat` | moov | later |
| `moov-truncated` | moov | first version |
| `moov-duplicate` | moov | later |
| `moov-inner-gap` | moov | later |
| `mdat-missing` | mdat | later |
| `mdat-truncated` | mdat | first version |
| `mdat-no-index` | mdat | first version |
| `mdat-size-zero` | mdat | later |
| `box-size-wrong` | box size | later |
| `stbl-broken-size` | box size | later |
| `box-size-past-eof` | box size | first version |
| `box-size-zero` | box size | later |
| `box-oversized` | box size | later |
| `box-nesting-bomb` | box size | later |
| `stco-bad` | tables | first version |
| `co64-bad` | tables | first version |
| `stsz-bad` | tables | later |
| `stsc-bad` | tables | later |
| `stts-bad` | tables | later |
| `ctts-bad` | tables | later |
| `ctts-past-media` | tables | later |
| `stss-bad` | tables | later |
| `elst-bad` | tables | later |
| `duration-mismatch` | duration | later |
| `free-skip-junk` | junk and unknown | later |
| `uuid-policy` | junk and unknown | later |
| `unknown-box-policy` | junk and unknown | later |
| `tail-extra` | file tail | later |
| `download-truncated` | file tail | first version |
| `frag-moof-mdat` | fragments | later |
| `frag-mfra-missing` | fragments | later |
| `frag-tfhd-trun-broken` | fragments | later |
| `frag-last-incomplete` | fragments | later |
| `brand-isom` | brands | later |
| `brand-mp42` | brands | later |
| `brand-avc1` | brands | later |
| `brand-iso5` | brands | later |
| `brand-dash` | brands | later |
| `track-video-only` | tracks | later |
| `track-audio-only` | tracks | later |
| `track-video-aac` | tracks | later |
| `track-g711` | tracks | later |
| `track-hevc` | tracks | later |
| `track-empty` | tracks | later |
| `encrypt-senc-pssh` | encryption | first version |
| `not-mp4` | not MP4 | first version |
| `avcc-missing` | sample entry | later |
| `dref-external` | data outside the file | later |
| `heif-no-moov` | not a movie | later |
| `largesize-64` | file over 4 GiB | later |

Scenario count: 55.

## ftyp

### `ftyp-missing`. No brand at the start

**Priority:** later

**Bytes.** The file starts with a box of type `moov`, `mdat`, `free`, or `wide`, and the byte sequence `ftyp` is neither a top-level box nor in the first 16 bytes. Example: `00 00 00 08 77 69 64 65`, then a normal `mdat`.

**Detection.** A top-level walk never sees type `66 74 79 70`. The other boxes are intact.

**Repair.** Missing `ftyp` is not the death of the movie. If `moov` and `mdat` pass their own checks, prepend an `ftyp`: major brand `isom`, compatible brands `isom`, `mp42`, and the codec brand (`avc1` or `hvc1`). Do not rewrite the movie bytes beyond that.

**Success.** `repaired`. The report says "there was no brand, wrote isom". The samples are the same. If `moov` is missing as well, this is `moov-missing`, not this scenario.

**Fixture.** From `avc-aac-faststart.mp4`, cut out the `ftyp` box, shift the remaining bytes to offset 0, and subtract the removed `ftyp` length from every `stco` entry.

### `ftyp-truncated`. Brand cut short

**Priority:** later

**Bytes.** The `ftyp` header promises 24 or 32 bytes (`00 00 00 18` or `00 00 00 20`, type `ftyp`), and the file or the box ends inside the brand list. The major brand (4 bytes immediately after the minor version) is either whole or cut in half.

**Detection.** The end of `ftyp` falls past EOF or past the actual end of the box. The minor version and the brands do not fill complete groups of four bytes.

**Repair.** If the major brand was read whole and is printable, keep it and drop the incomplete last compatible brand. If the major brand is not whole, behave as `ftyp-missing`.

**Success.** `repaired`, the movie is still there, and the report lists the brands that could be read.

**Fixture.** On `avc-aac-faststart.mp4`, set the `ftyp` size to 32 and cut the file at byte 20 of that box, then append the original `moov` and `mdat` unchanged. Or trim only the tail of `ftyp` itself and set its size to the bytes that remain.

### `ftyp-zeroed`. Brand filled with zeros

**Priority:** later

**Bytes.** The `ftyp` size and type are intact. The next 8 bytes (major brand and minor version) are zeros, and the compatible brands are zeros or absent. The type is still `66 74 79 70`. If the type is zeroed as well, this is not this scenario: there is no header. See `ftyp-missing` or `ftyp-shifted`.

**Detection.** Type `ftyp`, major brand `00 00 00 00`.

**Repair.** Do not trust a zero brand. Substitute `isom` / `mp42` and the brand taken from the sample entry, as in `ftyp-missing`. Leave `moov` alone when it is whole.

**Success.** `repaired`, same samples. The report names the brand that was substituted.

**Fixture.** In `avc-aac-faststart.mp4`, zero the major-brand bytes and the compatible-brand bytes. Leave the size and the type alone.

### `ftyp-shifted`. Garbage before the file

**Priority:** first version

**Bytes.** Offset 0 is not a box. `Handler.Probe` looks at `[4:8]` and answers "not an MP4". The real header is further on. Often this is 512 bytes of alignment, an HTML tail, `ID3`, or a JPEG start `FF D8`, and then `00 00 00 18 66 74 79 70` plus an ordinary movie. The garbage can be longer than a mebibyte when another file was prepended.

**Detection.** The search in "Box header" finds an `ftyp` with a plausible size at a non-zero offset. The prefix before that offset does not itself contain another usable `moov`.

**Repair.** Parse the file from the found start. Do not copy the prefix into the output. The report gives the prefix length and the first 16 bytes in hex. If the prefix is recognized (JPEG, HTML, ID3), name it. Then repair whatever the inner scenarios find, on the file without the prefix. When the stored AVC or HEVC offsets already name length-prefixed samples in the unsliced file, and they do not in the sliced file, the bytes did not move. Keep the original offsets and do not parse from the found start.

**Success.** `repaired`, when there is something to play inside. Only the prefix is dropped, plus whatever an inner scenario drops. If there is no file after the shift, this is `not-mp4`.

**Fixture.** Prepend 512 bytes of `0xAA` to `avc-aac-faststart.mp4`, then the golden copy. Second fixture: 64 bytes of `<!DOCTYPE html><title>x</title>` and then the golden file. Do not change `stco` inside the golden file: those offsets are from the start of the golden file, not from the start of the concatenation, so they are correct again once the prefix is cut off.

## moov

### `moov-missing`. No movie index

**Priority:** first version

**Bytes.** There is an `ftyp` and an `mdat`, and type `moov` (`6d 6f 6f 76`) does not occur. This is the usual interrupted recording, including a crash before `WriteTrailer`: the `mdat` size is `00 00 00 00`, the type is `mdat`, then frames through EOF. The `mdat` size can also be honest, when the program patched it and died before writing `moov`.

**Detection.** A top-level walk that understands size `0` and does not reject a large `mdat` finds no complete `moov`. A `moov` stump in the tail is `moov-truncated` when at least its header can be read.

**Repair.** Take the `mdat` payload range (for size `0`, from the byte after the header through EOF).

H.264 / H.265 in MP4 is usually stored with a length prefix, not with start codes. Without `avcC` the prefix length is unknown. Try 4 bytes, then 2, then 1: the length chain must consume a contiguous span, and the NAL type byte must be plausible (H.264: types 1–12; H.265: the type in the high bits, VPS/SPS/PPS/IDR/CRA/ordinary slice). Do not fill a break in the chain with zeros. Treat a gap between chains as another track: if the gap contains ADTS (`FF F1` or `FF F9` with a plausible frame length), that is AAC and it is collected separately. Bare AAC without ADTS and without `esds` is not recovered.

Build a picture from NALs up to the next VCL that starts a new picture. Drop leading pieces that have no IDR (H.264 type 5) or no IRAP (H.265): the decoder cannot start without them. Fill `stss` from those pictures. `stsz` holds the assembled picture sizes. `stsc` is one sample per chunk, `first_chunk = 1`. `stco` holds offsets in the new `mdat`. `stts`: video time scale `90000`; take the frame duration from the SPS VUI when it is present, otherwise 3000 (that is 1/30 s) and write "frame rate assumed to be 30" in the report. Drop the last incomplete picture.

Build `avcC` from SPS and PPS (types 7 and 8), and `hvcC` from VPS, SPS, and PPS. No SPS means no video track.

Audio with no recognized ADTS is reported as "audio was not recovered, there was no index".

**Success.** `repaired`, when at least one keyframe remains and a decoder configuration was built. The report includes the frame-rate assumption, how many leading pictures were dropped, and that audio was lost when it was. No keyframe at all is `refused`, reason "mdat has no complete keyframe".

**Fixture.** On `avc-aac-moov-last.mp4`, cut the `moov` box off the tail. Zero the `mdat` size (four `00` bytes) so the bytes match a crash before the trailer. The second fixture is the same cut with the original `mdat` size left in place. Expected: video is present, and AAC without ADTS is reported as lost.

### `moov-before-mdat`. Index before the media

**Priority:** later

**Bytes.** Ordinary faststart: `ftyp`, `moov`, `mdat`. Offsets in `stco` or `co64` are absolute file offsets and fall inside `mdat`. The box order itself is not damage.

**Detection.** `moov` ends before `mdat` starts. The tables agree with each other and with the `mdat` bounds.

**Repair.** Do not rebuild the index and do not scan NALs. If every sample lies inside the file, the status is `unchanged`: the output may be a copy. If the `mdat` tail is shorter than the tables promise, this is `mdat-truncated`, and it is repaired by those rules, not by the rules for a lost `moov`.

**Success.** `unchanged`, nothing dropped. `dropped` may be empty.

**Fixture.** `avc-aac-faststart.mp4` with no damage. Check: the output plays the same duration as the input, and the sample bytes match.

### `moov-truncated`. Index after mdat is cut off

**Priority:** first version

**Bytes.** `ftyp`, a long `mdat`, and a `moov` that starts in the tail, with EOF inside it: in the middle of a `trak`, inside `stsz`, or immediately after `mvhd`. The `moov` size is either larger than the remainder of the file, or the size itself was not finished (fewer than 8 header bytes — then it is not a box, and this is `moov-missing`).

**Detection.** The `moov` signature is present, and the box cannot be read through to its declared end. A child box is accepted only when it is complete: its size fits in the bytes that remain.

**Repair.** A track is usable only when `tkhd`, `mdhd`, `stsd`, `stts`, `stsc`, `stsz`, and `stco` or `co64` were read whole. Check that track with the table scenarios and with `mdat-truncated`. Drop a track whose table is cut. If no track is complete, forget the stump and repair as `moov-missing` from the `mdat` bytes. Do not pad missing table rows with zeros.

**Success.** `repaired`. The report gives the cut offset and which tracks were taken from the incomplete `moov` and which were built by the scanner. A truncated table does not count as saved.

**Fixture.** `avc-aac-moov-last.mp4`. Cut the file in the middle of the video `stsz`, and do not shrink the `moov` size. Second fixture: cut just after the first complete `trak` (video) so the audio `trak` is torn. Expected for the second: video from the surviving index, audio lost.

### `moov-duplicate`. Two indexes

**Priority:** later

**Bytes.** Two top-level `moov` boxes. Typical shapes: an old `moov`, then `mdat`, then a second `moov` after an edit, or both before `mdat`. Both fit in the file.

**Detection.** The walk finds two boxes of type `moov`.

**Repair.** For each one, count how many samples lie entirely inside some `mdat`, and how well the tables agree (`stts`, `stsz`, `stsc`, `stco`/`co64`). Take the index with more usable samples. On a tie, take the one whose offsets are monotonic and land in `mdat` without a shared shift. If that is also a tie, take the second `moov` in the file and say the choice was by order. Do not merge the boxes. Do not copy the rejected `moov` into the output.

**Success.** `repaired`. The report gives the offset of the dropped `moov` and how many samples it promised.

**Fixture.** Concatenate `ftyp` and `moov` from the faststart golden file, `mdat` from the same file, then a second `moov` whose every `stco` entry is increased by `0x100000` (past the file). Expected: the first index is chosen, and no samples are lost.

### `moov-inner-gap`. Garbage between children of moov

**Priority:** later

**Bytes.** Inside `moov`, two real children are separated by bytes that are not a box. A typical place is between `mvhd` and the first `trak`. The parent size still covers both children and the gap. The children themselves have honest sizes.

**Detection.** A child header does not start where the previous child ends. The walk moves one byte at a time and accepts the next header only when it is a known child of `moov` and its declared size lands on the next header or on the end of `moov`. `mvhd` still has to sit near the start of `moov`.

**Repair.** Parse the children after the gap. Do not copy the gap into the output. The report names the resync offset and the gap length. Do not scan `mdat` or a sample for a four-character type.

**Success.** `repaired`. The samples that the tables can place stay, and the output does not contain the gap bytes.

**Fixture.** Insert a few non-box bytes between `mvhd` and the first `trak` of the faststart golden file, and grow the parent sizes. Expected: both tracks play, and the report names the gap.

### `moov-renamed-free`. The movie type was overwritten

**Priority:** later

**Bytes.** The only `moov` fourcc was overwritten with `free` or `skip`. The body still starts with `mvhd` and contains at least one `trak`. The sample tables still name the media. A second `free` or `skip` earlier in the file may hold another copy of the same movie.

**Detection.** No top-level `moov` yields samples. A top-level `free` or `skip` has `mvhd` as its first child, at the start of the body, and some child is `trak`.

**Repair.** Treat that box as the movie. When several such boxes yield samples, take the one with more usable samples, then the monotonic one, then the later one. When a real `moov` exists and its samples already match, keep the real `moov`. A `free` or `skip` box that happens to contain an `mvhd` is not the movie in that case.

**Success.** `repaired`. The sample bytes match the movie that was renamed. A file that still has a real `moov` whose samples match does not switch to the `free` copy.

**Fixture.** On the faststart seed, overwrite the `moov` fourcc with `free`. Expected: the same sample bytes. Second fixture: insert a `free` copy of `moov` after `ftyp` and add 3000 to the chunk offsets inside that copy only. Expected: the real `moov` is kept and the sample bytes do not move.

### `moov-size-short`. The movie size hides its children

**Priority:** later

**Bytes.** The `moov` size field is positive and fits in the file, but it ends inside the movie, so a later `trak` is past the declared end. The children after that point are intact. A second form writes a size past the end of the file while the children that exist are complete.

**Detection.** Known `moov` children follow the header: `mvhd`, `trak`, `mvex`, `udta`, `iods`, `meta`, `pssh`, and a `free` or `skip` only when another of those movie children follows it. `mdat` is not a child. The chain stops at the next real top-level header or at the end of the file. A movie cut in the middle, where the next child does not fit and the chain does not land on a header, stays `moov-truncated`.

**Repair.** Read the children out to that chain. A short declared size must not hide them. A size that runs past the end of the file is clamped to the bytes that exist, and those children are still read. A declared size above 5242880 is not damage by itself. Do not treat an honest `moov` whose declared end already meets the next header as short, and do not swallow the `free` box between that `moov` and `mdat`.

**Success.** `repaired`, same samples, when the children that were hidden are complete. A movie cut in the middle keeps the tracks whose tables were read whole.

**Fixture.** On the faststart seed, set the `moov` size to 20. Expected: both tracks keep their sample bytes. Second fixture: set the `moov` size to `0x00FF0000`. Expected: the same sample bytes, and the read stops at the bytes that exist.

## mdat

### `mdat-missing`. No media bytes

**Priority:** later

**Bytes.** There is an `ftyp` and a `moov`, and there is no `mdat`. `stco` points past EOF, into the `moov` body, or into `free`.

**Detection.** There is no `mdat`, and no chunk lies in file bytes outside `moov`.

**Repair.** Do not create an empty `mdat` and do not report success. If `dref-external` matches, that is the reason. Otherwise the reason is "there is no mdat box".

**Success.** `refused`. There is no output file.

**Fixture.** Cut `mdat` out of `avc-aac-faststart.mp4` and leave `moov` as it was.

### `mdat-truncated`. Media shorter than the index

**Priority:** first version

**Bytes.** `moov` is complete (before `mdat` or after it, but itself fully read). The `mdat` payload is shorter than the sum of sizes in `stsz`. The last chunks point at bytes that are not there, or they run past EOF in the middle of a sample. The declared `mdat` size may be larger than the file (`box-size-past-eof`) or already trimmed.

**Detection.** For each sample, compute `[offset, offset+size)` from `stsc`, `stsz`, and `stco`/`co64`. A sample is whole only when the entire range lies inside the actual `mdat` payload (up to EOF, even when the header promised more).

**Repair.** Walk in time order and keep the longest complete prefix of each track. Also drop the tail after the first broken sample on that track: do not stitch a movie that has a hole. Recompute `mdhd`, `tkhd`, and `mvhd` durations from the `stts` rows that remain. Trim audio that runs past the remaining video to the end of the video, and do not pad the other way with silence. Do not write a track that has no samples left.

**Success.** `repaired`, when at least one complete sample remains. The report gives the cut time on the movie time scale and how many video and audio samples were removed. No complete sample means `refused`.

**Fixture.** `avc-aac-faststart.mp4`: leave the `mdat` size unchanged and cut the file at half of the `mdat` payload. Expected: both tracks are shorter than the golden file, sample boundaries match the index, and the last incomplete sample is absent.

### `mdat-hole`. A span inside the media is zero

**Priority:** later

**Bytes.** `moov` and `mdat` are present. A run of bytes inside `mdat` is zero, so the samples that land there no longer have a plausible length prefix. Samples before that run and samples after it are intact. This is not `mdat-truncated`: the file was not cut, and the later samples still lie inside `mdat`. The `mdat` type itself may also be zero while its size still ends on the next header or on EOF.

**Detection.** For AVC or HEVC, a sample matches when it lies inside `mdat`, its first big-endian length is at least 1 and at most the sample size minus 4, and the forbidden bit is clear. Some samples of the track match and some do not. A top-level box whose type bytes are zero, whose size is at least 8, and whose end is EOF or a known header, is still `mdat`.

**Repair.** Drop only the samples whose length prefixes do not match. Keep the samples on either side. Do not drop the track when every sample fails that check. Do not invent a parameter set or a picture for the dropped samples. A zeroed `mdat` type is read as media so the samples on either side can be reached.

**Success.** `repaired`. The output decodes. The zeroed samples are absent and the other sample bytes are unchanged.

**Fixture.** On the faststart seed, zero one video sample in the middle of `mdat`. Expected: that sample is gone, the other video samples match, and the audio samples match.

### `mdat-no-index`. Media present, tables absent

**Priority:** first version

**Bytes.** `mdat` is in place. Either `moov` is absent (then this scenario matches `moov-missing`), or `moov` is present but the track's `stco`, `stsz`, and `stts` are empty: `sample_count = 0`, there are no offset entries, and the payload length is greater than zero. The second form is "the index was erased, the bytes stayed".

**Detection.** The `mdat` payload length is greater than zero, and no track refers to any byte inside it.

**Repair.** Do not invent tables from the zero counts. Repair with the scanner from `moov-missing`. Use a surviving `stsd` (`avcC`, `hvcC`, `esds`, `ulaw`) instead of guessing: the NAL length comes from `avcC`, AAC is split with `esds`, and G.711 still cannot be guessed without a sample entry.

**Success.** Same as `moov-missing`. If `stsd` made it possible to recover audio, the report says so. Empty tables are not called a "saved index" in the report.

**Fixture.** In `avc-aac-faststart.mp4`, set `entry_count` to zero on the video and audio `stco`, `stts`, and `stsz`, shrink those boxes, and fix the parent sizes. Do not touch `mdat`. Expected: video is built by the scanner, and AAC comes back only because the test keeps `esds` (keep it).

### `mdat-size-zero`. Media size field is zero

**Priority:** later

**Bytes.** The `mdat` size field is `00 00 00 00`. In ISO BMFF that means "through the end of the file", not "an empty box". An empty box would have size 8.

**Detection.** Separate three cases. The box is last and `moov` has already been read: size 0 is legal and is not damage. The box is last and there is no `moov`: this is `moov-missing`, first version. The box is not last: past the bytes that size 0 would swallow, the file still has a `moov` or a `moof`. Then the zero is a lie, and the real end of `mdat` has to be found.

**Repair.** Do not rewrite a legal last box. Status `unchanged` when the tables agree. For a false zero: find the next top-level box with a plausible header (`moov` with `mvhd` inside) and shrink `mdat` to stop there. Then run the ordinary table checks. Do not `Seek(size-8)`.

**Success.** For a legal zero, `unchanged`. For a false zero, `repaired`, same samples, and the report gives the old and new `mdat` size.

**Fixture.** Legal: on the faststart golden file, zero the size of the last `mdat`, leave the bytes alone, and keep `moov` at the front. False: on `avc-aac-moov-last.mp4`, zero the `mdat` size and leave `moov` in the tail. The second fixture must still be repaired through `moov-missing` on the first version if the zero is not recognized. When this scenario is implemented, the expectation is stricter: the index in the tail is kept, and a NAL scan is not required.

## Box size

### `box-size-wrong`. Size does not meet the next box

**Priority:** later

**Bytes.** The size is positive and the file can hold it, but the next header does not start where the size says. Either the size is too small and the cursor lands in the middle of `mdat`, or it is too large and steps over a real `moov`. Example: `mdat` says 1000 bytes, and a `moov` with `mvhd` inside sits at offset 4000.

**Detection.** After stepping by the declared size, the type is not one of the known top-level types (`ftyp`, `moov`, `mdat`, `moof`, `free`, `skip`, `uuid`, `sidx`, `mfra`, `styp`), and inside the declared span there is such a type with its own plausible size. For `moov`, also require `mvhd` among the first children. Four accidental letters inside a NAL do not qualify.

**Repair.** Place the boundary on the found signature, not on the lying field. The report shows both numbers. Do not "repair" nested boxes of a parent that is being copied as a whole when their sizes already sum to the parent body.

**Success.** `repaired`, same samples, when the tables agree after the boundary is corrected.

**Fixture.** On `avc-aac-moov-last.mp4`, write 16 into the `mdat` size. `moov` stays where it was.

### `box-overlaps-mdat`. A box size runs into the media

**Priority:** later

**Bytes.** A top-level box before the media declares a size that runs past the next real header. The next header is one of `ftyp`, `free`, `skip`, `wide`, `mdat`, `moov`, `moof`, `mfra`, or `sidx`. The overlap is the declared end minus that header. The sample tables were written as if those extra bytes were real, so every `stco`, `co64`, and absolute fragment data offset at or after the overlapped box is too large by the overlap. A `free` or `skip` box that happens to contain an `mvhd` is not the movie when a `moov` yields samples. The `moov` box is. See `moov-renamed-free` when the type itself was overwritten.

**Detection.** The overlap is that distance. A declared size above 5242880 is not damage by itself. Do not scan `mdat` or sample bytes for a four-character code, and do not search the file for some other delta. Candidate shifts are the overlaps that begin before the first media byte, each overlap and their sum.

**Repair.** For AVC or HEVC, a sample offset is consistent when the sample lies inside `mdat` and the first big-endian length is at least 1 and at most the sample size minus 4, with the forbidden bit clear. Check the first sample of the first few chunks. If the offsets already in the file are consistent, keep them. If they are not, and one candidate makes those samples consistent, subtract that shift from every sample file offset at or after the overlapped box and copy those bytes. When there is no AVC or HEVC length to check, apply one candidate only when every shifted sample of every kept track lies inside an `mdat` and the unshifted samples do not. The written file still starts with `ftyp`, puts `moov` last, and does not give the last sample a duration of 0.

**Success.** `repaired`. The kept sample bytes are the bytes the tables named before the offsets were inflated.

**Fixture.** On the faststart seed, add N to the `free` box that sits against `mdat` and add the same N to every `stco` or `co64`. N is 75 and also another value. Repair copies the original sample bytes. The same overlap with the original offsets left in place does not move those bytes.

### `stbl-broken-size`. A sample table size misses the next table

**Priority:** later

**Bytes.** One box inside `stbl` has a size that does not meet the next table. The declared end falls inside the following box, or short of it. The other tables are intact. Known `stbl` children are `stsd`, `stts`, `ctts`, `stss`, `stsc`, `stsz`, `stz2`, `stco`, and `co64`.

**Detection.** The size fits in the parent, but the next header does not start at the declared end. A later known table starts inside that span, and its own size lands on the next header or on the end of `stbl`.

**Repair.** Cut the broken box back to the next table and keep reading the tables after it. Samples that those tables can place stay. A declared size above 5242880 is not damage by itself. Do not scan a table body for a four-character type except to find the next real header of this container.

**Success.** `repaired`. The following tables are read. Sample bytes whose size and offset already lie in the media stay.

**Fixture.** Add 10 to the video `stts` size and do not move the next table. Expected: the video samples stay.

### `box-size-past-eof`. Size points past the end of the file

**Priority:** first version

**Bytes.** The declared size is greater than `file_size - offset`. A truncated download often looks like this: the `mdat` header is still from the full file, and the body is short. The same happens to a final `moov` and to a `moof`.

**Detection.** Compare the size field with the remainder of the file. Do not allocate a buffer of the declared size.

**Repair.** Treat EOF as the actual end of the box. If this is `mdat` and `moov` is complete, continue as `mdat-truncated`. If this is `moov`, continue as `moov-truncated`. If this is the last `moof` or its `mdat`, continue as `frag-last-incomplete`. A short header (fewer than 8 bytes at the end of the file, or fewer than 16 when the size is `1`) is not a box.

**Success.** Whatever the scenario that was continued into says. `cut_offset` equals the file length.

**Fixture.** The same as `mdat-truncated`: do not change the size, shorten the file. A separate first-version check: parsing does not crash and does not try to read the bytes the header claimed were missing.

### `box-size-zero`. Zero on a box that is not last

**Priority:** later

**Bytes.** Size `0` on a box after which the file still has bytes that must be seen. This differs from `mdat-size-zero`: the type can be anything (`free`, `moov`, `uuid`), not only `mdat`. Size `0` on `moov` swallows the tail, including `mdat`.

**Detection.** The size `uint32` is 0, and this is not the last top-level box. Another top-level box sits inside the swallowed tail.

**Repair.** Same as a false zero in `mdat-size-zero`: find the next signature and end the box there. If the type is `moov` and the `moov` body before that signature is incomplete, this is `moov-truncated`.

**Success.** `repaired` with the same samples, when the index is still enough after the cut. Otherwise follow the scenario that the cut reveals.

**Fixture.** On the faststart golden file, zero the `moov` size. Without repair, `mdat` would become "the rest of moov".

### `box-oversized`. Size does not fit the file or memory

**Priority:** later

**Bytes.** An ordinary size of `0xFFFFFFFF`, or a `largesize` of many gigabytes on a file of a couple of megabytes. Or a nested box bigger than its parent. A 20 MiB `mdat` must be read as a normal box. A size above 5 MiB (`5242880`) is not damage.

**Detection.** The declared length is greater than the file length or greater than the remaining parent body. The scanner stores the number. It does not allocate a slice of that length.

**Repair.** Clip to the actual remainder and continue with `box-size-past-eof`. The report shows the declared value and the actual value. Do not reject a box only because its size is greater than 5 MiB.

**Success.** If a movie remains after the clip, `repaired` by the truncation rules. If the header is obviously garbage (the type is not printable and not known), do not clip it. Search for the next signature, as in `box-size-wrong`.

**Fixture.** On the faststart golden file, write `0x7FFFFFFF` into the `mdat` size. Do not lengthen the file.

### `box-nesting-bomb`. Depth or box count

**Priority:** later

**Bytes.** Thousands of nested `free` boxes, or nested `moov`/`trak`/`mdia`, or tens of thousands of siblings. The sizes formally agree, and the file is small. The aim is to spend memory and stack.

**Detection.** Container depth above 32, or more than 10000 boxes at one level. The depth limit of 32 is above any real MP4: `moov/trak/mdia/minf/stbl/stsd` plus a few sample-entry wrappers fit in about fifteen levels.

**Repair.** Stop at the limit. Do not parse boxes past it and do not copy them into the output. If usable tracks and an `mdat` were already accepted, repair those. Otherwise `refused`, reason "the box tree is too deep or too wide".

**Success.** Either `repaired` from what was accepted, with a note that depth was cut, or `refused`. The process must not hang, and memory must not grow with the depth.

**Fixture.** Generate a file: `ftyp` and 40 nested `free` boxes, each 8 bytes larger than the inner one, and do not place a real golden movie inside. Expected: `refused`. Second fixture: the golden file, and before `moov` one `free` that itself contains 40 levels. Expected: the movie is intact, and the deep `free` is dropped.

## Sample tables

Shared rule for this group. A table that does not fit in its box (the entry count lies) is bad as a whole. It is not padded with zeros. A track with a bad table is either repaired by the scenario's rule or dropped. A neighboring healthy track stays.

### `stco-bad`. Chunk offsets lie

**Priority:** first version

**Bytes.** Box `stco` (`73 74 63 6f`): version, flags, a `uint32` entry count, then `uint32` offsets from the start of the file. The damage is one of these:

- every offset is shifted by the same delta (bytes were inserted in front of the file, or `moov` was moved and the table was not updated);
- offsets point into `moov`, into the `mdat` header, or past EOF;
- the entry count is not the chunk count implied by `stsc`;
- offsets do not increase where chunk sizes are positive, and the ranges overlap.

**Detection.** Compute the sample ranges. A good `stco` places every complete sample in the `mdat` payload without overlaps. A shared delta exists when one integer `d` (often the size of an inserted prefix, or the size of `moov`) makes `offset+d` land in `mdat` for every chunk.

**Repair.** If one delta is found, add it and rebuild nothing else. If there is no delta, but `stsz` and the byte order agree (the sum of sizes equals the payload or a complete prefix of it, and samples are contiguous), lay `stco` out again from the start of the payload, one sample per chunk. Do not guess overlaps and holes that a second track does not explain: keep the longest prefix of chunks that lands monotonically, and drop the tail as in `mdat-truncated`. Do not read an entry count that does not fit in the box past the end of the box.

**Success.** `repaired`. The report says which delta was applied, or how many tail chunks were dropped. Video and audio of a golden file damaged only by a constant shift come back whole.

**Fixture.** In `avc-aac-faststart.mp4`, add `0x200` to every video and audio `stco` entry. Second: subtract the `moov` size (the index was moved to the front, and the offsets still assume `mdat` at the start). Third: replace the first video entry with `0`.

### `stco-nearby-shift`. Chunk offsets share one nearby delta

**Priority:** later

**Bytes.** `stco` or `co64` is intact as a table, and every chunk start is the same small distance from the real sample. The distance is a few dozen bytes, from a removed `ftyp`, an inserted gap, or a second `ftyp`. There is no overlapping box to explain it. Offsets that already name the samples are not this scenario.

**Detection.** The stored AVC or HEVC offsets fail the length-prefix check from `box-overlaps-mdat`. One integer delta, shared by the first few chunk starts, makes those chunks consistent. The search looks no farther than 4096 bytes from the stored offset. It does not scan `mdat` for a four-character code.

**Repair.** Apply that delta to the chunk offsets only when it is the single delta that makes those chunks consistent. Leave offsets that already match where they are. Do not guess a shift larger than 4096. An overlap shift, when one was applied, is left as it is. When a prefix search would move the read off a movie whose stored offsets already match, keep those offsets. See `ftyp-shifted`.

**Success.** `repaired`. A file whose offsets already match keeps its sample bytes. A shared delta inside the window restores them. A larger delta does not.

**Fixture.** On the faststart seed, add 32, subtract 8, and add 4096 to every chunk offset, as three files. Expected: the original sample bytes. A fourth file adds 4097 and must not be restored by guessing. A fifth file is the same seed with the whole `ftyp` box overwritten by zeros in place. Expected: the sample bytes do not move.

### `co64-bad`. Offsets do not fit in 32 bits

**Priority:** first version

**Bytes.** `co64` (`63 6f 36 34`) stands where `stco` would: the same fields, but each offset is a `uint64`. Files larger than 4 GiB are written this way, and small files sometimes are too. The current parser has no such box and will not read the track, even when the numbers are right.

**Detection.** Type `co64` inside `stbl`. Then the same checks as `stco-bad`, in 64-bit arithmetic. A small file with a correct `co64` is not damage.

**Repair.** Correct offsets that are all below 2^32 are rewritten as `stco`, so an ordinary player and the current parser can read the output. If any offset does not fit in 32 bits, keep `co64`, and give `mdat` a `largesize` when the size needs it (`largesize-64`). Bad offsets are repaired with the same delta and the same prefix as `stco-bad`. Do not silently truncate a `uint64` to a `uint32`.

**Success.** `repaired`, or `unchanged` when `co64` was correct and was only rewritten as `stco`. The report names the box replacement. A movie under 4 GiB comes back whole after a constant delta.

**Fixture.** Rewrite the faststart golden `stco` as `co64` with the same numbers widened to 8 bytes, and fix the sizes of `stbl` and its ancestors. First-version expectation: the output has `stco`, and the samples are the same. Second fixture: add `0x200` to those `uint64` values.

### `stsz-bad`. Sample sizes do not add up

**Priority:** later

**Bytes.** `stsz`: after the version and flags, a `sample_size` field, then `sample_count`. If `sample_size != 0`, there is no per-sample table, every sample has that one size, and `sample_count` is still required. A writer may omit `sample_count` when `sample_size` is non-zero, on both write and read. The repair writes `sample_count` and still reads a file that omitted it. If `sample_size == 0`, a `uint32` table follows, one entry per sample. Damage: `sample_count` is not the sum of `count` in `stts`; a size is 0; the sum of sizes is greater than `mdat`; a constant size does not divide the payload; the count is larger than the box can hold.

**Detection.** Compare three numbers: `sample_count`, the `stts` sum, and how many ranges fit in `mdat`.

**Repair.** Do not read a count that does not fit in the box. Otherwise drop samples from the tail until the sum of sizes fits in `mdat` and agrees with `stts`. If the constant size is obviously false, the codec is `avc1` or `hvc1`, and NAL lengths form a chain to the end of a complete `mdat` prefix, rewrite `stsz` from that chain. `stz2` (compact sizes) is not read by the first version or by this scenario: while there is no `stsz` and there is an `stz2`, the status is `refused`, "stz2 is not supported yet".

**Success.** `repaired`. The report says how many sizes were rewritten or how many tail samples were dropped.

**Fixture.** On the faststart golden video track, set `sample_size` to 1 and `sample_count` to the previous count, remove the entry table, and fix the parent sizes. Expected: sizes are recovered from the NAL chain, or the tail is dropped, and the file plays from the start.

### `stsc-bad`. Samples per chunk do not agree

**Priority:** later

**Bytes.** An `stsc` row is `first_chunk`, `samples_per_chunk`, and `sample_description_index`, all `uint32`, numbers starting at 1. Damage: the first row does not have `first_chunk = 1`; `first_chunk` decreases; `samples_per_chunk = 0`; `sample_description_index = 0`; the chunk count is not the number of `stco` entries.

**Detection.** Expand the table into a chunk list and compare its length with `stco` and the sample sum with `stsz`.

**Repair.** If sample bytes lie in order and the sizes are known, discard `stsc` and write one group: `first_chunk = 1`, `samples_per_chunk = 1`, `sample_description_index = 1`, and recompute `stco` for that sequential layout. Interleaved video and audio survive, because each track has its own offsets. Do not collapse several sample descriptions (`sample_description_index` greater than 1): if the index refers to an existing `stsd` entry, keep it.

**Success.** `repaired`, same sample bytes. The report says "stsc was rebuilt".

**Fixture.** Replace the first video `stsc` row with `first_chunk = 5`, `samples_per_chunk = 0`, `sample_description_index = 0`.

### `stts-bad`. Sample durations lie

**Priority:** later

**Bytes.** An `stts` row is a pair of `count` and `duration`, both `uint32`. Damage: the sum of `count` is not the sample count; every duration is zero; one duration is so large that the product does not fit in the track duration. A single last duration of `0` is not damage. The last sample may be written with duration `0`. It may be replaced with the previous frame duration and mentioned in the report. The file plays without that replacement.

**Detection.** Compare the sum of `count` with `stsz`. Note zero durations, except a lone zero on the last sample.

**Repair.** If the counts agree and the durations are zero, write the duration from the SPS VUI, or 3000 ticks at time scale `90000`, and say the frame rate was assumed. A lone zero on the last sample stays for the rebuild step, which replaces it with the median of the earlier positive durations. When one duration is huge and the others are usable, replace that one duration with the median of the other positive durations. If no other positive duration exists, use the frame length from the parameter sets, and if that is missing use 3000 ticks at time scale `90000` for video. When `stts` has fewer durations than samples, fill the missing tail with the median of the positive durations already in the table and keep those samples. Do not drop the tail only because the time row is missing. The warning names the old sum and the new sum. Audio: the AAC frame length comes from the `esds` configuration and the `mdhd` rate.

**Success.** `repaired`. The time in the report is computed from the new durations, and the old sum is named as well.

**Fixture.** Set every video `duration` to 0. Leave `count` alone. A second file gives one video sample a huge duration and leaves the others usable. A third file lowers the video `stts` count below the sample count.

### `ctts-bad`. Composition offsets lie

**Priority:** later

**Bytes.** `ctts` is the offset from decode time to presentation time. Version 0 is an unsigned offset. Version 1 is signed. The sum of `count` must equal the sample count. Some files write negative B-frame offsets into version 0: the high bit is set, and a player sees a huge positive offset.

**Detection.** The sum of `count` is not the sample count, or the version is 0 and an entry has bit `0x80000000` set.

**Repair.** Rewrite version 0 with the high bit set as version 1 with a signed value. If the counts do not agree, drop the `ctts` box, so presentation order equals decode order, and say so in the report. Do not drop a correct `ctts`: without it, B-frames play in jumps even though the bytes are present.

**Success.** `repaired`. The pictures are the same. If `ctts` was dropped, the report warns about picture order.

**Fixture.** On a golden file that has B-frames (if the golden file has no `ctts`, add version 0 with one row covering every sample and offset `0xFFFFFFFF`). Expected: the output is version 1 with offset `-1`. A second file deliberately breaks the count, and then the box is removed.

### `ctts-past-media`. A composition offset jumps past the media

**Priority:** later

**Bytes.** After the version-0 high bit is read as a signed value, one `ctts` offset has an absolute value greater than the track media duration. A normal B-frame offset, including a small negative one, is not this case. A missing `ctts` is not this case either: the composition offset stays 0.

**Detection.** Compare each offset, after the sign fix, with the media duration from the repaired `stts` sum. An absolute value greater than that duration is damage. An absolute value that still fits in the media is kept.

**Repair.** Set each offset that jumps past the media to 0, and warn that those samples follow decode order. Keep the `ctts` box. Do not create a `ctts` when the file has none, and do not invent B-frame order.

**Success.** `repaired`. The samples stay. A normal offset, including a small negative one, is unchanged.

**Fixture.** On the faststart golden file, set the video `ctts` offset to `0x00100000` and leave the version at 0. Expected: the output offset is 0, the box remains, and the samples stay.

### `stss-bad`. The sync-sample list lies

**Priority:** later

**Bytes.** `stss` is sample numbers starting at 1, in increasing order. No `stss` box means, by ISO BMFF, that every sample is a sync sample (that is how audio works). An empty `stss` (count 0) means there are no sync samples, so video cannot start. Damage: number 0 or a number past the sample count; numbers not sorted; a number that points at a frame that is not an IDR and not an IRAP.

**Detection.** Check the range, strict increase, and, for AVC or HEVC, the NAL type of the named samples.

**Repair.** Sort an unsorted list and drop duplicates when every number is in range. Otherwise rebuild `stss` from NAL types. Do not add `stss` to an audio track.

**Success.** `repaired`. The first video picture that remains is a sync sample. If the bytes contain no sync sample, the video track is dropped, even when `stsz` was long.

**Fixture.** Replace the only `stss` entry with number `0`, and in a second file with `sample_count + 5`.

### `elst-bad`. The edit list hides the movie

**Priority:** later

**Bytes.** `elst` inside `edts`. Segment duration is in the movie time scale (`mvhd`). `media_time` is in the track time scale. `media_time = -1` is an empty edit: the picture dwells. A normal AAC `elst` often skips priming, about 2112 samples, and that must be kept. Damage: an edit does not cover the media and is not a short leading trim; an empty edit is longer than the whole movie; the edits together hide every sample.

**Detection.** Convert the edits to samples. A short leading audio skip no longer than 2112 samples at the track rate, or a video trim shorter than one GOP, counts as valid.

**Repair.** Keep a valid short skip. Delete the other `elst` boxes and present the media from zero. Do not delete an `elst` only because the box is unfamiliar.

**Success.** `repaired` when the list was removed and the samples are still there. The report says "edit list removed" or "AAC priming skip kept". If a valid list would show nothing while the media is present, this scenario applies: remove the list, and do not declare the file empty.

**Fixture.** Add a version-0 `elst` to the video track: one segment whose `media_time` is past the end of the track and whose duration is the `mvhd` duration. Expected: the output has no `elst`, and the pictures are the same.

## Duration

### `duration-mismatch`. Headers disagree with the samples

**Priority:** later

**Bytes.** `mvhd.duration`, `tkhd.duration`, and `mdhd.duration` disagree with each other and with the `stts` sum. The movie time scale and the media time scale differ, so the raw integers must not be compared. A gap larger than one sample duration is damage. A smaller gap is ordinary rounding and is left alone.

**Detection.** Convert all four values to milliseconds.

**Repair.** If the sample tables are consistent, trust them. Rewrite `mdhd` as the `stts` sum in the media time scale, and rewrite `tkhd` and `mvhd` as the maximum across tracks in the movie time scale. Repair broken tables with their own scenarios first. Do not substitute time scale `90000` when the file uses another scale.

**Success.** `repaired`. The report shows the old and new movie duration in milliseconds. Samples are not deleted.

**Fixture.** On the faststart golden file, write duration `1` into `mvhd` and both `tkhd` boxes. Leave `mdhd` and `stts` alone.

## Junk, uuid, and unknown boxes

### `free-skip-junk`. free and skip boxes

**Priority:** later

**Bytes.** Type `free` (`66 72 65 65`) or `skip` (`73 6b 69 70`). The body is zeros or scraps of an old `moov` left after the index was moved to the front. The body is not structure. A large `free` between `ftyp` and `mdat` when there is no `moov` at all is not junk. It is `moov-missing`: space reserved for the index was never filled.

**Detection.** Type `free` or `skip`, and a usable `moov` has already been found.

**Repair.** Do not copy these boxes into the output. Do not scan their body for NALs, and do not look there for a second index once a usable `moov` has been chosen.

**Success.** `repaired` only because junk was removed. The samples are the same. The report says how many `free`/`skip` bytes were dropped.

**Fixture.** Between `ftyp` and `moov` of the faststart golden file, insert a `free` of 4096 zero bytes and add 4096 to every `stco` entry.

### `uuid-policy`. A uuid box

**Priority:** later

**Bytes.** Type `uuid`, then 16 bytes of id, then data. This is how XMP, C2PA, and some encryption schemes travel. Encryption is not decided by the mere presence of `uuid`. It is decided by `encrypt-senc-pssh`: if a `pssh` or sample protection is recognized inside, this scenario does not apply.

**Detection.** Type `75 75 69 64`, the box size agrees, and the id is anything.

**Repair.** If the parent is copied rather than rebuilt, keep the `uuid` byte for byte. If `moov` is rebuilt, copy only those `uuid` boxes that lay entirely inside the old `moov` and still fit. Drop a top-level `uuid` that overlaps `mdat`. An unknown id is not a reason for `refused`.

**Success.** `unchanged` or `repaired`. The report contains the id in hex. The samples are the same.

**Fixture.** After `ftyp` of the golden file, insert a `uuid` of size 32: 16 bytes of header including the type, and 16 bytes of id `00112233445566778899aabbccddeeff`. Shift `stco`. Expected: the box is kept, and the movie is whole.

### `unknown-box-policy`. An unknown type

**Priority:** later

**Bytes.** Four type bytes in the range `0x20–0x7E`, and the type is not in the list the repair parses. Examples: `meta`, `udta`, `iods`, a vendor box. A type with a non-printable byte is not a box. That is `box-size-wrong` or junk inside a payload.

**Detection.** The header is plausible, and the type is not known.

**Repair.** Do not stop the file. Keep an unknown box inside a `moov` that is being copied, as raw bytes. Skip an unknown top-level box and record its type and size. An unknown box inside `stbl` is not a sample table. Do not fail when the known tables are intact.

**Success.** `repaired` or `unchanged`. The samples are the same. The report lists the skipped top-level types.

**Fixture.** After `ftyp`, insert a box `xyz1` of size 16 (8 bytes of header and 8 zeros). Shift `stco`. Expected: the movie is whole, and the report names type `xyz1`.

## Bytes after the last box

### `tail-extra`. Bytes after the last box

**Priority:** later

**Bytes.** The last box ends before EOF. The tail is zeros, a scrap of another file, or an incomplete header shorter than 8 bytes. This is not a size that points past EOF: the declared boxes are shorter than the file.

**Detection.** The sum of the top-level boxes is less than the file length, and the remainder does not start with a plausible box.

**Repair.** Drop zeros. Drop an incomplete header in the tail. If the tail is itself a box (it happens to contain a complete `free` or a second `moov`), parse it with the ordinary rules instead of dropping it quietly. Do not copy the tail into the output unless it produced the `moov` or `mdat` that was chosen.

**Success.** `repaired`. The samples are the same. The report gives the tail length and the first 16 bytes in hex.

**Fixture.** Append 128 bytes of `0x00` to the faststart golden file, and as a separate file append 32 bytes of `0xEE` with no header.

### `download-truncated`. The file was cut off by a download

**Priority:** first version

**Bytes.** The end of the file is not the end of a box. The last header promises more than remains, or fewer than 8 bytes are left at the end. Sometimes an HTML error is appended to the cut: the search from `ftyp-shifted` and `tail-extra` runs first, and the movie inside is still short. A typical faststart cut: `moov` is complete at the front, and `mdat` is truncated. A typical recording cut: `mdat` is nearly complete, and `moov` was not finished.

**Detection.** EOF falls inside the last box. `cut_offset` is the file length.

**Repair.** This is how the input is classified, not a separate algorithm. A complete `moov` and a short `mdat` are `mdat-truncated`. A short `moov` is `moov-truncated`. No `moov` is `moov-missing`. A short last fragment is `frag-last-incomplete`. Strip an HTML tail and name it.

**Success.** `repaired`, when the chosen scenario leaves complete samples. The report always contains `cut_offset`. `unchanged` is not used here: the file is cut.

**Fixture.** Three files from `avc-aac-faststart.mp4` and `avc-aac-moov-last.mp4`: a cut at half of `mdat`; a cut in the middle of `moov`; a cut of `mdat` plus a tail of 40 bytes `<html><title>404`.

## Fragmented MP4

A fragment is one `moof` followed immediately by one `mdat`. The initialization is `ftyp` and a `moov` with `mvex` and `trex`. The repair output is still progressive, with no `mvex`.

Flags already defined for these boxes, matching ISO BMFF:

- `tfhd`: `0x000001` base-data-offset, `0x000002` sample-description index, `0x000008` default sample duration, `0x000010` default sample size, `0x000020` default sample flags, `0x010000` duration-is-empty, `0x020000` default base is the start of this `moof`.
- `trun`: `0x000001` data-offset, `0x000004` first-sample flags, `0x000100` sample duration, `0x000200` sample size, `0x000400` sample flags, `0x000800` sample composition-time offset.

Offset base: if `tfhd` carries a base-data-offset, it is absolute. If `default-base-is-moof` is set, the base is the start of this `moof`. If a run has no `data_offset` of its own, its samples follow the previous run, and the first run starts at the base. Many broken files compute the offset from the start of `mdat`, or they forget the 8-byte header.

### `frag-moof-mdat`. Complete fragments

**Priority:** later

**Bytes.** `ftyp`, a `moov` with `mvex`/`trex`, then one or more `moof`+`mdat` pairs. Each `traf` has a `tfhd` and a `trun`. The init track has an `stsd`. Sample tables in `moov` are absent or empty: the bytes live in the fragments.

**Detection.** There is at least one complete `moof`+`mdat` pair, and the run tables agree with the `mdat` body.

**Repair.** Build a progressive file. Take the sample entry from the initialization. Write samples in decode-time order (`tfdt` when it is present, otherwise the sum of durations). One `stco`, one sample per chunk. Do not copy `mvex` into the output. Replace brands by the brand scenarios: the output is no longer `iso5` or `dash`.

**Success.** `repaired`. The sample count equals the sum of `sample_count` of every complete `trun`. The report says "fragments were gathered into a progressive file" and how many fragments were included.

**Fixture.** `fragmented-avc.mp4` with no damage.

### `frag-mfra-missing`. No index at the end

**Priority:** later

**Bytes.** The same fragmented file with no `mfra` and no `mfro`. That is normal for a DASH stream. `mfra` only helps seeking without scanning for every `moof`.

**Detection.** The last box is a fragment `mdat`, and there is no `mfra`.

**Repair.** Do not treat this as a refusal and do not invent an `mfra`. Repair as `frag-moof-mdat`. A progressive output does not need `mfra`.

**Success.** `repaired`, same samples. The report says "mfra was absent and is not required for playback".

**Fixture.** Remove the trailing `mfra` from `fragmented-avc.mp4`.

### `frag-tfhd-trun-broken`. The fragment header lies

**Priority:** later

**Bytes.** `tfhd` promises fields the box does not contain, or `default_sample_duration` and the size in `trex` are 0 while `trun` did not bring its own durations. `data_offset` points outside `mdat`. `sample_count` is larger than the `mdat` body can hold. The flags say a base-data-offset is present, and the 8 bytes of that field do not fit in the box.

**Detection.** Parse the flags and ignore fields that do not fit. Compute the run's byte range with three bases: the absolute base from `tfhd`, the start of `moof`, and the first byte after `moof`. A base is good when the complete samples land in the following `mdat`.

**Repair.** Use the good base. If none is good, keep the longest prefix of samples that does land in `mdat`, and drop the rest of the run. Take the default duration and size from `tfhd` when the flag is set, otherwise from that track's `trex`. If both are zero, the fragment has no duration: keep the sample bytes, assign a duration as in `stts-bad` (an estimate), and say so. Drop a box whose flags do not fit in its size, the whole box.

**Success.** `repaired`, when at least one complete fragment or one complete prefix remains. For each skip, the report gives the fragment number (`mfhd`) and the reason.

**Fixture.** In the first `trun` of the fragmented golden file, add 8 to `data_offset`. Second: set `sample_count` to 1000 more than the truth, and do not lengthen the box.

### `frag-last-incomplete`. The last fragment was not finished

**Priority:** later

**Bytes.** Several complete `moof`+`mdat` pairs, then either a `moof` with no `mdat`, or a `moof` and an `mdat` cut in the middle of a sample, or a cut inside the `moof` itself.

**Detection.** On the last pair, `trun` does not fit in the actual `mdat`, or `moof` was not fully read.

**Repair.** Drop the last incomplete fragment entirely. Do not pad its samples with zeros. Gather the earlier fragments as `frag-moof-mdat`. If no complete fragment remains and only the initialization is present, `refused`, "the file has only a fragment header, no media".

**Success.** `repaired` from the complete fragments. The report gives the number of the dropped fragment and `cut_offset`.

**Fixture.** Cut `fragmented-avc.mp4` at half of the last `mdat`. A second cut is in the middle of the last `moof`.

## Brands

A brand is four bytes. The major brand and the minor version sit in `ftyp` immediately after the header, then the compatible list. The repair keeps the major brand only when the output still matches it. A progressive result built from fragments does not carry brand `dash` or `iso5`.

### `brand-isom`. Major brand isom

**Priority:** later

**Bytes.** `69 73 6F 6D`. An ordinary progressive ISOBMFF file. Compatible brands are often `isom` and `mp42`.

**Detection.** The major brand is `isom`.

**Repair.** If the output is progressive and the codec does not contradict the brand, keep `isom`. Do not replace it with `avc1` only because the video is H.264: `avc1` may be added to the compatible brands.

**Success.** The brand in the report is `isom`. Samples follow the damage scenario. Frames are not touched for the sake of the brand.

**Fixture.** The faststart golden file. If its major brand is not already `isom`, rewrite those four bytes to `isom` and write `isom` and `mp42` as compatible brands.

### `brand-mp42`. Major brand mp42

**Priority:** later

**Bytes.** `6D 70 34 32`. MP4 version 2, a progressive file.

**Detection.** The major brand is `mp42`.

**Repair.** Keep `mp42` when the output is progressive. Do not require MPEG-4 Systems boxes beyond what `avc1` and `mp4a` already need.

**Success.** Same as a whole file of this brand: `unchanged`, or `repaired` for real damage. The output brand is `mp42`.

**Fixture.** Rewrite the golden major brand to `mp42`.

### `brand-avc1`. Brand avc1

**Priority:** later

**Bytes.** `61 76 63 31` as the major brand or a compatible brand. An `avc1` sample entry and `avcC` are expected, not HEVC and not audio alone.

**Detection.** The four bytes `avc1` appear in the brand list.

**Repair.** If the video track that survives is actually AVC, keep the brand among the compatible brands. If the video did not survive and only audio remains, remove `avc1` from the brands and say why. If the track is HEVC and the brand is `avc1`, do not trust the brand. Write `hvc1` from the sample entry.

**Success.** The brand does not contradict the tracks that remain.

**Fixture.** An H.264 golden file with compatible brand `avc1`. Second, a false one: the same brand on `hevc-aac.mp4`. Expected for the second: the output has no brand `avc1`.

### `brand-iso5`. Fragment brand iso5

**Priority:** later

**Bytes.** `69 73 6F 35`. A file with movie fragments: `moov` contains `mvex`. `iso6` (`69 73 6F 36`) is often beside it.

**Detection.** Brand `iso5`, or `mvex` inside `moov`.

**Repair.** After building the progressive file, write major brand `isom` and compatible brands `isom`, `mp42`, and the codec brand. Do not copy `iso5` into the output: it would promise fragments that are no longer there.

**Success.** `repaired` by the fragment rules. The report says the brand changed from `iso5` to `isom`.

**Fixture.** `fragmented-avc.mp4` with major brand `iso5`.

### `brand-dash`. Brand dash

**Priority:** later

**Bytes.** `64 61 73 68` among the compatible brands, sometimes as the major brand. `iso6` or `iso5` is usually beside it, `moov` has `mvex`, and the media is in `moof`. An init segment with no media is not a movie yet.

**Detection.** The four bytes `dash` appear in `ftyp`.

**Repair.** The same brand replacement as `brand-iso5`. Do not leave `dash` on a progressive file. If there are no media fragments, this is `frag-last-incomplete` with an empty result, not a successful DASH file.

**Success.** A progressive file with no `dash` brand, and the samples from the fragments. The report names the old brand and the new brand.

**Fixture.** Write compatible brand `dash` onto the fragmented golden file.

## Tracks

These scenarios fix what the output contains. By themselves they are not damage: a golden file may get status `unchanged`. When the same layout arrives broken, the repair must not invent a track that was not there.

### `track-video-only`. Video only

**Priority:** later

**Bytes.** One `trak`, `hdlr` = `vide`, sample entry `avc1` or `hvc1`. There is no `soun` box.

**Detection.** Exactly one video track, and no audio tracks.

**Repair.** Do not add an empty audio track and do not write silence. The movie duration equals the video.

**Success.** `unchanged` on a whole file. The report has one `vide` track.

**Fixture.** `video-only-avc.mp4`.

### `track-audio-only`. Audio only

**Priority:** later

**Bytes.** One `trak`, `hdlr` = `soun`, `mp4a` and `esds`. There is no video.

**Detection.** Exactly one audio track.

**Repair.** Do not manufacture black video. Do not add `stss`.

**Success.** The file plays as audio. The report has no video track.

**Fixture.** `audio-only-aac.mp4`.

### `track-video-aac`. Video and AAC

**Priority:** later

**Bytes.** Two tracks: `avc1` or `hvc1`, and `mp4a` with `esds`. Chunks in `mdat` are interleaved. This is the main golden file for the other scenarios.

**Detection.** There is `vide` and `soun`. The audio entry is `esds`, not `ulaw` and not `enca`.

**Repair.** If one track dies under its own scenario, the other stays. The output duration follows the survivor. Do not fill lost audio with silence, and do not drop video because AAC is missing.

**Success.** On a whole file, `unchanged`, both tracks. On a file with one track destroyed, `repaired`, and the report says which track was removed.

**Fixture.** `avc-aac-faststart.mp4`.

### `track-g711`. G.711 audio

**Priority:** later

**Bytes.** Sample entry `ulaw` (`75 6C 61 77`) or `alaw` (`61 6C 61 77`). Usually 1 channel, 8000 Hz, constant `sample_size` of 1 byte per sample. There is no `esds`. The body is raw samples, with no ADTS and no NALs. A reader that keeps a track only for `avcC` and `esds` will not see this track. That is not a repair failure.

**Detection.** The sample-entry type is `ulaw` or `alaw`.

**Repair.** Copy the sample entry and the raw bytes. Do not look for AAC frames in them. If `moov` is lost and no sample entry remains, do not recognize G.711 from the bytes: they look like noise. Audio is then reported as lost, even when video beside it was recovered. Check a constant size of 1 with the `stsz` scenario: the sample sum cannot exceed the body.

**Success.** `unchanged` or `repaired`, with the same `ulaw` or `alaw` and the same bytes that were still in the file. Success does not require a reader that only accepts `avcC` and `esds` to open the result.

**Fixture.** `g711-ulaw.mp4`: one track, time scale `8000`, `stsz.sample_size = 1`, `sample_count` equal to the payload length. Second fixture: the same file with `stco` zeroed, so repair goes through `stco-bad` and keeps the type `ulaw`.

### `track-hevc`. H.265 video

**Priority:** later

**Bytes.** Sample entry `hvc1` or `hev1`, and box `hvcC`. For `hvc1` the parameter sets live in `hvcC`. For `hev1` they may also repeat in the bitstream. The sample entry for this codec is `hvc1`. A reader that keeps a track only for `avcC` and `esds` skips it. NALs use a length prefix, not Annex B, when `hvcC` says so.

**Detection.** Type `hvc1` or `hev1`, or, in the `moov-missing` scanner, HEVC NAL types (VPS 32, SPS 33, PPS 34, IDR 19 or 20).

**Repair.** Keep `hvcC`. If the box is missing and the bitstream has VPS, SPS, and PPS, build `hvcC` and write a `hvc1` sample entry. Do not mark the track as `avc1`. Fix the output brand if only `avc1` remains there.

**Success.** An HEVC player opens the file. The report names `hvc1` or `hev1`. Checking with a reader that only keeps `avcC` and `esds` is not a valid test.

**Fixture.** `hevc-aac.mp4`. Second: delete `hvcC` from the sample entry, leave the parameter sets in the first sync sample, and repair with `avcc-missing` applied to HEVC.

### `track-empty`. A track has no samples

**Priority:** later

**Bytes.** A `trak` is present, `stsz.sample_count = 0` or the `stts` sum is 0, and `tkhd.duration` may be non-zero. The other track is normal. Or both are empty.

**Detection.** Zero samples after expanding `stts` and `stsz`. This is not a truncated `mdat`: nothing points at media bytes.

**Repair.** Do not write the empty track. If the other track is alive, write only that one and recompute `mvhd` from it. If every track is empty, `refused`, "the file has no samples". Do not confuse this with `mdat-no-index`, where the `mdat` body is long and the tables are zero: the scanner still has a chance there.

**Success.** `repaired` with one live track, and a note that the empty one was removed (id and `vide`/`soun`). Or `refused` when none are live.

**Fixture.** On the faststart golden file, zero the audio `sample_count`, clear the audio size table, leave the audio `stco` empty, and fix box sizes. Do not touch the video.

## Encryption

### `encrypt-senc-pssh`. The file is protected

**Priority:** first version

**Bytes.** Any sign of Common Encryption:

- `pssh` (`70 73 73 68`) in `moov` or in `moof`;
- `senc` (`73 65 6E 63`) in `traf` or in `moov`;
- `saiz` / `saio` next to the encryption;
- `sinf` with `tenc` inside the sample entry;
- sample-entry type `encv` or `enca`.

The `mdat` body may happen to match a clear golden file. That does not change the status. The engine has no key. Decryption is not promised by the site, the app, or `mp4recover`.

**Detection.** One such box or sample-entry type is enough. The sample bytes do not have to look like ciphertext.

**Repair.** Do not strip `senc` and hand the file back as repaired. Do not rename `encv` back to `avc1`. Do not run the NAL scanner in the hope that the cipher is "almost clear". Do not create an output file.

**Success.** Only `refused`. Reason: "the stream is encrypted (Common Encryption)". The report names the boxes that were found. `repaired` and `unchanged` are forbidden, even when a complete `ftyp` sits beside the protection.

**Fixture.** Insert a minimum `pssh` into `moov` of the faststart golden file (header, version and flags, 16 bytes of system id `01010101010101010101010101010101`, kid count 0, empty data) and fix the sizes. Leave the samples clear. Expected: `refused`, and no output file. Second fixture: in the fragmented golden file, append an `senc` to the first `traf` with `sample_count` equal to the run's sample count.

## Not an MP4

### `not-mp4`. The file is not a movie

**Priority:** first version

**Bytes.** Neither at the start nor later is there an `ftyp`, `moov`, `mdat`, or `moof` with a plausible size. Foreign signatures the first version must recognize and name:

| Start | What to say |
| --- | --- |
| `FF D8` | this is a JPEG |
| `89 50 4E 47` | this is a PNG |
| `1A 45 DF A3` | this is WebM or MKV |
| `52 49 46 46` | this is RIFF |
| `47` every 188 bytes | this is MPEG-TS |
| `<!DOCTYPE` or `<html` | this is HTML, not the tail of a truncated download |
| `%PDF` | this is a PDF |
| `PK` | this is a ZIP |
| file shorter than 8 bytes, or every byte zero | empty file |

If a foreign header is only a prefix and an `ftyp` follows, this is `ftyp-shifted`, not a refusal.

**Detection.** A search for boxes across the whole file found nothing. For a long run of garbage it is enough to see that there is no signature with a plausible size. Building a tree is not required.

**Repair.** Do not create an output MP4. Do not wrap a JPEG in an `mdat`.

**Success.** `refused`. The reason names the recognized type, or says "this is not an MP4".

**Fixture.** Four files in `testdata/repair/`: `not-mp4-jpeg.bin` starting `FF D8 FF E0`, `not-mp4-html.bin` with `<!DOCTYPE html>`, `not-mp4-zeros.bin` of 4096 zeros, `not-mp4-ts.bin` of ten packets of `0x47` plus 187 bytes of `0x00`.

## Sample entries, external data, pictures, large files

### `avcc-missing`. No decoder configuration

**Priority:** later

**Bytes.** An `avc1` track with no `avcC`, or an `avcC` that is cut and contains no SPS. The same for HEVC and `hvcC`. `stsz` and `stco` may still be complete, and the first NALs of the samples are SPS (type 7) and PPS (type 8), or, for HEVC, VPS/SPS/PPS.

**Detection.** `stsd` has no complete `avcC` or `hvcC`, and the codec, from the sample-entry type or from the NALs, is AVC or HEVC.

**Repair.** Read parameter sets from the first sync sample and from the following samples until the required sets are collected. Write `avcC` or `hvcC`. If the bitstream has no parameter sets, drop the video track. Do not touch audio beside it. Do not substitute a foreign "typical" SPS.

**Success.** `repaired`, and the video decodes with the restored configuration. The report says "avcC was built from the bitstream", or that the track was dropped.

**Fixture.** Cut the `avcC` box out of the golden `avc1` entry and fix sizes. Before that, prepend SPS and PPS to the first sync sample and fix that sample's `stsz` and the following `stco` entries.

### `dref-external`. Samples live in another file

**Priority:** later

**Bytes.** A `dref` entry `url ` (type `75 72 6C 20`) without flag `0x000001`, or with a non-empty name. Flag `0x000001` means "the bytes are in this file". Without the flag, `stco` points at another file, which a website upload does not have.

**Detection.** No `dref` entry of this track is marked self-contained.

**Repair.** Do not include the track. Do not silently open a neighboring file from the user's disk: the website receives one file. If another track is self-contained, repair it as usual.

**Success.** `repaired` only from the self-contained tracks. The external track is listed in `dropped` with reason "samples live in another file". If no such track remains, `refused` with the same reason.

**Fixture.** On the golden video track, clear the `url ` flag to 0 and write the name `other.mp4` into the box. Leave the audio self-contained.

### `heif-no-moov`. A HEIF, HEIC, or AVIF picture

**Priority:** later

**Bytes.** Major brand `mif1`, `heic`, `avif`, or `msf1`. There is a `meta` with `pitm` and `iloc`, and there is no `moov`. `mdat` or `idat` holds coded still images, not a timed sample run.

**Detection.** A brand from that list, and no `moov`. Do not confuse this with `moov-missing`: there the brand is a movie brand (`isom`, `mp42`, `avc1`) and the body looks like a NAL run, not like a HEIF item.

**Repair.** Do not build a one-frame video and do not run the NAL scanner. There is no output MP4.

**Success.** `refused`. Reason: "this is a HEIF image, not a movie", with the brand name.

**Fixture.** A short file written by hand: `ftyp` with major brand `heic` and compatible `mif1`, and a minimum `meta` box with a child `pitm`. No `mdat`. The check is the refusal, not picture decoding.

### `largesize-64`. The box size takes 8 bytes

**Priority:** later

**Bytes.** The first four bytes of the box are `00 00 00 01`, the type is usually `mdat`, and the next eight bytes are the full length. The header is 16 bytes. `co64` is almost always beside it. The file can be small: `largesize` is legal below 4 GiB as well. Read as a 32-bit size of 1, the rest of the parse is wrong.

**Detection.** The size field is 1, and `largesize` is at least 16 and agrees with the remainder of the file, or it is clipped by `box-size-past-eof`.

**Repair.** Compute offsets and bounds in 64-bit arithmetic. If the output `mdat`, header included, is below 2^32, write an ordinary 8-byte header and `stco`. Otherwise write `largesize` and `co64`. Do not drop the high bytes of the length. Until this scenario is implemented, the first version answers size `1` with `refused`, "a 64-bit box size is not supported yet", and does not set `repaired`.

**Success.** Once the scenario is implemented: `unchanged` or `repaired`, every complete sample is in place, and offsets are not truncated. Until then, success is an honest refusal, not a "repaired" file whose boundaries have slid.

**Fixture.** On the faststart golden `mdat`, set the size to `1`, insert eight bytes of the real length after the type (the old size plus 8), shift the payload, and add 8 to every `stco` entry. The file stays small.

## What this catalog does not do

The engine, the fixtures, and the tests do not appear here. There are no commands that cut a golden file: the person who builds `testdata` will write them. This catalog does not change `README.md`, `LICENSE`, `docs/ARCHITECTURE.md`, `docs/LIBRARY-GAP.md`, `docs/PRODUCT.md`, or `web/preview`.

A first version that repairs only its own scenarios returns `refused` with an explicit reason for every other id in the summary. Quietly skipping unknown damage and reporting `repaired` for it is forbidden.
