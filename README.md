**English** · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [Русский](README.ru.md) · [Português (Brasil)](README.pt-BR.md) · [日本語](README.ja.md) · [Deutsch](README.de.md)

# mp4-recovery-tools

This tool repairs a broken MP4, keeps as much playable video and audio as it can, and the report says what was dropped.

![The local service after a repair, at a desktop width.](doc/img/service-desktop.png)

![The same repair at a narrow width.](doc/img/service-narrow.png)

## Quick start

Go 1.26 builds the command and the local service from this repository.

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

Repair a file:

```sh
mp4recover repair input.mp4 -o output.mp4
```

Start the service on this machine and open it in a browser:

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

The page is `http://127.0.0.1:8080`.

## Docs

| Page | What it covers |
| --- | --- |
| [Guide](doc/guide.md) | Install, the CLI, the service, the desktop window, and the report |
| [Architecture](doc/architecture.md) | How a file is repaired |
| [API](doc/api.md) | HTTP routes for jobs and the page |

License: MIT. See [LICENSE](LICENSE).
