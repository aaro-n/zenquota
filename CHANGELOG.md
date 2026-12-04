# Changelog

## v0.0.1 (2026-12-05)

首个公开版本。

### 核心

- 一条命令查询多个 OpenCode Go key 的 5 小时 / 7 天 / 30 天额度，打印成一张表。
- 多账户分组：按 30 天窗口重置时间生成 `ACC` 指纹，同一账户的多个 key 一眼可见。
- 默认只显示有效 key，失败的 key 排在最后；`-invalid-mode hide|dim|show` 控制展示方式。
- 窄终端自适应：完整表 → 紧凑（7D/30D 列）→ 最小（STATUS 里保留 ● ▲）→ 极简（无进度条，尽量保留 ACC）。
- 标题与提示符按终端宽度自动精简，窄终端不再折行错位。

### 交互（`-hold` 默认开启）

- `1-9` / 账户名查看详情，`a` 全部，`r` 重新查询并显示差值（`52%+2`）。
- `c1` / `c` 复制 key 到系统剪贴板，`x` 立即清除本次复制，`-clipboard-clear 5m` 定时清理（只清自己写入的内容）。
- `t` 回到初始表格，`v/d/i` 切换过滤，`h` 完整帮助，`q`/空行/`esc` 关闭。
- 名称模糊匹配（输入 `3` 命中“项目3”），多命中列候选。
- Linux/WSL 为单键模式；macOS/Windows 为行模式（命令后回车）。

### 配置与自动化

- 多 key 来源：`-key`、`OPENCODE_GO_KEYS`、`zenquota-keys.json`（支持 JSONC 注释）。
- 配置文件 / 环境变量覆盖所有非一次性参数；优先级：命令行 > 环境变量 > 配置文件 > 默认值。
- 时区：本地 / UTC / IANA / `+08:00`；详情默认只显示本地时间，`-show-utc` 追加 UTC。
- 输出 `-json` / `-csv` / `-raw`；`-fail-on-warn -warn 85` 提供退出码 2。
- 429 礼貌重试（`-retry`，最多等 2 秒）、`-log` + `-log-level` 日志、`-ascii` 兼容模式。
- 同一 key 配置多次会自动去重；keys 文件权限过宽会提示 `chmod 600`。

### 发布物

- linux / macOS / Windows × amd64 / arm64，tar.gz（Windows 为 zip）+ `checksums.txt`。
