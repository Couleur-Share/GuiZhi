<p align="center">
  <img src="docs/images/readme-hero.svg" width="1040" alt="归知 GuiZhi：自托管与本地优先的 AI 个人知识库" />
</p>

<p align="center">
  <a href="https://github.com/Couleur-Share/GuiZhi/releases"><img alt="Release" src="https://img.shields.io/github/v/release/Couleur-Share/GuiZhi?include_prereleases&style=flat-square&color=2ea043" /></a>
  <a href="#部署与使用"><img alt="Server" src="https://img.shields.io/badge/Docker_linux%2Famd64%20%7C%20arm64-1f6feb?style=flat-square" /></a>
  <a href="./LICENSE"><img alt="License" src="https://img.shields.io/badge/license-AGPL--3.0-8250df?style=flat-square" /></a>
  <a href="https://awesomemygo.dev/apps/guizhi"><img alt="Listed on Awesome MyGo" src="https://awesomemygo.dev/badge.svg" height="20" /></a>
</p>

<p align="center">
  <a href="#部署与使用">部署与使用</a> ·
  <a href="#快速上手">快速上手</a> ·
  <a href="./docs/README.md">使用文档</a> ·
  <a href="./docs/building.md">源码构建</a>
</p>

归知把网页、笔记、PDF、多图长帖和音视频收进个人知识库，用 AI 整理、检索与问答，
并将资料编织成可溯源、互相链接的 Wiki。

无需注册归知账号。2.x 主线采用 **自托管纯 Go 服务端（`guizhi-server`）+ 内置 Web 端 + Remote HTTP MCP 2.0 + 移动端原生客户端** 架构，数据与媒体保存在你自己的服务器或本机；AI 隐私规则、项目预算与外发调用默认保守关闭，按需授权启用。

<p align="center">
  <img src="docs/images/library-card.png" alt="归知知识库：卡片视图与详情面板" width="900" />
</p>

## 你可以用归知做什么

- **多端收集与同步**：支持内置 Web 端、鸿蒙 NEXT 原生客户端（`apps/capture-harmony`）与 Android 原生客户端工程（`apps/android`，Alpha 预览）；涵盖网页、PDF、本地文件以及抖音、哔哩哔哩、小红书、YouTube 与常见技术论坛。
- **可溯源的多模态笔记**：支持视频时间轴与步骤化笔记、PDF 原件页级索引与原页回跳、多图整帖保序与离线校正、个人批注（`user_note`）与三级信源秩序（T1 个人真知 > T2 编译 Wiki > T3 外部剪藏）。
- **可控的 AI 与纯本地整理**：提供按条目/合集隔离的 AI 隐私规则、微美元级项目预算与三类计费口径展示、手动混合试搜、纯本地整理建议、本机回顾队列以及不自动裁决的 Wiki 冲突溯源简报。
- **Remote HTTP MCP 2.0**：通过范围隔离的 MCP Bearer Token 接入 Cursor / Codex / Claude，支持只读检索、Wiki 查阅与显式授权的笔记写入和批量整理。

## 部署与使用

### 归知 2.x 服务端（活跃主线）

推荐使用官方多架构 Docker 镜像（`linux/amd64`、`linux/arm64`，已内置 Web 端、阅读组件库、`yt-dlp`、`ffmpeg`、`tesseract-ocr` 与 `poppler-utils`）：

```bash
docker pull ghcr.io/couleur-share/guizhi-server:latest
```

从 [Releases](https://github.com/Couleur-Share/GuiZhi/releases) 下载对应版本的 `docker-compose.yml`（或参考 [apps/server/docker-compose.example.yml](./apps/server/docker-compose.example.yml)），配置 `GUIZHI_AUTH_TOKEN` 与 32 字节 `GUIZHI_MASTER_KEY` 后执行 `docker compose up -d` 即可访问内置 Web 端。可选启用 `guizhi-asr` CPU Sidecar 获得离线语音转写。

### Windows 桌面端（`v0.30.x` 封版维护态）

单机 Windows Go + Viva 桌面客户端已进入封版维护态（归档分支 `desktop-final`，仅修崩溃、数据损坏与安全漏洞）；如需单机版可从 [Releases](https://github.com/Couleur-Share/GuiZhi/releases/tag/v0.30.0) 下载 `GuiZhi-Setup-0.30.0-x64.exe`（仅支持 Windows 11+ x64，未做代码签名）。已有桌面用户可通过 `guizhi-server import-desktop` 将资料库一次性迁入 2.x 服务端。

## 快速上手

1. 启动 `guizhi-server` 并登录内置 Web 端。
2. 打开「设置 → 模型服务」配置主文本与快速模型，并在「设置 → AI 隐私与预算」确认隐私规则与项目预算。
3. 在「设置 → 移动设备」生成配对二维码接入鸿蒙客户端，或在 Web 端粘贴链接、导入 PDF / 本地文件。
4. 积累资料后，使用「处理中心」本地整理建议 / 本机回顾队列、围绕本文提问、Wiki 编译与 Remote MCP 接入。

不配置 AI 也能使用采集、编辑、PDF/多图原件查看、标签、全文检索、本地整理建议与备份导出。
详细步骤见[快速上手](./docs/getting-started.md)。

## 文档与反馈

- [完整文档](./docs/README.md) · [功能说明](./docs/features.md) · [采集平台](./docs/capture-platforms.md)
- [模型配置](./docs/ai-models.md) · [数据与备份](./docs/data.md) · [MCP 接入](./docs/mcp.md)
- [已知限制](./docs/known-limitations.md) · [源码构建](./docs/building.md) · [更新记录](./CHANGELOG.md)
- [问题反馈](https://github.com/Couleur-Share/GuiZhi/issues) · [讨论交流](https://github.com/Couleur-Share/GuiZhi/discussions)

## 许可证与致谢

采用 [GNU AGPL v3.0](./LICENSE)（`AGPL-3.0-only`）。

应用骨架源自 [PromptHub](https://github.com/legeling/PromptHub) v0.5.9，
感谢 legeling 与所有贡献者。归属说明见 [NOTICE](./NOTICE)。
