[English](README.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [Русский](README.ru.md) · [Português (Brasil)](README.pt-BR.md) · **日本語** · [Deutsch](README.de.md) · [Français](README.fr.md)

# mp4-recovery-tools

[![Go 1.26.0](https://img.shields.io/badge/Go-1.26.0-00ADD8?logo=go&logoColor=white)](go.mod) [![GitHub release](https://img.shields.io/github/v/release/deepch/mp4-recovery-tools)](https://github.com/deepch/mp4-recovery-tools/releases)

このツールは壊れた MP4 を修復し、再生できる動画と音声をできる限り残し、報告では破棄した内容を示します。

CLI、ウェブサービス、デスクトップアプリは、完全なサンプルを再エンコードせずにコピーします。通常の MP4 とフラグメント化された MP4 を読み込み、通常の MP4 を出力します。同梱の例では映像 10 サンプルと音声 48 サンプルが残ります。

[AVC · AAC](testdata/seed/minimal.mp4) · [HEVC](testdata/seed/hevc.mp4) · [CLI](doc/guide.md#command-line) · [HTTP](doc/api.md) · [Desktop](doc/guide.md#desktop-window)

![修復後のローカルサービス、デスクトップ幅。](doc/img/service-desktop.png)

![同じ修復、狭い幅。](doc/img/service-narrow.png)

## クイックスタート

Go 1.26.0 は、このリポジトリからコマンドとローカルサービスをビルドします。

[ダウンロード v0.1.2](https://github.com/deepch/mp4-recovery-tools/releases/tag/v0.1.2) · CLI / Desktop · SHA256SUMS

CLI が表示する `0.1.0` はリリースタグとは別の番号です。元ファイルを保管し、出力先には新しいパスを指定してください。まず同梱のサンプルで試してください。

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

ファイルを修復する:

```sh
./mp4recover version
./mp4recover probe testdata/seed/minimal.mp4
./mp4recover repair testdata/seed/minimal.mp4 -o output.mp4 --report report.json
```

このマシンでサービスを起動し、ブラウザで開く:

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

ページは `http://127.0.0.1:8080` です。

## Docker / [Compose](doc/compose.yaml)

サーバーは一度に一つだけ起動してください。Docker はループバックのみにポートを公開します。一時コンテナを停止する前に結果をダウンロードしてください。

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

## トラブルシューティングとテスト

終了コード 2 は出力ファイルがすでにある場合にも返ります。別の名前を指定してください。暗号化されたトラックは復元できません。成功時もレポートで欠落したサンプルを確認してください。

```sh
go vet ./...
go test ./...
```

## ドキュメント

| ページ | 扱う内容 |
| --- | --- |
| [ガイド](doc/guide.md) | インストール、CLI、サービス、デスクトップウィンドウ、報告 |
| [アーキテクチャ](doc/architecture.md) | ファイルをどう修復するか |
| [API](doc/api.md) | ジョブとページの HTTP ルート |

ライセンス: MIT。[LICENSE](LICENSE) を参照。

[vdk](https://github.com/deepch/vdk) · [mkv_test](https://github.com/deepch/mkv_test)
