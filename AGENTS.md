# 归知 GuiZhi — 智能体开发约定

## 产品范围与冻结边界
- **2.0 活跃主线**：自托管服务端 `guizhi-server`（`apps/desktop-go` `-tags server`）+ 内置 Web 端（`apps/desktop/src/renderer` + `apps/desktop-go/shim/web.ts`）+ Remote HTTP MCP 2.0 + 移动端原生客户端（`apps/capture-harmony`、`apps/android`）。
- **封版/过渡边界**：Windows Viva 桌面壳（`apps/desktop-go/viva`、`native`）处于封版止损态，仅修崩溃、数据损坏与安全漏洞，不新增桌面专属功能；独立中转 `apps/capture-{relay,web}` 为待退役过渡态，不再扩展协议。

## 宿主实例与数据安全红线
- 开始前先检查是否有运行中的 `GuiZhi.exe`；严禁停止/重启用户实例，严禁按进程名批量结束 `GuiZhi.exe` 或 `node`。
- 直接运行 `GuiZhi.exe` 不带 `-userdata <临时目录>` 会读写用户真实 `%APPDATA%\GuiZhi`，严禁在验证中使用真实用户数据目录或原位覆盖正在运行的 `apps/desktop-go/out/win-x64/GuiZhi.exe`；桌面 UI 验证统一走 `pnpm shot`，与用户并行时使用独立 worktree。
- API Key、代理口令、设备/MCP Bearer Token 等机密严禁写入日志、报错原文或普通备份/Markdown 导出；离开数据目录的配置迁移机密字段必须加密。

## 错误体验与判断准则
- **加载失败不伪装成空态**：列表/目录读取失败必须记录 `loadError` 并以 `LoadErrorState` 展示原因与重试（同时经 `window.api?.log?.appError` 留痕），不可静默落成空数组误导用户。
- **批量操作逐条记账**：单条失败不得中断整批循环，也不得在存在失败项时返回整体成功；须汇总成功/失败明细并通过 `reportOperationError` / `showToast(..., { detail })` 提供可复制的逐条失败原因。
- 注释与日志用中文（或中英双语），标识符用英文；生成报告须区分源码/隔离测试、真实第三方链路与已发布状态。
- 修改 `apps/capture-{relay,web}`、`apps/capture-harmony/entry/src/main/ets/core`、`packages/shared`、根锁文件或 `scripts/wslc` 后，交付前须完成远程 `pnpm check:linux` 并通过 `verify`（仅 `prepare` 不算通过）。
