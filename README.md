# zenquota

[![CI](https://github.com/aaro-n/zenquota/actions/workflows/ci.yml/badge.svg)](https://github.com/aaro-n/zenquota/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/aaro-n/zenquota)](https://github.com/aaro-n/zenquota/releases)
[![Go](https://img.shields.io/badge/go-1.21%2B-00ADD8)](go.mod)
[![License](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

OpenCode Go 多账户额度小工具：一条命令把多个 key（多个账户）的 5 小时 / 7 天 / 30 天额度打印成一张表，还能交互式查看单个 key 的详情。

- 一次性进程：不常驻、不轮询、不写缓存，适合绑成编辑器快捷键
- 多账户：同一个账户的多个 key 自动按“30 天周期结束时间”分组，一眼看出谁是谁
- 默认只看有效 key：失败的 key（401/403/429…）默认隐藏，`-show-invalid` 可显示且总排在最后
- 窄终端自适应：完整表 → 紧凑（独立 7D/30D 列）→ 最小（5H 进度条 + STATUS 里的 ● ▲）→ 极简（无进度条，ACC 能放下就保留）
- 交互详情：序号/名称看详情，`a` 全部，`c1` 直接复制 key 到系统剪贴板，`r` 重新查询并显示差值
- 可选日志（`-log`）、ASCII 兼容模式（`-ascii`）、429 礼貌重试（`-retry`）
- 名称模糊匹配：输入 `3` 命中“项目3”时先建议，回车确认（10s 超时）
- 零依赖：只用 Go 标准库，单文件二进制

数据来源（与 VS Code 扩展状态栏口径一致）：

```http
GET https://opencode.ai/zen/go/v1/usage
Authorization: Bearer <OpenCode Go API key>
```

返回 5 小时（rolling）/ 7 天（weekly）/ 30 天（monthly）三个窗口的**已用百分比**、重置时间与 `useBalance`（额度耗尽后回退 Zen 余额）。key 无有效套餐时返回 `401`。

## 安装

从 [Releases](https://github.com/aaro-n/zenquota/releases) 下载对应平台的压缩包，解压后把可执行文件放到 `PATH`。

- **正式版**（如 `v0.0.1`）只放版本化文件：`zenquota_<version>_<os>_<arch>.tar.gz` / `.zip`
- **`latest-assets`** 预发布放：6 个稳定别名 + `zenquota_test_linux_amd64.tar.gz`（最新 main 测试包）+ 统一的 `checksums.txt`（覆盖以上 7 个文件）；每次正式发布/每次 main 推送时原地更新（`--clobber`）。它是预发布，不会占用 `/releases/latest`

| 系统 | 正式版里的文件 | 固定别名（latest-assets） |
| --- | --- | --- |
| Linux / WSL | `zenquota_<version>_linux_amd64.tar.gz`（或 `_arm64`） | `zenquota_linux_amd64.tar.gz` |
| macOS Intel | `zenquota_<version>_darwin_amd64.tar.gz` | `zenquota_darwin_amd64.tar.gz` |
| macOS Apple Silicon | `zenquota_<version>_darwin_arm64.tar.gz` | `zenquota_darwin_arm64.tar.gz` |
| Windows x64 | `zenquota_<version>_windows_amd64.zip` | `zenquota_windows_amd64.zip` |
| Windows ARM64 | `zenquota_<version>_windows_arm64.zip` | `zenquota_windows_arm64.zip` |

固定地址**永久指向最新正式版**：

```text
https://github.com/aaro-n/zenquota/releases/download/latest-assets/zenquota_linux_amd64.tar.gz
https://github.com/aaro-n/zenquota/releases/download/latest-assets/zenquota_linux_arm64.tar.gz
https://github.com/aaro-n/zenquota/releases/download/latest-assets/zenquota_darwin_amd64.tar.gz
https://github.com/aaro-n/zenquota/releases/download/latest-assets/zenquota_darwin_arm64.tar.gz
https://github.com/aaro-n/zenquota/releases/download/latest-assets/zenquota_windows_amd64.zip
https://github.com/aaro-n/zenquota/releases/download/latest-assets/zenquota_windows_arm64.zip
https://github.com/aaro-n/zenquota/releases/download/latest-assets/checksums.txt
https://github.com/aaro-n/zenquota/releases/download/latest-assets/zenquota_test_linux_amd64.tar.gz
```

最后一个是 **linux/amd64 测试包**（每次 main 推送更新，版本号 `test <sha>`）：

```bash
curl -fLO https://github.com/aaro-n/zenquota/releases/download/latest-assets/zenquota_test_linux_amd64.tar.gz
tar -xzf zenquota_test_linux_amd64.tar.gz
./zenquota -version
```

`checksums.txt` 里是全部 7 个文件（含测试包）的 SHA-256，可用 `sha256sum -c checksums.txt` 校验。

```bash
# Linux / WSL / macOS
curl -fLO https://github.com/aaro-n/zenquota/releases/download/latest-assets/zenquota_linux_amd64.tar.gz
tar -xzf zenquota_linux_amd64.tar.gz
chmod +x zenquota
mv zenquota ~/.local/bin/        # 确保 ~/.local/bin 在 PATH
zenquota -version
```

```powershell
# Windows PowerShell
curl.exe -fLO https://github.com/aaro-n/zenquota/releases/download/latest-assets/zenquota_windows_amd64.zip
expand-archive zenquota_windows_amd64.zip
move zenquota.exe "$env:LOCALAPPDATA\Microsoft\WindowsApps\"
zenquota -version
```

或用 Go 安装：

```bash
go install github.com/aaro-n/zenquota@latest
```

或从源码构建（module 已是 `github.com/aaro-n/zenquota`）：

```bash
cd ~/opencode-go-copilot/zenquota
go test ./...
go build -trimpath -ldflags="-s -w" -o ~/.local/bin/zenquota .
```

## 各平台使用

```bash
zenquota                  # 表格 + 交互（默认）
zenquota -init            # 生成 keys 模板（二进制同目录）
zenquota -json | jq       # 脚本/状态栏
```

| 平台 | 交互方式 | 剪贴板 |
| --- | --- | --- |
| **Linux / WSL** | 单键：按 `1` 立即看详情，`q` 立即退出 | 自动（WSL 用 `clip.exe`） |
| **macOS** | 行模式：输入命令后按回车（`q` 回车退出） | 自动（`pbcopy`） |
| **Windows 原生** | 行模式：输入命令后按回车 | 自动（`clip.exe`） |

Zed + WSL（推荐，能力最全）：

```json
[
  {
    "context": "Workspace",
    "bindings": {
      "ctrl-alt-g": ["task::Spawn", { "task_name": "OpenCode Go: usage" }]
    }
  }
]
```

tasks.json 里命令写 WSL 绝对路径 `/home/<you>/.local/bin/zenquota`，`hide: "always"`、`use_new_terminal: false`。

macOS 首次运行若被 Gatekeeper 拦住：`xattr -d com.apple.quarantine ./zenquota`。

Windows 原生可直接在 PowerShell 里用（无 WSL 时）：

```powershell
zenquota -hold=false -json
zenquota -name 项目 -sort 5h
```

## 目录

```text
zenquota/
├── main.go / usage.go / output.go / detail.go   # CLI、请求、渲染、交互
├── pause_linux.go / pause_other.go              # 交互输入（Linux 单键 / 其他平台行模式）
├── width_*.go / detach_*.go                     # 终端宽度与子进程脱挂
├── config.go / logging.go / clipboard.go / zone.go
├── zenquota_test.go                             # 离线测试
├── .github/workflows/ci.yml                     # main 推送：Linux 测试构建（文档改动跳过）
├── .github/workflows/release.yml                # tag 触发 goreleaser
├── .goreleaser.yaml                             # 多平台产物 + 校验和
├── CHANGELOG.md / SECURITY.md / LICENSE
└── README.md
```

## 构建

```bash
cd ~/opencode-go-copilot/zenquota
go test ./...
CGO_ENABLED=0 go build -trimpath \
  -ldflags="-s -w -X main.version=0.0.1 -X main.commit=<short-sha>" \
  -o ~/.local/bin/zenquota .
```

`-version` 会输出版本、commit 与平台，如 `zenquota 0.0.1 1a2b3c4 (linux/amd64)`；没注入 commit 时只显示版本与平台。

从 Windows 交叉编译 WSL 用的 Linux 二进制：

```powershell
cd $HOME\opencode-go-copilot\zenquota
$env:GOOS="linux"; $env:GOARCH="amd64"
go build -trimpath -ldflags="-s -w" -o zenquota .
```

## 配置多个 key

```bash
zenquota -init        # 在二进制同目录生成 zenquota-keys.json（0600）
```

默认路径是**二进制所在目录**下的 `zenquota-keys.json`（例如 `~/.local/bin/zenquota-keys.json`）。
如果安装目录不可写，用 `-keys-file` 或环境变量指定：

```bash
zenquota -init -keys-file ~/.config/opencode-go/zenquota-keys.json
OPENCODE_GO_KEYS_FILE=~/.config/opencode-go/zenquota-keys.json zenquota
```

启动时会检查文件权限：如果同组或其他用户可读，会在 stderr 打印 `warning: ... 建议 chmod 600`（Windows 跳过此项检查）。同一 key 被配了两次时只会请求一次，并在 stderr 提示忽略了几个重复项。

```json
[
  { "name": "main",   "key": "sk-xxxxxxxx" },
  { "name": "second", "key": "sk-yyyyyyyy" }
]
```

也接受 `{"main":"sk-xxx","second":"sk-yyy"}` 对象形式。key 优先级：`-key label=key`（可重复）→ `OPENCODE_GO_KEYS`（逗号/换行分隔）→ keys 文件。`-keys-file` 覆盖路径，`-init -force` 覆盖模板。

文件支持 JSONC 风格注释（`//` 行注释和 `/* */` 块注释），方便标注哪个 key 属于谁；字符串内部的 `//` 不会被误删。

`-init` 生成的模板里是 `sk-replace-me` 占位 key：运行时会自动忽略并提示“请换成真实 key”，不会变成几行 401 噪音；全部是占位时和没有配置 key 一样报错退出。

> 额度是**账户级**的：同一账户的多个 key 会显示相同数字。

## 运行

```bash
zenquota                    # 表格 + 交互（默认 hold）
zenquota -json              # 机器可读（含 keyPreview / status / accountTag / detail）
zenquota -csv               # CSV（百分比为已用），便于导入表格
zenquota -raw               # 打印每个 key 的原始响应，用于确认账户标识字段
zenquota -version           # 显示版本号、commit 与平台后退出
zenquota -ascii             # 用 ASCII 字符画表格（兼容不支持的终端）
zenquota -retry=false       # 关闭 429 限流重试（默认重试一次，最多等 2s）
zenquota -log -             # 日志写到 stderr；-log on 写默认文件；-log ~/zenquota.log 指定文件
zenquota -log - -log-level debug   # 日志级别：debug / info / warn / error（默认 info）
zenquota -remaining         # 表格改为剩余百分比（进度条/颜色一起翻转）
zenquota -sort 30d          # config|group|name|5h|30d|cycle（默认 config 保持配置顺序）
zenquota -name gmail -name 项目   # 只看名称包含这些子串的 key（可重复）
zenquota -invalid-mode dim  # 无效 key：hide（默认）/ dim（置灰）/ show（全部）
zenquota -clipboard-clear 5m  # 复制后 5 分钟自动清除（只清本次复制的那份）
zenquota -tz Asia/Shanghai  # 指定展示时区（默认运行环境本地时区）
zenquota -show-utc         # 详情里额外显示 UTC 时间（默认关闭）
zenquota -note-width 40     # NOTE 列截断宽度（0 = 不限制）
zenquota -width 80          # 手动指定终端宽度（0 = 自动检测）
zenquota -zebra=false       # 关闭隔行底色
zenquota -key-preview 12    # KEY 列尾部字符数（默认 8；0 = 完整 key）
zenquota -fail-on-warn -warn 85   # 5h/30d 达阈值时退出码 2
zenquota -no-color          # 纯文本（非终端环境自动禁用颜色）
zenquota -no-legend         # 极简档不打印 `● 7D ▲ 30D` 说明行
zenquota -hold=false        # 只打印表格后退出（默认是保持交互）
zenquota -pause 30s         # 交互最多 30s，到时自动退出（优先于默认的 hold）
zenquota -show-invalid      # 显示无效（查询失败）的 key，总排在最后
zenquota -clipboard osc52   # 复制 key 的方式（auto / osc52 / 外部命令）
zenquota -suggest-timeout 10s  # 名称模糊匹配的确认等待时间
zenquota -close-delay 5s    # 无效输入后倒计时多久关闭（默认 3s，0 = 立即关）
zenquota -timeout 5s
zenquota -key a=sk-1 -key b=sk-2
```

退出码：`0` 至少一个账户成功；`1` 参数/配置错误或全部失败；`2` 配合 `-fail-on-warn` 时有账户达到阈值（仅当查询本身成功）。

```text
zenquota · OpenCode Go 额度 · 查询时间 2026-12-03 22:31:00 +0800
ACCOUNT  KEY          ACT  5H                     7D                     30D              CYCLE-END             ACC         STATUS  NOTE
main     …AbCdEfGh    ■    52% █████░░░░░ (1h0m)  18% ██░░░░░░░░ (3d4h)  4% ░░░░░░░░░░     2027-02-01 00:00:00Z  #a1b2c3d4   OK      group×2
second   …IjKlMnOp    ■    52% █████░░░░░ (1h0m)  18% ██░░░░░░░░ (3d4h)  4% ░░░░░░░░░░     2027-02-01 00:00:00Z  #a1b2c3d4   OK      same as main
third    …ZyXwVuTs    □    0% ░░░░░░░░░░          0% ░░░░░░░░░░          0% ░░░░░░░░░░     2026-12-10 00:00:00Z  #b2c3d4e5   OK      useBalance
spare    …mmNNooPP    -    -                      -                      -                -                     -          401     无有效 Go 套餐
```

上面 `spare` 那行默认不显示（需 `-show-invalid`）；且不管 `-sort` 怎么排，失败行永远在最后。

百分比 <60 绿、<85 黄、其余红。

## 输出字段

| 列 | 含义 |
| --- | --- |
| `ACCOUNT` | 你给 key 起的标签 |
| `KEY` | key 预览：默认只显示尾 8 位（如 `…AbCdEfGh`）。尾部是随机字符，足以区分；`-key-preview N` 调整位数，`-key-preview 0` 输出完整 key（会暴露密钥） |
| `ACT` | 5 小时窗口使用痕迹：绿色 `■` = 有用量（>0%），灰色 `□` = 0%，`-` = 查询失败 |
| `5H` / `7D` / `30D` | 已用百分比 + 10 格进度条 + 重置倒计时，颜色随百分比变化；加 `-remaining` 后改为剩余百分比 |
| `CYCLE-END` | 本周期（30 天窗口）的结束时间，**默认用本地时区**（时区见「查询时间」行），只显示本地时间；加 `-tz UTC` 可改回 UTC。**时间相同的行就是同一账户**，它也是 `ACC` 指纹的来源 |
| `ACC` | `CYCLE-END` 的 8 位哈希，用于紧凑地视觉分组；相同值 = 同一账户 |
| `STATUS` | `OK` / `401` / `403` / `429` / `TIMEOUT` / `ERR` / 其他 HTTP 码；极简档下查询成功时改为 `● ▲`（● = 7D，▲ = 30D） |
| `NOTE` | `group×N`（同账户首行）、`same as <标签>`（同账户后续行）、`useBalance`，或失败原因 |

无效 key 的展示方式由 `-invalid-mode` 控制：

| 模式 | 效果 |
| --- | --- |
| `hide`（默认） | 只显示有效 key |
| `dim` | 全部显示，失败行整行置灰 |
| `show` | 全部显示（`-show-invalid` 是它的旧别名） |

无论哪种模式、哪种 `-sort`，失败的 key 都**排在最后**。`-json`/`-csv`/`-raw` 遵循 hide/show 过滤（dim 等同于 show）。

`-json` 与 `-csv` 始终输出**已用**百分比，不受 `-remaining` 影响。

## 交互查看详情（默认开启）

表格打印后会给出提示符，同一个终端里就能看每个 key 的细节。想打印完就退出用 `-hold=false`，想限时用 `-pause 30s`：

```text
按键 1-3 详情 · a 全部 · c1 复制 · t 表格 · v/d/i 过滤 · h 帮助 · q 关闭
详情 1-3 › 1
[1] 默认账户  …AbCdEfGh  OK
  KEY           oc_sk_xxxxxxxxxxxx…AbCdEfGh（共 51 字符）
  时区          本地时区（+0800）
  账户指纹      #b2c3d4e5

  5H（已用）    1%（4h13m 后重置）
    本地        2026-12-04 12:59:07 +0800

  7D（已用）    46%（2d23h 后重置）
    本地        2026-12-10 08:00:00 +0800

  30D（已用）   83%（3d22h 后重置）
    本地        2026-12-10 08:00:00 +0800

  本周期结束    2026-12-10 08:00:00 +0800
  useBalance    未返回
```

- 按键说明只在进入交互时打印一次，之后提示符始终是 `详情 1-3 › `（暂停模式会多出`后自动退`提示）
- 默认只显示本地时间；`-show-utc`（或配置 `"showUtc": true`、`OPENCODE_GO_SHOW_UTC=1`）才会多出 `UTC` 子行
- 窗口按块展示：用量一行 + 本地一行，块间空行，避免一行太挤
- 开启颜色时**按块隔块加底色**（与表格条纹一致），可用 `-zebra=false` 关闭
- `-tz UTC` 时子行标签直接是 `UTC`，不会重复

| 输入 | 作用 |
| --- | --- |
| `1` `2` … | 查看对应序号的 key 详情 |
| 账户名（唯一前缀） | 按名字查看，如 `gmail` |
| `a` / `all` / `*` | 一次看完所有 key |
| `c1` / `copy 1` | 把第 1 个 key 复制到系统剪贴板 |
| `c` / `copy` | 复制刚才查看过的那个 key |
| `r` / `refresh` | 重新查询一次（不退出），表格里显示 `52%+2` 这样的差值 |
| `t` / `table` | 重印查询时间和整张表，回到初始视图 |
| `v` / `valid` | 重渲染列表，只保留有效 key |
| `d` / `dim` | 重渲染列表，无效 key 置灰显示 |
| `i` / `all-keys` | 重渲染列表，显示全部（含无效） |
| `x` / `clear` | 立即清除本次复制到剪贴板的 key（先校验内容） |
| `h` / `help` / `?` | 打印完整交互帮助（命令、参数、配置示例） |
| `q` / 空行 / `esc` / `ctrl-c` / `ctrl-alt-k` | 立即关闭 |
| 名称子串（如 `3` 命中“项目3”） | 唯一命中：回车确认；多个命中：列出候选序号，输入序号选择，超时均进入关闭倒计时 |
| 其它任意输入（越界序号、拼错的名字） | 倒计时 `-close-delay`（默认 3s）后关闭，倒计时期间按任意键可取消 |

复制 key 的通道（`-clipboard`，默认 `auto`）：

| 取值 | 行为 |
| --- | --- |
| `auto` | WSL 优先 `clip.exe`，其次 `wl-copy` / `xclip` / `xsel` / `pbcopy`，都不可用时退回 OSC 52 |
| `osc52` | 只发 OSC 52 转义，由终端写入剪贴板 |
| 其它 | 当作外部命令执行，命令从 stdin 读文本（如 `clip.exe`、`wl-copy`） |

复制反馈：`已复制 [1] 默认账户 的 key（51 字符）`。完整 key 只在内存中用于复制，不会进 JSON/CSV/屏幕。

### 刷新与差值

提示符下按 `r`（或 `refresh`）会重新请求一次 `/usage`，不退出程序：

- 表格里的百分比后面会带上差值，如 `52%+2`（相对上一次查询）；详情里有一行 `较上次 5H +2% · 7D 0% · 30D -1%（较 17:15:03）`。
- 差值按完整 key 匹配同一行；上次查询失败的行不产生差值。
- 仍不会后台轮询：只有你按 `r` 才会发请求。

### 剪贴板定时清理

```bash
zenquota -clipboard-clear 5m   # 配置："clipboardClear": "5m"；默认 0s = 关闭
```

- 复制后显示 `剪贴板将在 5m 后自动清除（仅当内容仍是本次 key；来自 clipboardClear，0 可关闭）`，提示符右侧也会跟倒计时（提示符放不下时自动省略）
- 默认**不**开启（`0s`）；上面的 5m 来自参数/配置，不是内置默认
- 到点前会**回读剪贴板并比对哈希**：内容仍是本次 key 才清，否则原样保留
- 倒计时期间用 `x` 可立即清理（同样先校验）
- 程序退出后仍会清理：复制时启动一个**一次性 worker 进程**（脱离子进程组，终端关闭也不受影响），到点校验后清理并退出，不常驻
- 清理只针对本次复制的那一份；剪贴板已被你换成别的内容时，worker 会跳过且不报错

### 时区

一律**以本地时间为准**，UTC 只作辅助：

| 位置 | 展示内容 |
| --- | --- |
| 「查询时间」行 | 本地时间 + 数字偏移 + 时区名，如 `2026-12-04 08:40:30 +0800（本地时区）`；窄终端时标题拆成两行 |
| 表格 `CYCLE-END` | 只显示本地时间（秒级），不带偏移，时区以第一行为准（精简宽度） |
| 详情 `时区` | 明确写出时区：`本地时区（+0800）` / `Asia/Shanghai（+0800）` / `UTC（+0000）` |
| 详情 `重置` / `本周期结束` | 本地时间 + 偏移；UTC 子行默认关闭，`-show-utc` 才显示 |

时区来源（优先级同其他参数）：

```bash
zenquota -tz Asia/Shanghai      # IANA 名称
zenquota -tz +08:00            # 固定偏移
zenquota -tz UTC              # 统一用 UTC
OPENCODE_GO_TZ=Asia/Shanghai zenquota
# 配置文件："tz": "Asia/Shanghai"（默认 "local"）
```

- 默认 `local`：直接用进程所在环境的时区（WSL 里就是 `Asia/Shanghai`）
- 指定 IANA 名称时会真正做时区换算（如 `-tz UTC` 下 `CYCLE-END` 会变成 `2026-12-10 00:00:00`）
- 非法时区直接报错退出：`时区无效: 未知时区 "Mars/Olympus"...`

细节说明：

- `-json` / `-csv` 输出的是上游原始 ISO 时间（带 `Z`），不受 `-tz` 影响

- 详情里每个窗口按块展示：用量 / 本地时间，倒计时跟在用量后面；UTC 行需 `-show-utc`
- API 没返回 `useBalance` 时一律显示“未返回”，不会当成 `false`
- KEY 行显示 `前 16 位…尾 N 位`，中间隐藏；仍然不会输出完整 key
- 失败账户会多打印错误说明与上游原文（如 `EntitlementError: ...`）
- 输入行支持退格、`ctrl-u` 清行；方向键等转义序列会被忽略，不会污染输入
- 只有“合法命令 / 序号 / 账户名”会执行；其它输入会先显示`无效输入，3s 后关闭（按任意键取消）`，倒计时期间按键可取消并回到提示符
- 倒计时时长：`-close-delay 5s`、`OPENCODE_GO_CLOSE_DELAY=5s` 或配置 `"closeDelay": "5s"`；设为 `0s` 就是立即关闭
- 模糊匹配的确认时长：`-suggest-timeout 10s`（配置 `suggestTimeout`）
- 非终端（管道、重定向）不会进入交互；`-json` / `-csv` / `-raw` 也不交互

### 兼容模式（-ascii）

终端不支持 `● ▲ █ ░ ■ □` 等字符时用 `-ascii`（或配置 `"ascii": true`）：进度条改为 `#` / `.`，7D/30D 改为 `o` / `^`，图例同步变化，颜色仍然保留（可配 `-no-color`）。

### 颜色与隔行底色

终端直连时默认启用颜色：百分比按阈值绿/黄/红，状态、ACC 等也有颜色。表格默认开启**隔行底色**（深灰条纹），只染奇数行，方便横向扫读；`-zebra=false` 可关闭，`-no-color` 或输出被管道重定向时颜色/底色自动关闭。

### 窄终端自动降级

宽度不足时自动切换，优先级：完整表格 → 紧凑表格（形状）→ 仅 5H（保留 ● ▲）→ 极简（无进度条，ACC 尽量保留）。**无论哪一档，周/月状态都不会消失。** 标题也会自动拆成两行（`zenquota · OpenCode Go 额度` / `查询时间 …`），避免长行折行错位。

```text
# 紧凑：7D/30D 变成彩色形状（● = 7D，▲ = 30D），去掉 CYCLE-END / NOTE
ACCOUNT  KEY        ACT  5H                     7D  30D  ACC        STATUS
A        …AbCdEfGh  ■    3% ░░░░░░░░░░ (2h42m)  ●   ▲    #b2c3d4e5  OK

# 最小：去掉 7D/30D 两列，但把 ● ▲ 放进 STATUS（含图例）
ACCOUNT  KEY        ACT  5H                     ACC        STATUS
A        …AbCdEfGh  ■    3% ░░░░░░░░░░ (2h42m)  #b2c3d4e5  ● ▲
● 7D  ▲ 30D

# 极简：5H 去掉进度条；ACC 放得下就保留，放不下才去掉
ACCOUNT  KEY        ACT  5H         ACC        STATUS
A        …AbCdEfGh  ■    3% (2h34m)  #b2c3d4e5  ● ▲
B        …IqIihzI-  □    0% (5h0m)   ● ▲
● 7D  ▲ 30D
```

极简表里的 `(2h34m)` 是**距 5H 窗口重置的剩余时间**，不是查询时刻；查询时刻打印在第一行，可据此换算绝对重置时间。`STATUS` 列在查询成功时显示 `● ▲`（两个形状颜色各自按对应窗口的百分比阈值，含义与其他档位一致），查询失败时退回 `401` 等状态码；表格下方的一行图例就是形状说明。

形状颜色含义与百分比一致（已用模式：<60 绿、<85 黄、≥85 红；`-remaining` 时反转）：`●` 始终代表 7D，`▲` 始终代表 30D。
宽度来源：`-width` 显式指定 > Linux 终端 ioctl > `COLUMNS` 环境变量。非 Linux 平台退回 `COLUMNS`。

## 配置文件与环境变量

二进制**不强制**配置文件：默认在二进制同目录找 `zenquota-config.json`，没有就全部用命令行默认值。

```bash
zenquota -init-config        # 生成配置模板（已存在需加 -force）
zenquota -config /path/to/zenquota-config.json
```

优先级：**命令行参数 > 环境变量 > 配置文件 > 默认值**。

```jsonc
// 全部键都显式列出，值等于默认值；改值即可，不用增删逗号
{
  "hold": true,        // 默认保持交互；false = 打印完就退出
  "pause": "30s",      // >0 时覆盖 hold：最多等多久，超时自动关闭
  "closeDelay": "3s",  // 无效输入后的倒计时（0s = 立即关闭）
  "suggestTimeout": "10s", // 名称模糊匹配确认等待
  "showInvalid": false,    // 默认只显示有效 key
  "invalidMode": "hide",   // hide / dim / show
  "name": [],              // 只看这些名称子串（数组，或逗号分隔字符串）
  "clipboard": "auto",     // auto / osc52 / 外部命令
  "clipboardClear": "0s", // 复制后自动清理（0s = 关闭）
  "json": false,       // 输出格式（互斥，优先级 raw > csv > json）
  "csv": false,
  "raw": false,
  "width": 0,          // 0 = 自动检测终端宽度
  "keyPreview": 8,     // 也接受 "key-preview"
  "sort": "config",
  "remaining": false,
  "tz": "local",       // local / UTC / Asia/Shanghai / +08:00
  "showUtc": false,    // 详情里额外显示 UTC 时间
  "noColor": false,
  "noLegend": false,
  "zebra": true,
  "concurrency": 4,
  "timeout": "10s",
  "warn": 85,
  "failOnWarn": false,
  "ascii": false,     // true = 不用 ● ▲ █ ░ ■ □
  "retry": true,      // 429 时按 Retry-After 重试一次（最多 2s）
  "log": "",          // 空 = 关闭；- = stderr；on/1 = 默认文件；目录 = 目录下 zenquota.log
  "logLevel": "info"  // debug / info / warn / error
}
```

也可指定 keys 文件：

```jsonc
{ "keysFile": "/path/to/zenquota-keys.json" }
```

环境变量对每个参数都有效，名字是 `OPENCODE_GO_` + 参数名大写（连字符换下划线）。布尔用 `1/0`（也接受 `true/false`），时长用 Go 格式（`30s`、`5m`、`1h30m`）。

```bash
OPENCODE_GO_HOLD=0 OPENCODE_GO_PAUSE=30s zenquota   # 保持 30 秒后自动关
OPENCODE_GO_HOLD=0 zenquota                          # 打印完立即退出
OPENCODE_GO_PAUSE=30s zenquota                       # 默认保持，但最多 30 秒
OPENCODE_GO_WIDTH=120 zenquota                       # 指定宽度
OPENCODE_GO_JSON=1 zenquota                          # 默认输出 JSON
OPENCODE_GO_ASCII=1 zenquota                         # ASCII 模式
OPENCODE_GO_RETRY=0 zenquota                         # 关闭 429 重试
OPENCODE_GO_LOG=- zenquota                           # 日志打到 stderr
OPENCODE_GO_NAME=gmail,项目 zenquota                  # 只看这些账户
OPENCODE_GO_INVALID_MODE=dim zenquota                # 无效 key 置灰显示
OPENCODE_GO_KEYS_FILE=/path/zenquota-keys.json zenquota # 换 keys 文件
```

完整对照表（`key` 另有专用通道 `OPENCODE_GO_KEYS`，`config` 用 `OPENCODE_GO_CONFIG`）：

| 参数 | 环境变量 | 默认值 |
| --- | --- | --- |
| `-keys-file` | `OPENCODE_GO_KEYS_FILE` | 二进制同目录 `zenquota-keys.json` |
| `-config` | `OPENCODE_GO_CONFIG` | 二进制同目录 `zenquota-config.json` |
| `-key`（可重复） | `OPENCODE_GO_KEYS`（`label=key`，逗号/换行分隔） | — |
| `-json` `-csv` `-raw` | `OPENCODE_GO_JSON` `OPENCODE_GO_CSV` `OPENCODE_GO_RAW` | false |
| `-hold` | `OPENCODE_GO_HOLD` | true |
| `-pause` | `OPENCODE_GO_PAUSE` | 0（不限时） |
| `-close-delay` | `OPENCODE_GO_CLOSE_DELAY` | 3s |
| `-suggest-timeout` | `OPENCODE_GO_SUGGEST_TIMEOUT` | 10s |
| `-timeout` | `OPENCODE_GO_TIMEOUT` | 10s |
| `-concurrency` | `OPENCODE_GO_CONCURRENCY` | 4 |
| `-retry` | `OPENCODE_GO_RETRY` | true |
| `-log` | `OPENCODE_GO_LOG` | ""（关闭） |
| `-log-level` | `OPENCODE_GO_LOG_LEVEL` | info |
| `-clipboard` | `OPENCODE_GO_CLIPBOARD` | auto |
| `-clipboard-clear` | `OPENCODE_GO_CLIPBOARD_CLEAR` | 0（关闭） |
| `-invalid-mode` | `OPENCODE_GO_INVALID_MODE` | hide |
| `-show-invalid` | `OPENCODE_GO_SHOW_INVALID` | false |
| `-name`（可重复） | `OPENCODE_GO_NAME`（逗号分隔） | 空 |
| `-sort` | `OPENCODE_GO_SORT` | config |
| `-width` | `OPENCODE_GO_WIDTH` | 0（自动探测） |
| `-note-width` | `OPENCODE_GO_NOTE_WIDTH` | 0（不限制） |
| `-key-preview` | `OPENCODE_GO_KEY_PREVIEW` | 8 |
| `-remaining` | `OPENCODE_GO_REMAINING` | false |
| `-zebra` | `OPENCODE_GO_ZEBRA` | true |
| `-no-color` | `OPENCODE_GO_NO_COLOR` | false |
| `-no-legend` | `OPENCODE_GO_NO_LEGEND` | false |
| `-ascii` | `OPENCODE_GO_ASCII` | false |
| `-tz` | `OPENCODE_GO_TZ` | local |
| `-show-utc` | `OPENCODE_GO_SHOW_UTC` | false |
| `-warn` | `OPENCODE_GO_WARN` | 85 |
| `-fail-on-warn` | `OPENCODE_GO_FAIL_ON_WARN` | false |

不可被环境变量/配置文件覆盖的只有一次性动作与引导参数：`-key`（用 `OPENCODE_GO_KEYS`）、`-init`、`-init-config`、`-force`、`-version`、`-config`（用 `OPENCODE_GO_CONFIG`）。

## Zed 集成

Zed 的扩展 API 没有状态栏或自定义面板，所以用“一次性任务 + 快捷键”的方式：按 `ctrl-alt-g` 出表，接着可以直接输入序号看详情，`ctrl-alt-k` / `q` 关掉。

`%APPDATA%\Zed\tasks.json`（WSL 侧对应 `~/.config/zed/tasks.json`）：

```json
[
  {
    "label": "OpenCode Go: usage",
    "command": "/home/<you>/.local/bin/zenquota",
    "cwd": "/home/<you>",
    "use_new_terminal": false,
    "allow_concurrent_runs": false,
    "reveal": "always",
    "hide": "always",
    "show_summary": false,
    "show_command": false,
    "save": "none"
  }
]
```

任务不需要写任何参数：保持/关闭行为由配置文件决定（见下节）。

`%APPDATA%\Zed\keymap.json`（WSL 侧对应 `~/.config/zed/keymap.json`）：

```json
[
  {
    "context": "Workspace",
    "bindings": {
      "ctrl-alt-g": ["task::Spawn", { "task_name": "OpenCode Go: usage" }]
    }
  }
]
```

关闭键为什么不在 Zed 里绑：Zed 的 `Terminal` 上下文不区分任务终端和普通 shell，在 Zed 侧绑 `ctrl-alt-k` 会把你开着的其它终端一起关。改成**由程序自己识别**：

- 默认就保持交互（等价于 `hold: true`）：输出后一直等待，期间可输入序号 / 账户名 / `a` 看详情，`q` / `enter` / `esc` / `ctrl-alt-k` 关闭
- 想限时自动关：`-pause 30s`（优先于 hold）或配置 `"pause": "30s"`；想打印完就退：`-hold=false`
- 方向键等其它按键会被忽略，不影响输入
- 这些按键只发给当前这个任务进程，**不会影响其它终端**；程序退出后按 `ctrl-alt-k` 什么都不发生
- 非终端（管道、重定向、`-json`/`-csv`）不会交互，默认的 hold 也不生效

- 任务在项目终端里执行，所以 WSL 远程项目直接写 WSL 绝对路径即可
- 若任务实际在 Windows 侧执行（例如用 `\\wsl.localhost\...` 打开项目），改用 `"command": "wsl.exe"`、`"args": ["-e", "/home/<you>/.local/bin/zenquota"]`
- `use_new_terminal: false` 让反复按快捷键复用同一个终端
- 程序自己检测不到真实终端宽度时，用 `-width` 指定

## 账户分组怎么来的

1. **优先显式标识**：响应里若有 `account.id`、`accountId`、`workspaceId`、`userId`、`email`、`data.id` 等字段，直接用作 `ACC`（截断到 16 字符）。
2. **否则用窗口指纹**：把 **30 天窗口的重置时间** 做哈希，得到 `#8b1e0c2d` 这样的 `ACC`。表里的 `CYCLE-END` 就是这个时间本身，方便你直接肉眼确认：
   - `CYCLE-END` 相同的行 = 同一账户；
   - 它是订阅周期锚点，同一账户的多个 key 完全相同，不同账户几乎必然不同；
   - 它在整个订阅周期内稳定，不会因为用量百分比变化而变化；
   - 5h 窗口在 0% 用量时会滑动，周窗口是全局日历边界，两者都不能用于区分账户，所以不参与；
   - 响应里没有月度重置时间时宁可不分组（`CYCLE-END` 显示 `-`），也不做可能误合并的退化。
3. **排序**：默认 `-sort config` **不重排**，保持 keys 文件顺序；`-sort group` 按账户分组（同账户相邻）；`-sort name|5h|30d|cycle` 全局排序。无论哪种，**失败的 key 都稳定地排在最后**。
4. **想确认接口是否真的返回账户标识**：`zenquota -raw`，看原始 JSON 里有没有 `account` / `workspace` 之类的对象。

局限：指纹依赖月度重置时间。同一订阅周期的两个账户理论上可能撞车（概率很低）；需要绝对可靠时，用显式标识，或直接按 key 语义命名（如 `acctA-key1` / `acctA-key2`）。

## 状态判定

| STATUS | 含义 |
| --- | --- |
| `OK` | 200，key 有效且套餐可用 |
| `401` | key 无效 / 被删除 / 套餐到期 —— **接口层面无法区分这三者** |
| `403` | key 有效但无权限（套餐被禁用或未授权） |
| `429` | 请求过于频繁（限流） |
| `TIMEOUT` | 请求超时 |
| `ERR` | 网络或响应解析错误 |
| 其他数字 | 原始 HTTP 状态码 |

要确认“被删除 / 被禁用 / 套餐到期”，只能去 OpenCode 控制台的账户页看；本工具只能给出 401/403 这一级。

`-json` 会额外输出 `detail`，即上游错误体的原文。目前 401 只返回：

```json
{ "type": "error", "error": { "type": "AuthError", "message": "Unauthorized" } }
```

所以无法进一步细分；若以后上游给出更具体的 `type`/`message`，`detail` 会直接体现出来。

## 速率、限流与网关拦截

这个工具只做“你按一下、它查一次”，不会给上游制造压力：

- **一次运行 = 每个 key 1 个请求**，没有后台轮询、没有定时任务；交互里只有按 `r` 才再查一次。
- **默认并发 4**（`-concurrency N` 调整）。即使配置了几十个 key，也不会在同一瞬间全部发出。
- **429 默认重试一次**：按上游 `Retry-After` 等待（最多 2s）后重试；可用 `-retry=false` 关闭。其它状态码不重试。
- **网关拦截 / 人工验证**（Cloudflare 等）：如果响应是 `cf-mitigated`、`text/html` 或非 JSON，工具会报“被网关拦截或需要人工验证，请降低频率后重试”，而不是假装解析成功。
- **不做任何绕过**：不伪造 User-Agent、不启无头浏览器、不用 cookie 抓 HTML 页面。被拦就停下来等，这是唯一正确的做法。

参考其他项目的频率策略：

| 项目 | 策略 |
| --- | --- |
| 本仓库 VS Code 扩展 | `/usage` 5 分钟 TTL，状态栏按 `usageRefreshInterval`（1-60 分钟）轮询 |
| `pi-go-bars` | 30 秒轮询 + 90 秒缓存 |
| `opencode-usage-monitor` | 默认 5 分钟刷新、15 秒超时、stale 标记，防重叠请求 |
| `slkiser/opencode-quota` | 打开面板/命令时刷新，不做高频轮询 |
| `pinkpixel-dev/quota` | 桌面端可配刷新间隔，CLI 手动执行 |

所以按 Zed 快捷键手动查、一天几十次完全没问题；别写 `while true; do zenquota; done` 这种循环。

另一个相关取舍：以上项目的**主路径都是带 Bearer key 的 JSON 接口**，没有一家提供“绕过机器验证”的方案。HTML 抓取（如 `pi-go-bars` 的旧回退）最容易触发风控，本工具不采用。

## 故障排查

| 现象 | 处理 |
| --- | --- |
| 所有行 `401` | key 无效 / 被删除 / 套餐到期；去控制台确认 |
| 所有行 `403` | 套餐无权限，或被网关拦截（看 NOTE 是否提示人工验证） |
| `429` | 触发限流，默认按 `Retry-After` 等一次（最多 2s）再试；仍失败就等一会 |
| `TIMEOUT` | 网络或代理问题；`HTTPS_PROXY` 会被 Go 自动使用 |
| 颜色没出现 | 输出被重定向时自动禁用；终端直连时才有颜色/条纹 |
| `CYCLE-END` 是 `-` | 响应没有月度重置时间，该行不参与分组 |
| 想看清楚发生了什么 | `zenquota -log -` 把日志打到 stderr，或 `-log ~/zenquota.log` 追加写文件 |

## 日志

`-log` 决定写哪里，`-log-level` 决定写多细（默认 **关闭**、级别 **info**）。两者都可用命令行、环境变量或配置文件设置。

| `-log` 取值 | 行为 |
| --- | --- |
| 空（默认）、`0`、`off`、`false` | 不写日志 |
| `-` 或 `stderr` | 写到 stderr（与表格同终端） |
| `on` / `1` / `true` / `yes` | 写默认文件：`$XDG_STATE_HOME/zenquota/zenquota.log`（无则 `~/.local/state/zenquota/zenquota.log`；Windows 为 `%LOCALAPPDATA%\zenquota\zenquota.log`），目录自动创建 |
| 目录路径 | 写到该目录下的 `zenquota.log` |
| 其他路径 | 追加写入该文件；支持 `~/` 开头；目录自动创建；权限 0600 |

| `-log-level` | 写入内容 |
| --- | --- |
| `debug` | 额外记录重渲染、宽度、进入交互等细节 |
| `info`（默认） | 启动、每个 key 的 status/耗时、刷新、退出码 |
| `warn` | 只记录 429 重试、去重等异常 |
| `error` | 只记录错误 |

环境变量示例（空值等于关闭，不会被当成开启）：

```bash
OPENCODE_GO_LOG=1 zenquota                      # 写默认日志文件
OPENCODE_GO_LOG=- OPENCODE_GO_LOG_LEVEL=debug zenquota
OPENCODE_GO_LOG=~/zenquota.log zenquota
OPENCODE_GO_LOG= OPENCODE_GO_LOG_LEVEL=debug zenquota  # 仍然是关闭
```

日志包含启动版本/平台、keys 数量与来源路径、每个 key 的 status / 是否成功 / 耗时、429 重试、`r` 刷新和退出码；**不包含完整 key**。

## 许可证

[MIT](./LICENSE)

## 发布流程（GitHub）

当前目录就是仓库根（`go.mod` 与 `.github/` 都在根上），module 已经是 `github.com/aaro-n/zenquota`。
仓库描述可用：`多账户 OpenCode Go 额度查询 CLI：一张表看 5h / 7d / 30d，支持交互查看单个 key 详情`；topics：`opencode` `opencode-go` `quota` `usage` `cli` `golang` `wsl` `zed`。

1. 推送 main：

```bash
git push -u origin main
```

2. 打标签发布：

```bash
git tag v0.0.1
git push origin v0.0.1
```

`.github/workflows/release.yml` 会在 tag 推送后调用 goreleaser，产出：

**正式 Release（如 v0.0.1）**：只有 7 个版本化文件

```text
zenquota_<version>_linux_amd64.tar.gz   zenquota_<version>_linux_arm64.tar.gz
zenquota_<version>_darwin_amd64.tar.gz  zenquota_<version>_darwin_arm64.tar.gz
zenquota_<version>_windows_amd64.zip    zenquota_<version>_windows_arm64.zip
checksums.txt
```

**`latest-assets` 预发布**：6 个稳定别名 + `zenquota_test_linux_amd64.tar.gz`（最新 main 测试包）+ 统一的 `checksums.txt`，每次正式发布时用 `gh release upload --clobber` 原地替换（测试包由 main 构建维护）。

```text
zenquota_linux_amd64.tar.gz    zenquota_linux_arm64.tar.gz
zenquota_darwin_amd64.tar.gz   zenquota_darwin_arm64.tar.gz
zenquota_windows_amd64.zip     zenquota_windows_arm64.zip
zenquota_test_linux_amd64.tar.gz
checksums.txt
```

它刻意标记为 prerelease，所以不会抢 `/releases/latest`（Latest 仍是正式版）；固定下载地址形如 `/releases/download/latest-assets/<文件名>`。

并自动生成 Release 说明（来自 CHANGELOG / commit）。

4. CI（`.github/workflows/ci.yml`）：
   - **push main**：跑 `gofmt` / `go vet` / `go test`，编译 **linux/amd64 测试版**并打包为 `zenquota_test_linux_amd64.tar.gz`，上传到 `latest-assets`（存在则 `--clobber`，不新建 Release、不建测试标签），同时把它的 SHA-256 写进统一的 `checksums.txt`。
   - 测试包固定地址（永远指向最新一次 main 构建）：

```text
https://github.com/aaro-n/zenquota/releases/download/latest-assets/zenquota_test_linux_amd64.tar.gz
```

   - 版本号形如 `test <sha>`（如 `zenquota test 1a2b3c4 (linux/amd64)`）；Actions 里另有 `zenquota-linux-amd64-test` artifact（保留 14 天）。
   - **纯文档改动**（`*.md`、`LICENSE`）自动跳过；PR 只构建不上传。
   - **push tag**：由 `release.yml` 调用 goreleaser，一次编译 linux / macOS / Windows × amd64 / arm64 的正式包（`v*-*` 形式的预发布标签被排除，不会触发）。
   - `latest-assets` 是固定预发布，所以正式版发布后页面仍是：Latest `v0.0.1` + `latest-assets`，不会出现额外的测试标签。

发布前检查：

- `zenquota-keys.json`、`zenquota-config.json` 不在提交里（已在 `.gitignore`）
- 本地跑一遍 `gofmt -l . && go vet ./... && go test -count=1 ./...`
- 可选：`goreleaser check`（本地装了 goreleaser 时）
- `git ls-files | grep -E 'keys|config\.json'` 应无输出

与其他项目的差异点：本工具不是编辑器插件、不轮询，而是“一次性查询 + 多账户分组 + 交互详情”，与 `polterbytes/opencode-quotas`（OpenCode 插件）、`Dompsk/OCQuota`（macOS 桌面）互不重叠。

## 说明

Zed 扩展只能提供语言、主题、调试器、片段和 MCP server，没有状态栏/面板 UI API，所以"常驻状态栏"无法实现；本程序走 task 路线，一次按键出表。需要一直可见的话，用支持系统托盘的桌面应用（如 `pinkpixel-dev/quota`）。
