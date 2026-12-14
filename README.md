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

## Команды

`mp4recover repair broken.mp4 -o fixed.mp4` собирает новый прогрессивный MP4. Текст идёт в stdout. `--report report.json` дополнительно пишет JSON, а `--report -` пишет только JSON в stdout.

`mp4recover probe broken.mp4` печатает kind и предупреждения и не создаёт файл.

`mp4recover version` печатает версию.

Сервис запускается как `mp4recover-svc` и слушает `MP4RECOVER_ADDR` (по умолчанию `:8080`).
