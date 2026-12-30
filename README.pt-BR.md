[English](README.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [Русский](README.ru.md) · **Português (Brasil)** · [日本語](README.ja.md) · [Deutsch](README.de.md) · [Français](README.fr.md)

# mp4-recovery-tools

[![Go 1.26.0](https://img.shields.io/badge/Go-1.26.0-00ADD8?logo=go&logoColor=white)](go.mod) [![GitHub release](https://img.shields.io/github/v/release/deepch/mp4-recovery-tools)](https://github.com/deepch/mp4-recovery-tools/releases)

Esta ferramenta repara um MP4 danificado, mantém tanto vídeo e áudio reproduzível quanto consegue, e o relatório diz o que foi descartado.

A CLI, o serviço web e o aplicativo para desktop copiam amostras intactas sem transcodificação. Arquivos MP4 progressivos ou fragmentados geram um MP4 progressivo. O exemplo deve manter 10 amostras de vídeo e 48 de áudio.

[AVC · AAC](testdata/seed/minimal.mp4) · [HEVC](testdata/seed/hevc.mp4) · [CLI](doc/guide.md#command-line) · [HTTP](doc/api.md) · [Desktop](doc/guide.md#desktop-window)

![O serviço local após um reparo, em largura de desktop.](doc/img/service-desktop.png)

![O mesmo reparo em uma largura estreita.](doc/img/service-narrow.png)

## Início rápido

Go 1.26.0 compila o comando e o serviço local a partir deste repositório.

[Downloads v0.1.2](https://github.com/deepch/mp4-recovery-tools/releases/tag/v0.1.2) · CLI / Desktop · SHA256SUMS

A CLI exibe `0.1.0` independentemente da tag da versão. Guarde o original e escolha novos caminhos de saída. Experimente primeiro o arquivo incluído.

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

Reparar um arquivo:

```sh
./mp4recover version
./mp4recover probe testdata/seed/minimal.mp4
./mp4recover repair testdata/seed/minimal.mp4 -o output.mp4 --report report.json
```

Iniciar o serviço nesta máquina e abri-lo em um navegador:

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

A página é `http://127.0.0.1:8080`.

## Docker / [Compose](doc/compose.yaml)

Execute apenas um servidor por vez. O Docker publica a porta apenas na interface local. Baixe o resultado antes de parar o contêiner temporário.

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

## Diagnóstico e testes

O código 2 pode indicar que a saída já existe. Use um novo nome. Não é possível recuperar faixas criptografadas. Mesmo em caso de sucesso, verifique as amostras descartadas no relatório.

```sh
go vet ./...
go test ./...
```

## Documentação

| Página | O que cobre |
| --- | --- |
| [Guia](doc/guide.md) | Instalação, a CLI, o serviço, a janela de desktop e o relatório |
| [Arquitetura](doc/architecture.md) | Como um arquivo é reparado |
| [API](doc/api.md) | Rotas HTTP dos trabalhos e da página |

Licença: MIT. Veja [LICENSE](LICENSE).

[vdk](https://github.com/deepch/vdk) · [mkv_test](https://github.com/deepch/mkv_test)
