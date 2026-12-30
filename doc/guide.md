# Guide

./mp4recover keeps as much playable video and audio as a broken MP4 still has. The report names what was kept and what was dropped. The same engine serves the command, the local service, and the desktop window.

## Install

The module requires Go 1.26.0 or later.

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

`./mp4recover version` prints `0.1.0` from the [CLI constant](../internal/cli/cli.go). Use the archive name and SHA256SUMS from [v0.1.2](https://github.com/deepch/mp4-recovery-tools/releases/tag/v0.1.2) to identify a downloaded build. The release tag and the CLI string differ.

The desktop window is `cmd/mp4recover-desktop`. That package is built only with the `desktop` tag, and it links [Wails](https://github.com/wailsapp/wails) v2. A plain `go test ./...` does not compile it and does not open a window.

```sh
go build -tags desktop -o mp4recover-desktop ./cmd/mp4recover-desktop
```

## Command line

```sh
./mp4recover repair input.mp4 -o output.mp4
./mp4recover probe input.mp4
./mp4recover version
```

`repair` reads `input.mp4` and writes a new progressive MP4 at the `-o` path. The input file is not changed. Text goes to stdout. The log goes to stderr.

| Flag | Meaning |
| --- | --- |
| `-o`, `--output` | Output path. Required. |
| `--report` | Also write the JSON report. `--report -` writes only JSON to stdout. |
| `--force` | Replace an output file or a report file that already exists. |
| `--scan-limit` | How many bytes from the start to search while resynchronizing boxes. The default is the whole file. |

`probe` prints the kind (`progressive`, `fragmented`, or `unknown`) and the walk warnings. It does not write an MP4.

| Exit | Meaning |
| --- | --- |
| 0 | The output file was written, or `probe` accepted the file. Warnings are still exit 0. |
| 2 | Usage, or the output already exists and `--force` was not set. |
| 3 | `not_mp4`. |
| 4 | Nothing playable was kept, including when the only tracks are `encrypted`. |
| 5 | The file that was built failed its own check. |
| 6 | The input is over the size limit, or a sample offset does not fit in 32 bits (`file_too_large`). |
| 1 | Another I/O error. |

The size limit is `MP4RECOVER_MAX_BYTES`. The default is 2147483648 (2 GiB).

## Local service

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

Open `http://127.0.0.1:8080`. The idle screen says **Browse**. Choose a file, or drop one onto the page. The service stores the upload, repairs it, and polls until the job is `succeeded` or `failed`. There is no percent: the share that can be kept is known only at the end.

On success the heading is **Saved** or **Saved in part**, and **Download** fetches the new file. The download name ends in `.recovered.mp4`.

The finished page lists input bytes, bytes kept, duration, each track's samples kept and samples dropped, and the warning codes. One chart compares samples kept with samples dropped. A bar shows the file in order, then the box list shows each box type, offset, and size. The heading is green when samples were kept and nothing was dropped, and amber when part of the file was dropped. A failure is red.

| Variable | Default | Meaning |
| --- | --- | --- |
| `MP4RECOVER_ADDR` | `:8080` | Listen address. |
| `MP4RECOVER_DIR` | `$TMPDIR/mp4recover` | Job directory, mode `0700`. |
| `MP4RECOVER_MAX_BYTES` | `2147483648` | Largest accepted upload. |
| `MP4RECOVER_WORKERS` | `1` | Repairs that run at once. Further jobs stay `queued`. |
| `MP4RECOVER_TTL` | `24h` | Age after which a finished job directory is deleted. |
| `MP4RECOVER_SHUTDOWN` | `30s` | How long to wait after SIGINT or SIGTERM. |
| `MP4RECOVER_ALLOW_LOCAL_PATH` | off | Accept JSON `local_path`. Leave this off for a shared service. |
| `MP4RECOVER_LOG` | text | Set to `json` for JSON logs. |

`GET /healthz` returns the text `ok`. The routes are in [doc/api.md](api.md).

## Desktop window

The window title is `mp4recover`. It is 960 by 800. The process listens on `127.0.0.1` at a free port, serves the same page as the service, and allows `local_path` only for that process. `GET /v1/meta` then reports `shell` as `desktop`.

**Browse** opens the system file dialog and sends that path. The service page, when `shell` is `server`, uses a file input and a multipart upload instead. **Download** in the window opens the system save dialog and copies the finished file there. The service page uses a link to the output instead.

The window deletes its job directory when it exits. Drag-and-drop onto the window is off. Dropping a file works on the service page in a browser.

## How to read the report

The heading is **Saved** when the file was not cut and the duration was not estimated. The heading is **Saved in part** when the tail was cut or a duration was estimated. Both headings mean a playable file was written, and the lines under the heading say what was dropped.

```text
Saved in part
kept 12.4 MB of 40.0 MB from the input file
duration about 00:01:12
tracks: video avc1, samples 1800, dropped 40; audio mp4a, samples 3400, dropped 12
warning: truncated_mdat
```

`about` appears only when the duration was estimated. Each warning is a code. `samples` is what was copied. `dropped` is what was left out of that track. The JSON report has the same facts:

| Field | Meaning |
| --- | --- |
| `input_bytes`, `output_bytes`, `bytes_kept` | Sizes of the input, the new file, and the sample bytes copied into it. |
| `duration_estimate_ms` | Longest track, in milliseconds. |
| `duration_estimated` | A sample duration was filled in because the tables did not supply one. |
| `truncated` | The input was cut, or a box ran past the bytes on disk. |
| `tracks` | Kind, codec, samples kept, samples dropped, timescale, and duration. |
| `warnings` | `{ "code", "offset", "detail" }`. `offset` and `detail` are omitted when empty. |

When nothing was dropped and there are no warnings, the page adds: "No bytes were dropped, and there are no warnings."

A refusal writes no output file. The command logs the code on stderr. The page shows the code. `not_mp4` means the bytes are not an MP4. `encrypted` means no playable track remains because the tracks are encrypted. `nothing_kept` means an MP4 was recognized and no complete sample of a supported codec was kept.
