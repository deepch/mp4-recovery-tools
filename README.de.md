[English](README.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [Русский](README.ru.md) · [Português (Brasil)](README.pt-BR.md) · [日本語](README.ja.md) · **Deutsch**

# mp4-recovery-tools

Dieses Werkzeug repariert eine beschädigte MP4-Datei, behält so viel abspielbares Video und Audio, wie es kann, und der Bericht sagt, was verworfen wurde.

![Der lokale Dienst nach einer Reparatur, in Desktopbreite.](doc/img/service-desktop.png)

![Dieselbe Reparatur in schmaler Breite.](doc/img/service-narrow.png)

## Schnellstart

Go 1.26 baut den Befehl und den lokalen Dienst aus diesem Repository.

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

Eine Datei reparieren:

```sh
mp4recover repair input.mp4 -o output.mp4
```

Den Dienst auf diesem Rechner starten und in einem Browser öffnen:

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

Die Seite ist `http://127.0.0.1:8080`.

## Dokumentation

| Seite | Was sie behandelt |
| --- | --- |
| [Anleitung](doc/guide.md) | Installation, die CLI, der Dienst, das Desktop-Fenster und der Bericht |
| [Architektur](doc/architecture.md) | Wie eine Datei repariert wird |
| [API](doc/api.md) | HTTP-Routen für Aufträge und die Seite |

Lizenz: MIT. Siehe [LICENSE](LICENSE).
