# 快速上手

## 归知 2.x 自托管服务端（推荐）

使用官方多架构 Docker 镜像（`linux/amd64` / `linux/arm64`），已内置 Web 端、阅读组件库、`yt-dlp`、`ffmpeg`、`tesseract-ocr` 与 `poppler-utils`：

```bash
docker pull ghcr.io/couleur-share/guizhi-server:latest
```

1. 从 [Releases](https://github.com/Couleur-Share/GuiZhi/releases) 下载对应版本的 `docker-compose.yml`（或复制 `apps/server/docker-compose.example.yml`）。
2. 在同目录新建 `.env`（权限 `0600`），配置管理密码 `GUIZHI_AUTH_TOKEN` 与 32 字节主密钥 `GUIZHI_MASTER_KEY`（可用 `openssl rand -hex 32` 生成，请妥善离线备份）。
3. 执行 `docker compose up -d`，经反向代理（如 OpenResty / Caddy，同机反代时配置 `GUIZHI_TRUST_PROXY=1`）通过 HTTPS 访问内置 Web 端。
4. 如需零云端费用离线语音转写，可按需启用可选的 `guizhi-asr` Sidecar 容器；已有 Windows 桌面资料库可通过 `guizhi-server import-desktop --src <桌面数据目录> --dest /data` 一次性迁入。

### 五步走通

1. 登录内置 Web 端，在「设置 → 模型服务」配置**主文本**与**快速**模型（按需再配嵌入、视觉、语音转写与生图，见 [模型路由](./ai-models.md)）。
2. 在「设置 → AI 隐私与预算」确认仅本地/允许云端规则与项目预算（后台自动索引、后台 Wiki 与混合试搜默认关闭）。
3. 在「设置 → 移动设备」生成配对二维码，使用鸿蒙 NEXT 客户端（`apps/capture-harmony`）或 Android 预览客户端（`apps/android`）扫码接入；或在 Web 端粘贴链接、拖入 PDF / 图片 / 音视频。
4. （可选）在「设置 → MCP 接入」签发带范围隔离的 MCP Bearer Token，接入 Cursor / Codex / Claude（详见 [MCP 接入](./mcp.md)）。
5. 积累资料后，使用「处理中心」本地整理建议与本机回顾队列、围绕本文提问、PDF 原页查看、多图整帖校正及 Wiki 增量编译与冲突溯源。

没配 AI 也能用：采集、编辑、PDF/多图原件查看、标签、全文检索、本地整理建议与备份导出都不依赖模型。

## Windows 桌面端（`v0.30.x` 封版维护态）

单机 Windows Go + Viva 桌面客户端已进入封版维护态（仅支持 Windows 11+ x64，安装包未做正式代码签名），可从 [v0.30.0 Release](https://github.com/Couleur-Share/GuiZhi/releases/tag/v0.30.0) 下载 `GuiZhi-Setup-0.30.0-x64.exe`。

采集平台与口令粘贴说明见 [采集平台](./capture-platforms.md)。

## 快捷键（桌面端 / Web 端）

| 动作 | 默认组合 | 默认作用域 |
| --- | --- | --- |
| 显示 / 隐藏应用（桌面端） | `Alt+Shift+P` | 全局 |
| 快速采集 | `Alt+Shift+N` | 应用内 |
| 搜索 | `Alt+Shift+F` | 应用内 |
| 打开设置 | `Alt+Shift+S` | 应用内 |

四个动作均可在桌面端「设置 → 快捷键」自定义组合键。
