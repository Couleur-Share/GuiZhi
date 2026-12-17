# MCP 接入

归知 2.x 服务端默认提供 **Remote Streamable HTTP MCP 2.0**（端点 `/mcp`），与服务端共享单进程 SQLite 写锁，消除早期独立子进程的锁竞争；封版维护的 Windows 桌面端仍保留本机只读 MCP 接入。

## Remote HTTP MCP 2.0（服务端主线）

在内置 Web 端「设置 → MCP 接入」由管理员签发独立 MCP Bearer Token，并可按合集限制可见范围、单独控制是否开启写权限（`allowWrite`）。

### 7 个正交工具

- **只读工具（默认可用）**：
  - `list_taxonomy`：列举可见合集与标签
  - `search_knowledge`：支持 `text`（全文）、`hybrid`（混合语义，需显式开启 `AllowCloudQuery`）、`transcript`（独立转写）三种检索模式，结果按三级信源分层（T1 个人真知 > T2 编译 Wiki > T3 外部剪藏）排序并附信源标记
  - `read_item`：返回条目正文、个人批注与元信息
  - `search_wiki` / `read_wiki`：检索与阅读可见范围内的编译 Wiki
- **受控写工具（仅在显式开启 `allowWrite` 时暴露）**：
  - `save_note`：以 T1 个人真知身份写入复盘/笔记，并按需创建合集与标签
  - `organize_items`：批量归类、打标、归档、更新个人批注或合并可见标签

### 权限与安全红线

- **可见即边界**：未授权合集、其下条目、关联 Wiki 以及标记为仅本地的资料对受限 Token 完全不可见。
- **禁止破坏性写操作**：严禁通过 MCP 删除条目、移入回收站或覆写原始采集正文与文字稿。
- **反向代理注意**：经 Nginx / OpenResty 反代 `/mcp` 时需关闭 `proxy_buffering` / `proxy_cache` 并延长读写超时，避免长连接中断。

## Windows 桌面端本地 MCP（封版维护态）

在桌面端「设置 → MCP 接入」可一键写入 Cursor（`~/.cursor/mcp.json`）或复制 Codex 命令，以独立只读进程访问本机数据库（仅提供 `search_knowledge` 与 `read_item` 全文只读检索）。

更多能力与边界见 [已知限制](./known-limitations.md)。
