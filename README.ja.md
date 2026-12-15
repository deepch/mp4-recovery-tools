[English](README.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [Русский](README.ru.md) · [Português (Brasil)](README.pt-BR.md) · **日本語** · [Deutsch](README.de.md)

# mp4-recovery-tools

このツールは壊れた MP4 を修復し、再生できる動画と音声をできる限り残し、報告では破棄した内容を示します。

![修復後のローカルサービス、デスクトップ幅。](doc/img/service-desktop.png)

![同じ修復、狭い幅。](doc/img/service-narrow.png)

## クイックスタート

Go 1.26 は、このリポジトリからコマンドとローカルサービスをビルドします。

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

ファイルを修復する:

```sh
mp4recover repair input.mp4 -o output.mp4
```

このマシンでサービスを起動し、ブラウザで開く:

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

ページは `http://127.0.0.1:8080` です。

## ドキュメント

| ページ | 扱う内容 |
| --- | --- |
| [ガイド](doc/guide.md) | インストール、CLI、サービス、デスクトップウィンドウ、報告 |
| [アーキテクチャ](doc/architecture.md) | ファイルをどう修復するか |
| [API](doc/api.md) | ジョブとページの HTTP ルート |

ライセンス: MIT。[LICENSE](LICENSE) を参照。
