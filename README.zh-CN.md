[English](README.md) · **简体中文** · [Español](README.es.md) · [Русский](README.ru.md) · [Português (Brasil)](README.pt-BR.md) · [日本語](README.ja.md) · [Deutsch](README.de.md)

# mp4-recovery-tools

此工具修复损坏的 MP4，尽可能保留仍可播放的视频和音频，报告会说明丢弃了什么。

![修复之后的本地服务，桌面宽度。](doc/img/service-desktop.png)

![同一次修复，窄宽度。](doc/img/service-narrow.png)

## 快速开始

Go 1.26 从本仓库构建该命令和本地服务。

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

修复一个文件：

```sh
mp4recover repair input.mp4 -o output.mp4
```

在本机启动服务，并在浏览器中打开：

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

页面是 `http://127.0.0.1:8080`。

## 文档

| 页面 | 涵盖的内容 |
| --- | --- |
| [指南](doc/guide.md) | 安装、CLI、服务、桌面窗口和报告 |
| [架构](doc/architecture.md) | 文件如何被修复 |
| [API](doc/api.md) | 任务和页面的 HTTP 路由 |

许可证：MIT。见 [LICENSE](LICENSE)。
