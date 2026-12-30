[English](README.md) · [简体中文](README.zh-CN.md) · **Español** · [Русский](README.ru.md) · [Português (Brasil)](README.pt-BR.md) · [日本語](README.ja.md) · [Deutsch](README.de.md) · [Français](README.fr.md)

# mp4-recovery-tools

[![Go 1.26.0](https://img.shields.io/badge/Go-1.26.0-00ADD8?logo=go&logoColor=white)](go.mod) [![GitHub release](https://img.shields.io/github/v/release/deepch/mp4-recovery-tools)](https://github.com/deepch/mp4-recovery-tools/releases)

Esta herramienta repara un MP4 dañado, conserva tanto vídeo y audio reproducible como puede, y el informe dice qué se descartó.

La CLI, el servicio web y la aplicación de escritorio copian las muestras intactas sin transcodificar. Los MP4 progresivos y fragmentados generan un MP4 progresivo. El ejemplo debe conservar 10 muestras de vídeo y 48 de audio.

[AVC · AAC](testdata/seed/minimal.mp4) · [HEVC](testdata/seed/hevc.mp4) · [CLI](doc/guide.md#command-line) · [HTTP](doc/api.md) · [Desktop](doc/guide.md#desktop-window)

![El servicio local después de una reparación, a ancho de escritorio.](doc/img/service-desktop.png)

![La misma reparación a un ancho estrecho.](doc/img/service-narrow.png)

## Inicio rápido

Go 1.26.0 compila el comando y el servicio local desde este repositorio.

[Descargas v0.1.2](https://github.com/deepch/mp4-recovery-tools/releases/tag/v0.1.2) · CLI / Desktop · SHA256SUMS

La CLI indica `0.1.0` independientemente de la etiqueta de versión. Conserva el original y elige rutas nuevas para la salida. Prueba primero el archivo incluido.

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

Reparar un archivo:

```sh
./mp4recover version
./mp4recover probe testdata/seed/minimal.mp4
./mp4recover repair testdata/seed/minimal.mp4 -o output.mp4 --report report.json
```

Iniciar el servicio en esta máquina y abrirlo en un navegador:

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

La página es `http://127.0.0.1:8080`.

## Docker / [Compose](doc/compose.yaml)

Ejecuta un solo servidor a la vez. Docker solo publica el puerto en la interfaz local. Descarga el resultado antes de detener el contenedor temporal.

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

## Diagnóstico y pruebas

El código 2 puede indicar que el archivo ya existe. Usa otro nombre. No se pueden recuperar pistas cifradas. Incluso si el proceso termina bien, revisa las muestras descartadas en el informe.

```sh
go vet ./...
go test ./...
```

## Documentación

| Página | Qué cubre |
| --- | --- |
| [Guía](doc/guide.md) | Instalación, la CLI, el servicio, la ventana de escritorio y el informe |
| [Arquitectura](doc/architecture.md) | Cómo se repara un archivo |
| [API](doc/api.md) | Rutas HTTP de los trabajos y de la página |

Licencia: MIT. Véase [LICENSE](LICENSE).

[vdk](https://github.com/deepch/vdk) · [mkv_test](https://github.com/deepch/mkv_test)
