# 已知限制

提 [issue](https://github.com/Couleur-Share/GuiZhi/issues) 或功能请求前，请先确认问题不在下列边界内。

## 产品形态与平台支持

- **归知 2.x 活跃主线**：自托管纯 Go Linux 服务端（`guizhi-server`，提供 `linux/amd64` 与 `linux/arm64` 多架构 Docker 镜像与静态二进制）+ 内置 Web 端 + Remote HTTP MCP 2.0 + 鸿蒙 NEXT 客户端（`apps/capture-harmony`）+ Android 原生客户端工程（`apps/android`，Alpha 预览）。
- **Windows 桌面端进入封版维护态**：Windows Go + Viva 桌面客户端（`v0.30.x`，归档分支 `desktop-final`）仅修崩溃、数据损坏与安全漏洞，不新增桌面专属功能；仅提供 Windows 11+ x64 未签名安装包，SmartScreen 可能拦截。
- **移动端分发与功能范围**：
  - 鸿蒙 NEXT 正式签名 HAP 需在本机 DevEco / Hvigor 环境构建；Android 工程（`0.1.0-alpha.1`）暂不随 GitHub Release 分发正式签名 APK。
  - 移动端覆盖 2.0 基础闭环（扫码/令牌配对、增量同步、离线阅读、端侧登录态采集与 `/api/ask` 流式问答）；AI 隐私与预算管理、混合试搜、PDF 原页、多图校正、整理建议、回顾队列与 Wiki 冲突简报目前仅在内置 Web 端向管理员开放。
- **过渡态中转**：旧独立手机收集中转（`apps/capture-relay`、`apps/capture-web`）已进入待退役过渡态，不再扩展协议。

## 采集

- **论坛目前支持 V2EX、NGA、LINUX DO、小众软件、2Libra 与 NodeSeek**；其它站点暂无专用连接器，会退回通用网页抓取（效果通常较差）。NGA 公开帖无需登录，需登录版块仍采不到；讨论区只留楼主回复，附件图上限 80 张。
- **抖音 / 小红书依赖未公开的页面 SSR 状态**（`_ROUTER_DATA` / `__INITIAL_STATE__`），平台改版后需跟修解析器；高风控强登录平台推荐由鸿蒙 / Android 端侧容器抓取后经 `/api/capture/client-payload` 回传服务端。小红书公开免登录链路须用带 `xsec_token` 的分享链接，否则 404。
- **热门评论是限量采集**（可选 10 / 20 / 50 条），不是评论区完整镜像。
- 侧栏「平台」只覆盖采集管线登记过来源的条目；手工粘贴的笔记没有来源分组；改变组合筛选会清空跨页选择。

## AI、预算与多模态解析

- **默认保守开关**：后台自动索引、后台 Wiki 编译、混合语义试搜与所有新外发路径均默认关闭，需在内置 Web 端「设置 → AI 隐私与预算」显式授权并配置项目预算后启用。
- **三类计费口径**：预算流水区分 `budgeted`（已纳入微美元项目预算预留）、`usageOnly`（旧手动路径仅记用量）与 `localOnly`（纯本机处理，0 费用）；生图与部分转写接口不回报 token 时以供应商账单为准，连接测试会产生真实调用费用。
- **模型协议边界**：`imageGen` 适配 OpenAI 兼容与 Gemini；`embedding` 兼容 OpenAI 格式及 Google `gemini-embedding-2`；Anthropic 无生图与 embeddings 接口。
- **真实模型准确率边界**：当前端到端与浏览器验收以隔离合成数据与模拟上游验证权限、计费、保真与回跳为主；此前小样本真实嵌入找图直接命中率为 6/10（附加同条目原图后 10/10），尚未在大规模真实个人库上评估长视频、复杂版面 PDF 与多图帖的云端语义理解准确率。
- **PDF 解析边界**：纯 Go 解析器支持常见文字 PDF、FlateDecode、UTF-16BE 中文与 `/PageLabels`；复杂编码与扫描页在镜像内置 `poppler-utils` + `tesseract-ocr` 支持下可离线增强（扫描页本机 OCR 上限 20 页），加密或损坏 PDF 严格跳过且绝不直传云端。
- **离线语音转写**：`guizhi-server` 镜像不含 PyTorch ASR 权重；零云端费用离线转写需按需启用独立的 `guizhi-asr` CPU Sidecar 容器（仅限内网访问，切勿暴露公网）。

## 历史证据、Wiki 与数据

- 旧问答未保存引用片段的记录无法事后重建，界面明确标注历史降级；清除来源证据不改写回答文本。
- Wiki 冲突溯源简报优先识别数字与时效冲突并保留人工校正（T1）高优先级，绝不自动裁决。
- 多设备同步在 2.x 服务端 + 移动端通过 `/api/sync/changes` 增量同步（含删除墓碑）提供；单机 Windows 桌面端仍无多设备同步，跨设备请使用备份或通过 `guizhi-server import-desktop` 迁入 2.x 服务端。
- `GUIZHI_MASTER_KEY` 遗失后，已加密落盘的外部 API Key 等凭据无法恢复，请妥善离线备份。

## MCP

- Remote HTTP MCP 2.0 需经管理员在 Web 端签发独立 Token；未授权合集与仅本地条目完全不可见，严禁通过 MCP 删除条目或覆写原文/文字稿。
- 封版桌面端的本地 MCP 仍仅提供 FTS 全文只读检索。

更多开发约定与边界见 [AGENTS.md](../AGENTS.md)。
