# 归知 2.0 架构与 M1 施工契约（Server-Core + 鸿蒙 NEXT 主力）

> 立项日期：2026-11-27｜适用范围：M1（`guizhi-server` + 内置 Web 端 + Remote HTTP MCP 2.0 + 旧库迁移）及 M2 鸿蒙 NEXT 客户端接口预留。
> 上游边界见 [产品边界](../product-scope.md)。

## 1. 目标与非目标（Non-Goals）

### 目标
1. 将 `apps/desktop-go` 中与 GUI 无关的 Go 业务内核解耦并编译为纯 Go Linux 静态二进制 `guizhi-server`（`CGO_ENABLED=0`，无 `mygo` / `viva` / `Sqlitecore.dll` 依赖），以单容器 Docker 镜像交付。
2. 直接复用 `apps/desktop/src/renderer` 经薄 HTTP/SSE shim 挂载为服务端内置 Web 端，零重写获得全平台电脑大屏界面。
3. 在服务端内核落地 `user_note`（个人批注）与三级信源秩序，以及 **Remote Streamable HTTP MCP 2.0**（含 Wiki 召回、受控 `save_note` 与 `organize_items` 知识库整理能力）。
4. 预留移动端「端侧住宅网/登录态抓取载荷提交」与增量同步接口，为 M2 复用 `apps/capture-harmony`（HarmonyOS NEXT / 7.0 原生 ArkTS + ArkWeb 阅读岛）铺平道路。

### 非目标（Non-Goals）
- **不做**多租户 SaaS（账号注册、租户隔离、对象存储多租户计费）；仅面向单租户自托管（`GUIZHI_AUTH_TOKEN` + 可选多 Scope MCP Token）。
- **不改**现有 Windows `apps/desktop-go/viva` 原生控件与像素对拍（`v0.30.x` 封版止损，保持原路径不破坏）。
- **不在**服务端容器内嵌 3 GB 本地 Python FunASR 或无头 Chromium；语音转写改走云端 ASR API（如 SenseVoice / OpenAI Whisper 兼容端点），强风控平台抓取由客户端（鸿蒙 App 内嵌 ArkWeb 或浏览器）完成并回传载荷。
- **不引入** MCP 删除条目、移入回收站或覆盖已有采集条目原始正文/文字稿的能力。

---

## 2. Go 内核依赖审计与解耦方案（M1-1）

依据 2026-11-27 静态扫描，`apps/desktop-go` 中实际与桌面强绑定的模块极少：

| 依赖类别 | 现存位置 | 2.0 服务端解耦策略 |
| --- | --- | --- |
| **GUI / 窗口外壳**（8 文件） | `main.go`、`ai_proxy.go`、`capture_browser.go`、`lifecycle_native.go`、`media_protocol.go`、`native_boot.go`、`shortcuts_native.go`、`window_ctl.go` 及整个 `viva/` | 拆分为独立入口 `cmd/guizhi-server`（Linux/全平台可编译）；服务端 `ai:httpStream` 与 `push` 改由 HTTP SSE 通道派发，不导入 `mygo` 或 `viva` |
| **MyGo SQLite 封装**（22 业务文件） | `library.go`、`knowledge_*.go`、`catalog_write.go`、`wiki*.go`、`semantic.go`、`import_*.go`、`ask_sessions.go` 等 | 抽离最小数据库接口 `sqldb.DB`（仅需 `Query`、`Exec`、`Transaction`、`Close`），提供 `modernc.org/sqlite` 实现（`go.mod` 已有 `modernc.org/sqlite v1.62.0`），WAL 模式 + `busy_timeout(8000)` + 读写分离连接池；Windows 桌面壳可保留或同样切至该适配器 |
| **系统安全存储 DPAPI** | `safestorage_windows.go`、`backup_keyprotector_windows.go`、`reading_search.go` | 服务端新增 `envKeyProtector`：由宿主机 `.env`（`0600`）注入 `GUIZHI_MASTER_KEY`（32 字节 hex/base64）经 AES-256-GCM 加密敏感配置；未配置时拒绝持久化外部明文密钥 |
| **本地工具托管** | `funasr_*.go`、`ffmpeg_manager.go`、`ytdlp_manager.go` | 服务端默认关闭本地 FunASR 安装管理；可选通过容器 PATH 或 `GUIZHI_ENABLE_YTDLP=1` 使用系统 `yt-dlp`/`ffmpeg`，默认优先云端音频转写路由 |

> **关键约束**：拆分阶段严禁破坏现有 `apps/desktop-go` 的 Windows 编译与 `go test ./...`；共用核心包可放在 `apps/desktop-go/internal/core`（或保留在共享 Go module 下通过 `//go:build` 标签隔离桌面与服务端入口），避免大面积复制粘贴导致双份维护。

