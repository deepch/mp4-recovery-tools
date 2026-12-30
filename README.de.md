[English](README.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [Русский](README.ru.md) · [Português (Brasil)](README.pt-BR.md) · [日本語](README.ja.md) · **Deutsch** · [Français](README.fr.md)

# mp4-recovery-tools

[![Go 1.26.0](https://img.shields.io/badge/Go-1.26.0-00ADD8?logo=go&logoColor=white)](go.mod) [![GitHub release](https://img.shields.io/github/v/release/deepch/mp4-recovery-tools)](https://github.com/deepch/mp4-recovery-tools/releases)

Dieses Werkzeug repariert eine beschädigte MP4-Datei, behält so viel abspielbares Video und Audio, wie es kann, und der Bericht sagt, was verworfen wurde.

CLI, Webdienst und Desktop-App kopieren intakte Samples ohne Transkodierung. Aus progressiven und fragmentierten MP4-Dateien entsteht eine progressive MP4-Datei. Die Beispieldatei sollte 10 Video- und 48 Audiosamples behalten.

[AVC · AAC](testdata/seed/minimal.mp4) · [HEVC](testdata/seed/hevc.mp4) · [CLI](doc/guide.md#command-line) · [HTTP](doc/api.md) · [Desktop](doc/guide.md#desktop-window)

![Der lokale Dienst nach einer Reparatur, in Desktopbreite.](doc/img/service-desktop.png)

![Dieselbe Reparatur in schmaler Breite.](doc/img/service-narrow.png)

## Schnellstart

Go 1.26.0 baut den Befehl und den lokalen Dienst aus diesem Repository.

[Downloads v0.1.2](https://github.com/deepch/mp4-recovery-tools/releases/tag/v0.1.2) · CLI / Desktop · SHA256SUMS

Die CLI meldet unabhängig vom Release-Tag `0.1.0`. Bewahren Sie das Original auf und wählen Sie neue Ausgabepfade. Testen Sie zunächst die mitgelieferte Datei.

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

Eine Datei reparieren:

```sh
./mp4recover version
./mp4recover probe testdata/seed/minimal.mp4
./mp4recover repair testdata/seed/minimal.mp4 -o output.mp4 --report report.json
```

Den Dienst auf diesem Rechner starten und in einem Browser öffnen:

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

Die Seite ist `http://127.0.0.1:8080`.

## Docker / [Compose](doc/compose.yaml)

Starten Sie jeweils nur einen Server. Docker veröffentlicht den Port nur auf der Loopback-Schnittstelle. Laden Sie das Ergebnis herunter, bevor Sie den temporären Container stoppen.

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

## Fehlersuche und Tests

Exitcode 2 kann bedeuten, dass die Ausgabedatei bereits existiert. Wählen Sie einen neuen Namen. Verschlüsselte Spuren lassen sich nicht wiederherstellen. Prüfen Sie den Bericht auch bei Erfolg auf verworfene Samples.

```sh
go vet ./...
go test ./...
```

## Dokumentation

| Seite | Was sie behandelt |
| --- | --- |
| [Anleitung](doc/guide.md) | Installation, die CLI, der Dienst, das Desktop-Fenster und der Bericht |
| [Architektur](doc/architecture.md) | Wie eine Datei repariert wird |
| [API](doc/api.md) | HTTP-Routen für Aufträge und die Seite |

Lizenz: MIT. Siehe [LICENSE](LICENSE).

[vdk](https://github.com/deepch/vdk) · [mkv_test](https://github.com/deepch/mkv_test)
