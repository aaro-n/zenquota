package main

import (
	"fmt"
	"io"
)

// interactiveHelp 是提示符下 h / help 打印的完整帮助。
const interactiveHelp = `交互帮助
────────

输入            作用
  <序号>        查看该 key 的详情（如 1）
  <名称/唯一前缀> 按名字查看（如 gmail）
  a / all / *   一次看完所有 key
  c1 / copy 1   把第 1 个 key 复制到系统剪贴板
  c / copy      复制刚查看过的那个 key
  r / refresh   重新查询一次（不退出），变化显示为 +2 / -1
  t / table     重印查询时间和整张表，回到初始视图
  v / valid     重新渲染表格：只看有效 key
  d / dim       重新渲染表格：无效 key 置灰显示
  i / all-keys  重新渲染表格：显示全部（含无效）
  x / clear     立即清除本次复制到剪贴板的 key（会先校验内容）
  h / help / ?  显示本帮助
  q / 空行 / esc / ctrl-c / ctrl-alt-k   关闭

模糊匹配
  输入不是合法序号时，会在账户名里做子串匹配：
  - 唯一命中（如输入 3 命中“项目3”）→ 提示确认，回车确认，-suggest-timeout 内不确认则关闭
  - 多个命中 → 列出候选序号，输入序号选择，超时同样关闭

无效输入
  其它任何输入 → 倒计时 -close-delay 后关闭；倒计时期间按任意键可取消

剪贴板
  复制仅通过本会话的命令触发，key 全程不打印
  -clipboard auto|osc52|<命令>   复制通道（auto 在 WSL 优先 clip.exe）
  -clipboard-clear 5m            复制后自动清理（默认 0 = 关闭）；清理前校验内容，只清本次那份
                                 未到时间就关闭程序也没关系：会有一个一次性 worker 到点清理

常用参数
  -show-invalid / -invalid-mode hide|dim|show   无效 key 的展示
  -sort config|group|name|5h|30d|cycle          排序（默认 config 保持配置顺序，无效行总在最后）
  -name 子串（可重复）                           只看名字包含这些子串的 key
  -tz Asia/Shanghai|UTC|+08:00                  时间展示时区
  -show-utc                                     详情里额外显示 UTC 时间
  -remaining                                    百分比改为“剩余”
  -width 80 / -no-color / -zebra=false          终端适配
  -ascii                                        用 ASCII 代替 ● ▲ █ ░ ■ □
  -retry=false                                  关闭 429 限流重试（默认开，最多等 2s）
  -log -|on|<path>                              日志：- = stderr、on = 默认文件、目录/文件路径
  -log-level debug|info|warn|error              日志级别（默认 info）

配置文件（默认二进制同目录 zenquota-config.json，可删除）
  优先级：命令行 > 环境变量 OPENCODE_GO_<参数名> > 配置文件
  例如 {"hold": true, "tz": "local", "showInvalid": false, "clipboard": "auto"}
`

// printInteractiveHelp 输出交互帮助。
func printInteractiveHelp(out io.Writer) {
	fmt.Fprint(out, interactiveHelp)
	fmt.Fprintln(out)
}