---

## 3. HTTP API 与内置 Web 端契约（M1-2）

### 3.1 鉴权与网络边界
- 容器监听 `0.0.0.0:8790`（宿主机 Compose **仅绑定 `127.0.0.1:<port>`**，公网只经 1Panel OpenResty TLS 反代进入）。
- 三类凭证（互不混用）：
  1. **Web 会话 Cookie（`HttpOnly; SameSite=Lax; Secure`）**：通过 `POST /api/auth/login`（校验管理密码或主 Token）签发，供浏览器 Web 端与同源 `/api/media/*` 使用。
  2. **客户端 Bearer Token（`Authorization: Bearer <token>`）**：供鸿蒙 NEXT App 与 CLI 使用，支持多设备签发与单设备吊销（存服务端配置表）。
  3. **MCP Bearer Token**：支持独立签发「只读 Token」与「读写整理 Token」，每个 Token 绑定 `mcpScope`（可见合集与 `allowWrite`）。

### 3.2 端点设计

| 端点 | 方法 | 用途 |
| --- | --- | --- |
| `/healthz` | `GET` | 无需鉴权，仅返回 `{ "ok": true, "version": "..." }`（不泄露条目数或路径） |
| `/api/auth/login` · `/logout` · `/me` | `POST` / `GET` | Web 端登录态管理（防暴力破解限流） |
| `/api/rpc/{channel}` | `POST` | 直接复用 `Bridge.handlers[channel]`（请求体 JSON 数组 `args`，响应 JSON 结果）；仅开放 Web/服务端白名单频道，屏蔽纯桌面频道（如 `dialog:selectFolder`、`funasr:install`） |
| `/api/send/{channel}` | `POST` | 对应原 `Bridge.Send`（如中止流式生成 `ai:httpStreamAbort`） |
| `/api/events` | `GET` (SSE) | 替代原 `window.mygo.on("ipc")`，推送 `ai:httpStream:*`、导入队列进度、Wiki 编译进度与条目变更事件 |
| `/api/media/{kind}/{name}` | `GET` | 替代 `local-image://` 与 `local-video://`（严格校验文件名防路径穿越，支持 `Range` 与 `ETag` 缓存） |
| `/api/files/upload` | `POST` (`multipart/form-data`) | 替代桌面本地文件路径导入，接收 Web / 移动端上传的图片、文档与音视频 |
| `/api/capture/client-payload` | `POST` | **M2 鸿蒙混合采集核心入口**：接收客户端在住宅网/登录态下抓取的页面 HTML、平台 SSR JSON（`_ROUTER_DATA` / `__INITIAL_STATE__`）、可选音频直链或已下载音轨，以及用户的随手附言（`userNote`），直接进入服务端异步解析/转写/AI 队列并立即返回 `taskId` |
| `/api/sync/changes` | `GET` | **M2 鸿蒙离线阅读增量拉取入口**：按 `sinceUpdatedAt` + `cursor` 返回条目摘要、正文、标签、合集、Wiki 变更及删除墓碑（tombstone），支撑鸿蒙端离线缓存与本地搜索 |
| `/mcp` | `POST` / `GET` / `DELETE` | **Remote Streamable HTTP MCP 2.0** 端点（遵循 MCP 2025-11-25 规范） |
| `/*` | `GET` | 静态托管内置 Web 端（`apps/desktop/src/renderer` 构建产物 + `web-shim.ts`） |

