[English](README.md) · [简体中文](README.zh-CN.md) · **Español** · [Русский](README.ru.md) · [Português (Brasil)](README.pt-BR.md) · [日本語](README.ja.md) · [Deutsch](README.de.md)

# mp4-recovery-tools

Esta herramienta repara un MP4 dañado, conserva tanto vídeo y audio reproducible como puede, y el informe dice qué se descartó.

![El servicio local después de una reparación, a ancho de escritorio.](doc/img/service-desktop.png)

![La misma reparación a un ancho estrecho.](doc/img/service-narrow.png)

## Inicio rápido

Go 1.26 compila el comando y el servicio local desde este repositorio.

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

Reparar un archivo:

```sh
mp4recover repair input.mp4 -o output.mp4
```

Iniciar el servicio en esta máquina y abrirlo en un navegador:

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

La página es `http://127.0.0.1:8080`.

## Documentación

| Página | Qué cubre |
| --- | --- |
| [Guía](doc/guide.md) | Instalación, la CLI, el servicio, la ventana de escritorio y el informe |
| [Arquitectura](doc/architecture.md) | Cómo se repara un archivo |
| [API](doc/api.md) | Rutas HTTP de los trabajos y de la página |

Licencia: MIT. Véase [LICENSE](LICENSE).
