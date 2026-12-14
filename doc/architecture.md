# Repair path

`internal/repair` runs one path for the command, the service, and the desktop window. The input file stays where it is. The output is a new progressive MP4 and a report.

```mermaid
flowchart TD
  identify[Identify the file] --> walk[Walk boxes tolerantly]
  walk --> salvage[Salvage samples]
  salvage --> rebuild[Rebuild moov]
  rebuild --> remux[Remux a progressive MP4]
  remux --> check[Check the written file]
```

## Identify the file

`internal/identify` reads at most the first 1 MiB. It does not use the container library's probe. A file is an MP4 when that window holds a plausible header for a known top-level box (`ftyp`, `moov`, `mdat`, `moof`, and the other types the sniffer lists). A plausible header of an unknown type counts only when it is the first box and the size chain from there holds. A foreign signature, a file shorter than eight bytes, or no such header is `not_mp4`.

A `moof`, `styp`, or `mvex` marks the file fragmented. The sniffer does not parse sample tables. The walk may correct that class.

## Walk boxes tolerantly

`internal/boxtree` walks the file. A bad size does not stop the walk. At the top level the walker searches forward for the next plausible `ftyp`, `moov`, `moof`, `mdat`, `free`, or `sidx` and records `bad_box_size`. A box that runs past the end of the file is cut at the bytes that exist. `mdat` is a span. Its payload is not loaded to find the next box.

The walk descends into movie and fragment containers. Depth above 32, or more than 10000 boxes at one level, stops that branch with `box_too_deep`. A complete `moov` or `moof` is parsed. A failed parse stays on the tree as `moov_truncated` or `fragment_truncated`, and samples are found by scanning instead of by the broken tables.

## Salvage samples

`internal/salvage` copies sample bytes that lie entirely inside an `mdat`. A sample that runs past the available bytes is dropped, and the warning is `sample_out_of_range` or `truncated_mdat`. Fragment samples are taken only from a `moof` that parsed, and only when the bytes sit in the paired `mdat`. Those samples are joined into one progressive track. The warning `fragmented_flattened` records that join.

Sample bytes are copied. The codec is not re-encoded. An encrypted track is recognized and not decrypted. When every track is encrypted, the repair returns `encrypted` and writes no file. A track whose media lives outside this file is dropped.

## Rebuild moov

`internal/rebuild` sets each kept sample's duration on the output timescale. Video uses 90000. Audio uses the codec sample rate. When a duration is missing, a default step is used and `duration_estimated` is set. A cut input sets `truncated`. The original `moov` is not copied into the output.

## Remux a progressive MP4

`internal/remux` writes one file. `ftyp` is first. `moov` is last. Sample bytes sit in a single `mdat` between them. A kept top-level `uuid` box is written after `ftyp`, and `moov` is still last.

```mermaid
flowchart LR
  ftyp[ftyp] --> mdat[mdat]
  mdat --> moov[moov]
```

The major brand is `isom`, or `mp42` when the input major brand was `mp42` and the file was not fragmented. An offset that does not fit in a 32-bit sample table is `file_too_large`. No file is published in that case.

`internal/check` reads the file back. It accepts the file only when `ftyp` is first, `moov` is last, there is one `mdat`, there is no `moof`, and the sample tables describe the bytes that were written. A rejection is `inconsistent_output`, and the output is removed.

## Where to read more

The scenario catalog, the container-library notes, and the longer specification stay where they are:

- [docs/REPAIR-SCENARIOS.md](../docs/REPAIR-SCENARIOS.md) is the catalog of damage cases and the success rule for each one.
- [docs/LIBRARY-GAP.md](../docs/LIBRARY-GAP.md) is the box and parser list for `github.com/deepch/vdk/format/mp4`.
- [docs/ARCHITECTURE.md](../docs/ARCHITECTURE.md) is the full specification of packages, limits, and the report contract.

This page is the path. It does not replace those files.