### 3.3 内置 Web 端零重写复用（`web-shim.ts`）
对照 [apps/desktop-go/shim/electron.ts](file:///D:/Project/GuiZhi/apps/desktop-go/shim/electron.ts) 与 [media-urls.ts](file:///D:/Project/GuiZhi/apps/desktop-go/shim/media-urls.ts)：
- 新建 `apps/desktop-go/shim/web.ts` 作为 Web 构建的 `electron` 别名：
  - `ipcRenderer.invoke(ch, ...args)` → `fetch('/api/rpc/' + encodeURIComponent(ch), { method: 'POST', body: JSON.stringify(args) })`（401 自动唤起登录页）；
  - `ipcRenderer.on(ch, fn)` → 复用单条 `/api/events` `EventSource`（带断线指数退避重连）；
  - `rewriteMediaUrl` 将 `local-image://X` / `local-video://X`（含 `srcdoc` 网页快照与主题阅读页 CSP）统一改写为同源 `/api/media/images/X` 与 `/api/media/videos/X`；
  - 文件选择对话框（`dialog:selectImportFiles` / `dialog:selectImage`）在 shim 层桥接为浏览器原生 `<input type="file">` 上传至 `/api/files/upload`。

---

## 4. 数据层升级：`user_note` 与三级信源秩序（M1-3）

1. **数据库迁移（向后兼容旧桌面库）**：
   - `knowledge_items` 追加列：`user_note TEXT NOT NULL DEFAULT ''`、`source_origin TEXT NOT NULL DEFAULT ''`（枚举：`manual` 用户原创 / `agent` MCP 写入 / `capture` 外部采集；历史数据按是否存在 `source_records` 自动回填）。
   - 重建/升级 `knowledge_fts`：将 `user_note` 纳入独立 FTS 列，BM25 权重配置为 `title=10.0, user_note=10.0, tags=5.0, content=1.0`。
   - 维护删除墓碑表 `sync_tombstones(entity_type, entity_id, deleted_at)`（仅记录已彻底删除的 ID 与时间，为 M2 鸿蒙增量同步清理本地缓存提供依据）。
2. **采集附言保留**：
   - 混合输入（文字 + 链接）选择按链接采集时，将链接外的用户文字自动写入新条目的 `user_note`，不再丢弃；详情页与移动端卡片均支持独立编辑 `user_note`。
3. **三级信源分层（T1 > T2 > T3）**：
   - **T1 个人真知**：`source_origin IN ('manual', 'agent')` 或 `user_note != ''` 或经人工编辑确认的条目；
   - **T2 编译 Wiki**：`wiki_pages`；
   - **T3 外部原始剪藏**：其余未批注的外部采集条目。
   - 检索重排与 `QAEngine` / `buildAiHandoff` 上下文头部显式注入信源标记（`[信源：个人实测记录]` / `[信源：含个人批注的外部资料]` / `[信源：外部剪藏，未经人工核实]`）。
4. **「待消化剪藏」整理视角**：
   - 列表与处理中心支持筛选条件 `staleUnreviewed`（`source_origin='capture'`、超过 N 天未更新、无 `user_note`、未归合集且未收藏），便于用户快速清理或交由 Agent 经 MCP 整理。

---

## 5. Remote HTTP MCP 2.0 契约（M1-4）

单进程 `guizhi-server` 持有唯一 `Library.writeMu`，Web、移动端与 MCP 共享同一套事务与事件广播，**彻底消除多进程 SQLite 锁竞争**。

### 5.1 权限与隔离红线
- 每个 MCP Token 绑定 `mcpScope`：`mode ("all" | "selected")`、`allowedCollectionIds`、`allowUncategorized`、`allowWrite (默认 false)`。
- **可见即边界**：未授权的私有合集及其条目在所有读写工具中**完全不可见**；标签计数只统计当前 Token 可见范围内的条目；`wiki_pages` 仅当关联来源全部落在可见范围内（或无受限来源）时返回。
- **新建合集自动可见**：`mode == "selected"` 且 `allowWrite == true` 时，Agent 新建的合集自动加入该 Token 的 `allowedCollectionIds`。
- **只整不毁**：严禁提供删除、移入回收站、覆盖原始采集 `content`/`transcript`、读取配置/API Key 的工具。

### 5.2 工具列表（共 7 个正交工具，写工具仅在 `allowWrite=true` 时出现在 `tools/list`）

| 工具名 | 权限 | 核心入参与行为 |
| --- | --- | --- |
| `list_taxonomy` | 只读 | 返回可见合集列表（id、name、itemCount，含未归合集计数）与可用标签（name、colorKey、visibleItemCount） |
| `search_knowledge` | 只读 | `query`（可为空配合过滤条件遍历待整理项）、`limit`、`platform`、`collection`、`tag`、`uncategorizedOnly`、`staleOnly`、`sourceTier`；返回 id、标题、信源层级、合集、标签与 `userNote`/正文片段 |
| `read_item` | 只读 | `id`、`includeFullText`；置顶展示 `user_note` 与显式信源层级头 |
| `search_wiki` | 只读 | `query`、`limit`；查 `wiki_fts` 并做可见范围校验 |
| `read_wiki` | 只读 | `id` 或 `title`；返回编译正文、出链与可见来源列表 |
| `save_note` | 需 `allowWrite` | `title`、`content`、`userNote?`、`collection?`（名称或 ID，可 `createCollectionIfMissing`）、`tags?[]`（不存在自动创建）；自动标记 `source_origin='agent'`（T1） |
| `organize_items` | 需 `allowWrite` | `ids[]`（逐条校验可见性并逐条返回回执）：支持 `targetCollection`（可移至未分类或新建可见合集）、`addTags[]`、`removeTags[]`、`archive?`、`userNote?`（仅更新批注，绝不碰原始 `content`/`transcript`）；另支持 `mergeTags`（仅迁移可见条目上的标签关联） |

---

## 6. M2 鸿蒙 NEXT 客户端衔接约定（预留）

基于现有 [apps/capture-harmony](file:///D:/Project/GuiZhi/apps/capture-harmony)（目标真机：Mate 80 Pro Max，HarmonyOS 7.0 / SDK 26.0.0，已具备 Share Kit 入口、ArkUI 原生沉浸导航与设置框架、Asset Store 安全凭证、`.dev` 本地阅读索引雏形）：
1. **认证替换**：用 `Server URL + Bearer Token`（支持扫码从 Web 设置页一键配对）替代原 `capture-relay` 邀请码配对，凭证继续走系统 Asset Store（`SyncType.NEVER`）。
2. **采集升级**：系统分享/快捷新建先判断链接类型——普通链接直接提交服务端；高风控平台（小红书/抖音/公众号等）拉起应用内轻量 ArkWeb（持久登录态、复用手机住宅网络）静默抽取页面载荷后提交 `/api/capture/client-payload`。
3. **阅读复用**：列表/筛选/搜索/批注/AI 对话用原生 ArkUI；正文、公众号快照与「AI 重构阅读页 v3」由内嵌 `ArkWeb` 加载服务端同款阅读岛资源，并配合本地离线缓存（`/api/sync/changes`）支持飞行模式阅读。

---

## 7. 自有服务器部署与备份契约（遵循 GatewaySentry 上线规范）

- **部署目录**：`/opt/apps/guizhi/`（独立 `docker-compose.yml` + `0600` `.env`，非 root 用户，取消 capabilities，内存上限按实测配置如 512 MiB–1 GiB）。
- **网络入口**：容器端口仅绑 `127.0.0.1:<port>`，公网经 1Panel OpenResty TLS 证书反代；`/api/events` 与 `/mcp` 配置关闭 proxy buffering 与延长 `proxy_read_timeout`。
- **数据与异地备份**：
  - 持久卷挂载 `/data`（含 `knowledge.db`、媒体资产、`config/`）；
  - 每日定时在线执行 `VACUUM INTO` + 媒体增量备份至 `/opt/backups/guizhi/`（保留 14 份，自动加密推往异地对象存储并接入失败告警）。
- **旧库迁入**：提供 `guizhi-server import-desktop --src <桌面userData或.guizhi-backup> --dest /data` 一次性迁移工具，完整迁入条目、媒体、Wiki 与问答历史。
- **节点建议**：优先评估**纽约子节点**（AI 模型、Tavily、YouTube、V2EX、Remote MCP 出站无阻，手机端直连国内 HTTPS 延迟实测确认），或**腾讯云主节点**（国内手机极速直连，出站 AI 走稳定代理）。部署完成后按 `gatewaysentry-ops-docs` 写回服务页与项目指针。

---

## 8. M1 并行施工拆分与验收门禁

M1 可拆为 **公共底座先落地 + 3 个正交并行子任务 + 集成验收**：

1. **M1-0（公共层先行，串行）**：抽取 `sqldb.DB` 接口 + `modernc.org/sqlite` 实现 + `db_migrate` 追加 `user_note` / `source_origin` / `sync_tombstones` 与 FTS 升级。
2. **M1-A / M1-B / M1-C（并发实施）**：
   - **M1-A**：`cmd/guizhi-server` HTTP 服务器（鉴权、`/api/rpc/*`、`/api/events` SSE、`/api/media/*`、`/api/files/upload`、`/api/capture/client-payload`、`/api/sync/changes`、`GUIZHI_MASTER_KEY` 加密配置、旧桌面库迁入命令、Dockerfile）。
   - **M1-B**：Remote HTTP MCP 2.0（7 工具 + Token Scope 隔离 + `allowWrite` 守卫 + `aiflow` 三级信源打标与排序加权）。
   - **M1-C**：Web 前端薄壳 `shim/web.ts` + Web 登录页 + 详情侧栏 `user_note` 批注框 + `DraftMixed` 附言保留 + 「待消化剪藏」筛选视图。
3. **硬门禁验收**：
   - `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./cmd/guizhi-server` 编译通过；
   - `go vet ./...` 与 `go test -count=1 ./...` 全绿（含 MCP 越权/私有合集隔离测试、SSE 断线重连、旧库迁入端到端测试）；
   - `pnpm typecheck && pnpm test:unit` 全绿；
   - 容器内真实启动 `guizhi-server` 验证：Web 端打开旧库浏览阅读 + Cursor/Codex 经 HTTP MCP 执行检索/Wiki 查阅/`save_note`/`organize_items` + 在线 `VACUUM INTO` 备份恢复。
