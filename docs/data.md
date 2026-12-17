# 数据与备份

## 数据目录

服务端容器默认持久化卷位于 `/data`（由 `GUIZHI_DATA_DIR` 指定），与 Windows 桌面端 `%APPDATA%/GuiZhi/` 保持同构布局：

```text
/data/ 或 %APPDATA%/GuiZhi/
├─ data/
│  ├─ knowledge.db           # 主数据库（SQLite WAL + FTS5 + 语义向量与多块索引）
│  └─ assets/                # 导入的图片 / PDF / 音视频 / 附件
├─ config/
│  ├─ ai-models.json         # 服务商、模型与路由配置（服务端 API Key 经 GUIZHI_MASTER_KEY 加密落盘）
│  ├─ illustration-styles.json
│  ├─ mcp.json               # MCP Token 与可访问范围配置
│  └─ shortcuts.json
├─ server-backups/ 或 backups/ # 在线一致性快照（VACUUM INTO）
└─ logs/
```

## 服务端备份与桌面迁入（2.x 主线）

- **在线一致性备份**：支持 `guizhi-server backup` 命令行及 `GUIZHI_BACKUP_INTERVAL` 定时快照（对活动 WAL 库执行 `VACUUM INTO` 与媒体同步并自动清理旧份）。
- **桌面库一次性迁入**：执行 `guizhi-server import-desktop --src <桌面数据目录或 .guizhi-backup> --dest /data` 将旧单机数据、媒体、Wiki 与问答历史迁入服务端，迁移时自动清理桌面本机代理设置。
- **主密钥保管**：服务端加密存储外部模型密钥依赖 32 字节 `GUIZHI_MASTER_KEY`，请务必与备份分开离线保管；遗失后已加密凭据无法恢复。

## 备份、导出与配置迁移

- **备份 / 恢复**：在线一致性快照，手动 + 定时；恢复前会再存一份当前数据。
- **Markdown 导出**：每条一个 `.md` + YAML frontmatter，按合集分文件夹；视频步骤笔记支持显式标出缺证据与人工校正的 Markdown 导出。
- **配置迁移**：在桌面/Web 端「设置 → 数据 → 配置迁移」导出或导入设置 JSON，机密字段须加密带走，不导出本机路径类设置；导入前自动留存 `config/pre-import-<时间戳>/` 快照。
- **日志**：后台任务与错误写入 `logs/error.log`（机密字段严禁落盘，求助前仍请复核）。
