[English](README.md) · **简体中文** · [Español](README.es.md) · [Русский](README.ru.md) · [Português (Brasil)](README.pt-BR.md) · [日本語](README.ja.md) · [Deutsch](README.de.md) · [Français](README.fr.md)

# mp4-recovery-tools

[![Go 1.26.0](https://img.shields.io/badge/Go-1.26.0-00ADD8?logo=go&logoColor=white)](go.mod) [![GitHub release](https://img.shields.io/github/v/release/deepch/mp4-recovery-tools)](https://github.com/deepch/mp4-recovery-tools/releases)

此工具修复损坏的 MP4，尽可能保留仍可播放的视频和音频，报告会说明丢弃了什么。

命令行、网页服务和桌面应用会直接复制完整的样本，不进行转码。普通 MP4 和分片 MP4 都输出为普通 MP4。随附的样本应保留 10 个视频样本和 48 个音频样本。

[AVC · AAC](testdata/seed/minimal.mp4) · [HEVC](testdata/seed/hevc.mp4) · [CLI](doc/guide.md#command-line) · [HTTP](doc/api.md) · [Desktop](doc/guide.md#desktop-window)

![修复之后的本地服务，桌面宽度。](doc/img/service-desktop.png)

![同一次修复，窄宽度。](doc/img/service-narrow.png)

## 快速开始

Go 1.26.0 从本仓库构建该命令和本地服务。

[下载 v0.1.2](https://github.com/deepch/mp4-recovery-tools/releases/tag/v0.1.2) · CLI / Desktop · SHA256SUMS

CLI 显示的 `0.1.0` 与发布标签相互独立。保留原始文件并选择新的输出路径。先试用随附的样本。

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

修复一个文件：

```sh
./mp4recover version
./mp4recover probe testdata/seed/minimal.mp4
./mp4recover repair testdata/seed/minimal.mp4 -o output.mp4 --report report.json
```

在本机启动服务，并在浏览器中打开：

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

页面是 `http://127.0.0.1:8080`。

## Docker / [Compose](doc/compose.yaml)

一次只运行一个服务器。Docker 仅在本机回环地址上发布端口。停止临时容器前请下载结果。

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

## 故障排除和测试

退出码 2 可能表示输出文件已存在。请选择新名称。加密轨道无法恢复。即使成功，也要检查报告中是否有丢失的样本。

```sh
go vet ./...
go test ./...
```

## 文档

| 页面 | 涵盖的内容 |
| --- | --- |
| [指南](doc/guide.md) | 安装、CLI、服务、桌面窗口和报告 |
| [架构](doc/architecture.md) | 文件如何被修复 |
| [API](doc/api.md) | 任务和页面的 HTTP 路由 |

许可证：MIT。见 [LICENSE](LICENSE)。

[vdk](https://github.com/deepch/vdk) · [mkv_test](https://github.com/deepch/mkv_test)
