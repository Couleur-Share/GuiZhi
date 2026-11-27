# 归知 2.0 · 鸿蒙 NEXT 客户端开发约定（AI 编程防坑手册）

> 目标设备：华为 Mate 80 Pro Max / 模拟器（HarmonyOS 7.0 / SDK 26.0.0，最低兼容 6.1.0 API 23）。
> 本文档沉淀了社区 AI + HarmonyOS NEXT 工程最佳实践与本项目已验证的踩坑经验，修改 `apps/capture-harmony` 前必读。

## 1. 架构与状态管理红线

1. **锁定状态管理 V1，严禁混编 V2**：本工程统一使用 V1 装饰器（`@Entry`、`@Component`、`@State`、`@Prop`、`@Link`、`@Provide`、`@Consume`、`@StorageLink`）。**禁止**在同一工程/组件内混入 `@ComponentV2`、`@Local`、`@Param`、`@ObservedV2`、`@Trace`。
2. **ArkTS 强类型铁律**：
   - 禁止 `any`、`unknown` 隐式透传、动态增删属性、`eval`、`with`。
   - 禁止未声明类型的对象字面量（`arkts-no-untyped-obj-literals`）：所有对象字面量必须先声明 `interface` 或 `class` 再实例化或显式标注返回类型。
   - 优先把纯业务逻辑放在 `entry/src/main/ets/v2/*.ts`（**零 `@kit.*` 依赖**），同一源码同时由 Node 测试与 Hvigor ArkTS 编译验证。
   - 不要修改遗留目录 `entry/src/main/ets/core/*.ts`（仍被 `apps/capture-relay/tests` 引用，改动会触发 `pnpm check:linux`）。
3. **权限与路由红线**：
   - 正式包 `module.json5` 仅保留 `INTERNET`、`DETECT_GESTURE`、`VIBRATE` 三项权限；单页面路由 `pages/Index`。
   - 设备 Bearer Token 仅存于系统 Asset Store（`DEVICE_UNLOCKED`、`SyncType.NEVER`），HTTP 客户端一律 `maxRedirects: 0`。

## 2. ArkUI & ArkWeb 高频避坑清单

1. **单节点禁止链式多个 `.bindSheet(...)`**：
   - ArkUI 单个组件节点只有一个半模态槽位，链式写多个 `.bindSheet()` 会被最后一个静默覆盖，表现为点击按钮仅闪一下无反应。
   - **正确做法**：每个半模态面板分别挂在独立的容器节点上（如多层 `Column`），并在打开时互斥关闭其他面板，`onWillDismiss` 显式调用 `action.dismiss()`。
2. **`onBackPress()` 只在 `@Entry` 根页面生效**：
   - 写在子 `@Component` 里的 `onBackPress()` 永远不会触发。凡是支持系统侧滑返回的子视图状态（如 `activeItem`、`activeWikiPage`、`selecting`），必须提升到 `pages/Index.ets` 统一拦截。
3. **禁止盲猜 `$r('sys.symbol.*')` 与资源名**：
   - 大模型极易编造 iOS SF Symbols 名称（如 `sys.symbol.sparkles` 在鸿蒙 SDK 中并不存在，会直到编译期才报错）。
   - 修改后务必运行 `pnpm test:harmony`——其中的 [arkts-guardrails.test.cjs](tests/arkts-guardrails.test.cjs) 会在 0.1 秒内直接核对本机 SDK `sysResource.js` 与 `element/color.json`。
4. **ArkWeb 深色模式与单实例复用**：
   - 仅设 `.darkMode(WebDarkMode.Auto)` 不够，HTML 必须声明 `<meta name="color-scheme" content="light dark">` 并编写 `@media (prefers-color-scheme: dark)`，否则系统深色模式下会显示刺眼白底。
   - 同一阅读页切换视图（如「原文」↔「AI 重构阅读页」）应复用同一个 `ArkWebReader` 实例切换 HTML，不要销毁重建 `Web` 组件。
   - 服务端 `/api/media/*` 需要 Bearer Token，必须经 `ArkWeb.onInterceptRequest` + `WebResourceResponse.setResponseIsReady(false)` 配合本地私有缓存回填，不可依赖 WebView 原生 `<img>` 请求。

## 3. 本地「编译 → 模拟器验证」快速闭环

1. **快速单测与静态护栏（约 25s，含 SDK 符号核验）**：
   ```powershell
   pnpm test:harmony && pnpm lint:file-size
   ```
2. **Hvigor 隔离编译（产出未签名 HAP，不污染工作区）**：
   ```powershell
   pwsh -NoProfile -File apps/capture-harmony/scripts/build.ps1 `
     -ToolsRoot 'D:\Tools\HarmonyOS\26.0.0.851\command-line-tools' `
     -Product default -Isolated -Build
   ```
   `hvigor/hvigor-config.json5` 已开启 `debugging.stacktrace: true`，编译报错时直接按堆栈修复，不盲猜。
3. **模拟器实时安装、UI 巡检与截图**（DevEco Studio 模拟器支持直接安装未签名 HAP）：
   ```powershell
   $hdc = "D:\Tools\HarmonyOS\26.0.0.851\command-line-tools\sdk\default\openharmony\toolchains\hdc.exe"
   & $hdc shell "aa force-stop com.couleurapp.guizhi.capture"
   & $hdc shell "mkdir -p /data/local/tmp/gz"
   & $hdc file send artifacts/harmony/hap/default/entry-default-unsigned.hap /data/local/tmp/gz/entry.hap
   & $hdc shell "bm install -p /data/local/tmp/gz"
   & $hdc shell "rm -rf /data/local/tmp/gz"
   & $hdc shell "aa start -a EntryAbility -b com.couleurapp.guizhi.capture -m entry"
   # 控件树与截图
   & $hdc shell "uitest dumpLayout -p /data/local/tmp/layout.json"
   & $hdc shell "snapshot_display -f /data/local/tmp/shot.jpeg"
   ```
   - 模拟器锁屏时先上滑解锁：`& $hdc shell "uitest uiInput swipe 640 2400 640 600 400"`。
   - 排查静默异常或崩溃时用 `& $hdc shell "hilog -x -P $(pidof com.couleurapp.guizhi.capture) | tail -n 80"`。
