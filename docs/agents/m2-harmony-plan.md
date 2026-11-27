# 归知 2.0 · M2 鸿蒙 NEXT 主力客户端施工契约

> 立项与实施日期：2026-11-27｜目标设备：华为 Mate 80 Pro Max（HarmonyOS 7.0 / SDK 26.0.0，最低兼容 6.1.0 API 23）
> 上游架构：[归知 2.0 架构与 M1 施工契约](./server-v2-plan.md) · 已上线生产服务端：`https://guizhi.couleurapp.com`

## 1. 架构决策（2026-11-27 确认）

1. **彻底切至归知 2.0 直连 `guizhi-server`**：主包直接开放「知识库 / 收集 / Wiki / 设置」四个一级页签，去除对旧 `capture-relay` 邀请码配对的依赖，不再将阅读隐藏在 `.dev` 试用包内。
2. **保留旧 `core/*.ts` 兼容边界**：`apps/capture-harmony/entry/src/main/ets/core/*.ts` 仍被仓库内过渡态的 `apps/capture-relay/tests/` 引用，本轮保持原样不破坏；所有 2.0 跨平台纯逻辑集中于 `entry/src/main/ets/v2/*.ts`（零 `@kit.*` 依赖，ArkTS 编译与 Node 测试共用同一源码）。
3. **安全与权限红线不变**：保持正式包 `module.json5` 仅申请 `INTERNET`、`DETECT_GESTURE`、`VIBRATE` 三项权限，单页面路由 `pages/Index`；设备 Bearer Token 仅存于系统 Asset Store（`DEVICE_UNLOCKED`、`SyncType.NEVER`），HTTP 客户端强制 `maxRedirects: 0` 防止凭证随重定向外发。

## 2. 分阶段模块清单（M2-1 ~ M2-4）

| 阶段 | 核心模块 | 能力范围 |
| --- | --- | --- |
| **M2-1 认证与直连底座** | `v2/ServerProtocol.ts`、`services/ServerCredentialStore.ets`、`services/ServerClient.ets`、`components/ServerConnectSheet.ets` | `Server URL + Device Bearer Token` 扫码（`guizhi://connect?...` / JSON / 链接）或手填连接；Asset Store 安全持久化；`/api/auth/me` 连通校验与 401/403/429/网络错误分级。 |
| **M2-2 增量同步与知识库** | `v2/SyncModel.ts`、`services/SyncCacheStore.ets`、`services/V2Runtime.ets`、`components/LibraryTab.ets` | `/api/sync/changes`（`items` + `wiki` + `collections` + `tags` + `tombstones`）游标分页与幂等 upsert；应用私有文件原子缓存；离线全文检索（`title`/`userNote` 高权重 + T1 > T3 信源加权）、「待消化剪藏」筛选、在线编辑 `user_note`/合集/收藏。 |
| **M2-3 正文阅读、Wiki 与 ArkWeb** | `v2/ReaderHtml.ts`、`components/ArkWebReader.ets`、`components/ItemDetailView.ets`、`components/WikiTab.ets` | 原生详情页（置顶 `user_note` 批注编辑卡、信源标注、合集/标签快捷操作）+ 内嵌 `ArkWeb` 高保真渲染（Markdown/代码块/表格/摘要，CSP 禁外部脚本，离线可用）；独立 Wiki 浏览与搜索页签。 |
| **M2-4 混合采集与端侧抓取** | `v2/ClientCaptureRouter.ts`、`components/CaptureV2Tab.ets`、`components/ClientCaptureSheet.ets`、`entryability/EntryAbility.ets` | Share Kit 与手动输入保留离线防丢草稿队列；自动拆分混合输入（链接外文字自动保留为 `userNote`）；普通链接直连 `import:enqueue`；小红书/抖音/公众号/B 站/V2EX/LINUX DO/知乎拉起持久登录态 `ArkWeb` 抽取 HTML + 平台 SSR JSON 回传 `/api/capture/client-payload`。 |

## 3. 验证与真机验收门禁

1. **自动化源码/隔离测试**：`pnpm test:harmony` 覆盖全部 `v2/*.ts` 纯逻辑、`ServerClient` HTTP 脚本测试、2.0 `Index.ets` 控制逻辑测试、Share Kit 与 dev 隔离门禁；`pnpm lint:file-size` 通过；`apps/capture-relay` 单测保持不退化。
2. **鸿蒙真实编译**：使用本机 `D:\Tools\HarmonyOS\26.0.0.851\command-line-tools` 执行 `apps/capture-harmony/scripts/build.ps1 -Isolated -Build` 输出 `default` 正式包未签名 HAP 并核对产物完整性。
3. **真机待验收清单（需签名安装至 Mate 80 Pro Max 后执行）**：
   - 扫码或手填连接 `https://guizhi.couleurapp.com` + 设备令牌，校验重启保留连接；
   - 增量同步 83 条知识 + 136 页 Wiki，开启飞行模式验证离线搜索、详情 `ArkWeb` 阅读与 Wiki 查阅；
   - 在详情页编辑 `user_note` 与切换合集/收藏，核对 Web 端即时可见；
   - 从小红书/微信/浏览器调用系统分享至归知，实测普通链接直连入队与高风控链接应用内 `ArkWeb` 登录态提取回传 `/api/capture/client-payload`。
