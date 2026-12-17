# 从源码构建

- **归知 2.0 服务端与内置 Web 端**：纯 Go（`CGO_ENABLED=0`，`-tags server`）+ React 前端（`pnpm build:web`），支持 Linux / Docker 容器部署（见 `apps/server/Dockerfile`）。
- **Windows 桌面壳（封版维护态）**：官方仅为 Windows 11+ x64 提供安装包与维护支持（Go + Viva / WebView2），不提供 Linux / macOS 桌面安装包。

## 常用命令

```bash
pnpm lint                # 文件行数门禁 + i18n + ESLint
pnpm typecheck           # 全工作区 TypeScript 类型检查
pnpm test:unit           # 校验脚本 + 渲染层单测 + jsrc 单测
pnpm test:harmony        # 鸿蒙 NEXT 客户端逻辑单测与 ArkTS 静态护栏
pnpm shot                # Windows 桌面壳隔离构建与离屏 UI 截图
```
