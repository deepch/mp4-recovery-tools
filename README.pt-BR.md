[English](README.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [Русский](README.ru.md) · **Português (Brasil)** · [日本語](README.ja.md) · [Deutsch](README.de.md)

# mp4-recovery-tools

Esta ferramenta repara um MP4 danificado, mantém tanto vídeo e áudio reproduzível quanto consegue, e o relatório diz o que foi descartado.

![O serviço local após um reparo, em largura de desktop.](doc/img/service-desktop.png)

![O mesmo reparo em uma largura estreita.](doc/img/service-narrow.png)

## Início rápido

Go 1.26 compila o comando e o serviço local a partir deste repositório.

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

Reparar um arquivo:

```sh
mp4recover repair input.mp4 -o output.mp4
```

Iniciar o serviço nesta máquina e abri-lo em um navegador:

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

A página é `http://127.0.0.1:8080`.

## Documentação

| Página | O que cobre |
| --- | --- |
| [Guia](doc/guide.md) | Instalação, a CLI, o serviço, a janela de desktop e o relatório |
| [Arquitetura](doc/architecture.md) | Como um arquivo é reparado |
| [API](doc/api.md) | Rotas HTTP dos trabalhos e da página |

Licença: MIT. Veja [LICENSE](LICENSE).
