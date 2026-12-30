**English** · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [Русский](README.ru.md) · [Português (Brasil)](README.pt-BR.md) · [日本語](README.ja.md) · [Deutsch](README.de.md) · [Français](README.fr.md)

# mp4-recovery-tools

[![Go 1.26.0](https://img.shields.io/badge/Go-1.26.0-00ADD8?logo=go&logoColor=white)](go.mod) [![GitHub release](https://img.shields.io/github/v/release/deepch/mp4-recovery-tools)](https://github.com/deepch/mp4-recovery-tools/releases)

This tool repairs a broken MP4, keeps as much playable video and audio as it can, and the report says what was dropped.

The CLI, web service and desktop app copy intact samples without transcoding. Progressive and fragmented MP4 inputs produce a progressive MP4. The bundled sample should retain 10 video and 48 audio samples.

[AVC · AAC](testdata/seed/minimal.mp4) · [HEVC](testdata/seed/hevc.mp4) · [CLI](doc/guide.md#command-line) · [HTTP](doc/api.md) · [Desktop](doc/guide.md#desktop-window)

![The local service after a repair, at a desktop width.](doc/img/service-desktop.png)

![The same repair at a narrow width.](doc/img/service-narrow.png)

## Quick start

Go 1.26.0 builds the command and the local service from this repository.

[Downloads v0.1.2](https://github.com/deepch/mp4-recovery-tools/releases/tag/v0.1.2) · CLI / Desktop · SHA256SUMS

The CLI reports `0.1.0` independently of the release tag. Keep the original file and choose new output paths. Try the included sample first.

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

Repair a file:

```sh
./mp4recover version
./mp4recover probe testdata/seed/minimal.mp4
./mp4recover repair testdata/seed/minimal.mp4 -o output.mp4 --report report.json
```

Start the service on this machine and open it in a browser:

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

The page is `http://127.0.0.1:8080`.

## Docker / [Compose](doc/compose.yaml)

Run one server at a time. Docker publishes only on loopback. Download the result before stopping the temporary container.

```sh
docker build -t mp4recover:local .
docker run --rm -p 127.0.0.1:8080:8080 mp4recover:local
```

```sh
docker compose -f doc/compose.yaml up --build
```

## API

```sh
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/v1/meta
```

[MP4RECOVER_MAX_BYTES · MP4RECOVER_DIR · MP4RECOVER_TTL](doc/guide.md#local-service) · [POST /v1/jobs](doc/api.md#post-v1jobs)

## Troubleshooting and tests

Exit 2 can mean the output already exists. Choose a new name. Encrypted tracks cannot be recovered. Check the report for dropped samples even on success.

```sh
go vet ./...
go test ./...
```

## Docs

| Page | What it covers |
| --- | --- |
| [Guide](doc/guide.md) | Install, the CLI, the service, the desktop window, and the report |
| [Architecture](doc/architecture.md) | How a file is repaired |
| [API](doc/api.md) | HTTP routes for jobs and the page |

License: MIT. See [LICENSE](LICENSE).

[vdk](https://github.com/deepch/vdk) · [mkv_test](https://github.com/deepch/mkv_test)
