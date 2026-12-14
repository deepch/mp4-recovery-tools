# mp4-recovery-tools

Recover a broken MP4: keep as much video and audio as can still be played, and say what was dropped.

## Why

The file was cut off while recording, downloading, or copying. The `moov` header is missing, the sample tables are wrong, or `mdat` is short. A player will not open it. This program builds a new MP4 from what is left and reports what it saved.

## Who uses it

One repair engine, three fronts:

| Front | How the file is given |
| --- | --- |
| Service in the browser | Upload on the site. This is the main product. |
| macOS, Windows, Linux | Browse button in the app. |
| Console | `mp4recover repair broken.mp4 -o fixed.mp4` |

## What it stands on

The container is read and written with [github.com/deepch/vdk/format/mp4](https://github.com/deepch/vdk/tree/master/format/mp4). We extend that library for repair without changing the streaming servers that already use it.

## Status

The repository is up. Architecture, the repair-scenario catalog, the library notes, and the service preview are in review. The domain is not chosen yet.

License: MIT.

## Commands

`mp4recover repair broken.mp4 -o fixed.mp4` builds a new progressive MP4. Text goes to stdout. `--report report.json` also writes JSON, and `--report -` writes only JSON to stdout.

`mp4recover probe broken.mp4` prints the kind and the warnings and does not create a file.

`mp4recover version` prints the version.

The service starts as `mp4recover-svc` and listens on `MP4RECOVER_ADDR` (default `:8080`).
