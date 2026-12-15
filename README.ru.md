[English](README.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · **Русский** · [Português (Brasil)](README.pt-BR.md) · [日本語](README.ja.md) · [Deutsch](README.de.md)

# mp4-recovery-tools

Эта утилита исправляет повреждённый MP4, сохраняет столько воспроизводимого видео и аудио, сколько может, и отчёт сообщает, что было отброшено.

![Локальная служба после исправления, на ширине рабочего стола.](doc/img/service-desktop.png)

![То же исправление на узкой ширине.](doc/img/service-narrow.png)

## Быстрый старт

Go 1.26 собирает команду и локальную службу из этого репозитория.

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

Исправить файл:

```sh
mp4recover repair input.mp4 -o output.mp4
```

Запустить службу на этой машине и открыть её в браузере:

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

Страница: `http://127.0.0.1:8080`.

## Документация

| Страница | Что охватывает |
| --- | --- |
| [Руководство](doc/guide.md) | Установка, CLI, служба, окно настольного приложения и отчёт |
| [Архитектура](doc/architecture.md) | Как исправляется файл |
| [API](doc/api.md) | HTTP-маршруты для заданий и страницы |

Лицензия: MIT. См. [LICENSE](LICENSE).
