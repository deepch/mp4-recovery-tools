[English](README.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · **Русский** · [Português (Brasil)](README.pt-BR.md) · [日本語](README.ja.md) · [Deutsch](README.de.md) · [Français](README.fr.md)

# mp4-recovery-tools

[![Go 1.26.0](https://img.shields.io/badge/Go-1.26.0-00ADD8?logo=go&logoColor=white)](go.mod) [![GitHub release](https://img.shields.io/github/v/release/deepch/mp4-recovery-tools)](https://github.com/deepch/mp4-recovery-tools/releases)

Эта утилита исправляет повреждённый MP4, сохраняет столько воспроизводимого видео и аудио, сколько может, и отчёт сообщает, что было отброшено.

CLI, веб-сервис и настольное приложение копируют целые сэмплы без перекодирования. На входе возможен обычный или фрагментированный MP4, на выходе — обычный MP4. На тестовом файле должны сохраниться 10 видеосэмплов и 48 аудиосэмплов.

[AVC · AAC](testdata/seed/minimal.mp4) · [HEVC](testdata/seed/hevc.mp4) · [CLI](doc/guide.md#command-line) · [HTTP](doc/api.md) · [Desktop](doc/guide.md#desktop-window)

![Локальная служба после исправления, на ширине рабочего стола.](doc/img/service-desktop.png)

![То же исправление на узкой ширине.](doc/img/service-narrow.png)

## Быстрый старт

Go 1.26.0 собирает команду и локальную службу из этого репозитория.

[Загрузки v0.1.2](https://github.com/deepch/mp4-recovery-tools/releases/tag/v0.1.2) · CLI / Desktop · SHA256SUMS

Версия CLI `0.1.0` не зависит от тега релиза. Сохраните исходный файл и выберите новые пути для результатов. Сначала попробуйте пример из репозитория.

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

Исправить файл:

```sh
./mp4recover version
./mp4recover probe testdata/seed/minimal.mp4
./mp4recover repair testdata/seed/minimal.mp4 -o output.mp4 --report report.json
```

Запустить службу на этой машине и открыть её в браузере:

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

Страница: `http://127.0.0.1:8080`.

## Docker / [Compose](doc/compose.yaml)

Запускайте только один сервер одновременно. Docker открывает порт только на петлевом интерфейсе. Скачайте результат до остановки временного контейнера.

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

## Диагностика и тесты

Код выхода 2 может означать, что файл уже существует. Выберите другое имя. Зашифрованные дорожки восстановить нельзя. Даже при успешном завершении проверьте потери в отчёте.

```sh
go vet ./...
go test ./...
```

## Документация

| Страница | Что охватывает |
| --- | --- |
| [Руководство](doc/guide.md) | Установка, CLI, служба, окно настольного приложения и отчёт |
| [Архитектура](doc/architecture.md) | Как исправляется файл |
| [API](doc/api.md) | HTTP-маршруты для заданий и страницы |

Лицензия: MIT. См. [LICENSE](LICENSE).

[vdk](https://github.com/deepch/vdk) · [mkv_test](https://github.com/deepch/mkv_test)
