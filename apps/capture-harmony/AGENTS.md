# 归知 2.0 · 鸿蒙 NEXT 客户端开发约定（AI 编程防坑手册）

> 目标设备：华为 Mate 80 Pro Max / 模拟器（HarmonyOS 7.0 / SDK 26.0.0，compatibleSdkVersion & targetSdkVersion 均为 26.0.0）。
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
4. **禁止页面/页签切换自动弹出输入法**：
   - ArkUI 默认开启 `setAutoFocusTransfer(true)` 且 `TextInput`/`TextArea` 默认 `enableKeyboardOnFocus(true)`，若列表/页面首个可获焦控件是搜索框（如 `WikiTab`、`LibraryTab`），首次切页或返回时会直接拉起软键盘。
   - **正确做法**：`Index.ets` 启动时关闭 `getFocusController().setAutoFocusTransfer(false)`，切页/进出详情/打开弹层时调用 `clearFocus()`；所有非主动撰写类 `TextInput` / `TextArea` 必须显式声明 `.defaultFocus(false).enableKeyboardOnFocus(false)`（仅允许用户显式点击输入框时拉起键盘）。
5. **ArkWeb 深色模式与单实例复用**：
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
   - **硬门禁（防模拟器滞留旧包）**：凡修改 `apps/capture-harmony` 界面或逻辑，只要检测到本地模拟器在线（`& $hdc list targets` 含 `127.0.0.1:5555`），**在最后一轮代码修改与编译完成后、向用户汇报交付前，必须自动将最新 HAP 覆盖安装到模拟器、重新拉起 `EntryAbility` 并截图核验画面已生效**；严禁只跑完离线编译而把旧包留在模拟器里让用户人工追问。
   - **标准安装与启动序列**（直接用 `hdc install -r`，不要手建 `/data/local/tmp/gz` 调 `bm install -p`，后者因 `750` 目录权限会报 `9568269 install file path invalid`；且 `install -r` 后停顿 1 秒待包管理收尾再 `aa start`，避免刚拉起就被异步清场）：
   ```powershell
   $hdc = "D:\Tools\HarmonyOS\26.0.0.851\command-line-tools\sdk\default\openharmony\toolchains\hdc.exe"
   & $hdc shell "aa force-stop com.couleurapp.guizhi"
   & $hdc install -r "D:\Project\GuiZhi\artifacts\harmony\hap\default\entry-default-unsigned.hap"
   Start-Sleep -Seconds 1
   & $hdc shell "aa start -a EntryAbility -b com.couleurapp.guizhi -m entry"
   Start-Sleep -Seconds 2
   # 截图与控件树核验
   devecocli ui screenshot --device "Mate 90 Pro" --path ./artifacts/shot.png
   & $hdc shell "uitest dumpLayout -p /data/local/tmp/layout.json"
   ```
   - 模拟器锁屏时先上滑解锁：`& $hdc shell "uitest uiInput swipe 640 2400 640 600 400"`。
   - 排查静默异常或崩溃时用 `& $hdc shell "hilog -x -P $(pidof com.couleurapp.guizhi) | tail -n 80"`。

## 4. `devecocli`（DevEco CLI）辅助工作流与边界

本机全局安装的 `@deveco/deveco-cli` 已自动对接 DevEco Studio `26.0.0.851` 与本地 HarmonyOS 7.0（SDK 26.0.0）离线文档库，适合按需调用以下四类能力：

1. **离线查官方 SDK 26.0.0 文档（写陌生 Kit / ArkUI / ArkWeb API 前先查，不盲猜）**：
   ```powershell
   devecocli docs search <关键词> --catalog harmonyos-references --limit 5
   devecocli docs read <documentId>
   ```
   可用 `--catalog`：`harmonyos-guides`、`harmonyos-references`、`best-practices`、`harmonyos-faqs`、`harmonyos-releases`、`harmonyos-roadmap`。
2. **官方 Code Linter 静态检查**（配置见 [code-linter.json5](code-linter.json5)，在 `apps/capture-harmony` 下运行）：
   ```powershell
   devecocli check lint --incremental          # 仅查 Git 未提交改动
   devecocli check lint --limit 30             # 全量 ArkTS 规范/性能/安全检查
   ```
3. **跨 SDK 版本 API 兼容性扫描**：
   ```powershell
   devecocli check compat versions
   devecocli check compat --source-version "<src>" --target-version "HarmonyOS_26.0.0_Release"
   ```
4. **模拟器生命周期与简化 UI 树巡检**（自动识别本地 `Mate 90 Pro` / `Mate X7` / `MatePad Pro 13` 等 26.0.0 模拟器，无需打开 DevEco Studio）：
   ```powershell
   devecocli emulator list
   devecocli emulator start "Mate 90 Pro"
   devecocli ui layout --mode simplified --device "Mate 90 Pro"
   devecocli ui screenshot --device "Mate 90 Pro" --path ./artifacts/shot.png
   devecocli log --crash --bundle-name com.couleurapp.guizhi
   ```
   > 注意：
   > - AI Agent 命令运行在隔离桌面（`WinSta0\exebox-*`）且 `devecocli 1.3.0-stable` 内部以 `windowsHide: true` 拉起 `Emulator.exe`：由 Agent 启动的模拟器仅适合无头自动化验证（`hdc`/`devecocli ui screenshot`），用户主桌面不可见；且需以 daemon 常驻会话守住 `Emulator` 进程以防 Job Object 回收。
   > - 需要用户在主桌面**肉眼可见并手动操作**模拟器时，请用户在自己的终端执行 `Start-Process "C:\Program Files\Huawei\DevEco Studio\tools\emulator\Emulator.exe" -ArgumentList '-start', '"Mate 90 Pro"', '-bootmode', 'snapshot'`（同样无需打开 DevEco Studio），启动后 Agent 可直接复用 `127.0.0.1:5555`。

**必须坚守的边界（不以 `devecocli` 替代）**：
- **真机安装/控制**：一律继续用 [scripts/device.ps1](scripts/device.ps1)（保留默认仅操作 `.dev` 开发包、拒绝误覆盖正式包、独立 `18710` hdc 端口的护栏），不要用 `devecocli run` 直接推真机。
- **隔离编译**：继续优先用 [scripts/build.ps1](scripts/build.ps1) 的 `-Isolated -Build`，避免污染工作区。
- **V1 红线最高优先级**：即使官方文档或 `devecocli skills` 偏向状态管理 V2，本工程仍严禁混编 V2，一切以第 1 节为准。
- **不全局常驻 `deveco-mcp`**：`devecocli serve mcp` 会常驻 ArkTS/C++ LSP 进程（默认 8GB 上限），非鸿蒙会话不要配置为全局 MCP；确需单工程接入时设为项目级并配置 `DEVECO_CLI_CPP_ENABLED=false`。

