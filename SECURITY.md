# Security Policy

## 报告问题

发现安全问题时请不要开公开 issue，用 GitHub 的 “Report a vulnerability”（Security → Advisories）私下联系维护者。

## key 与隐私

zenquota 直接使用你本地的 OpenCode Go API key 请求 `/usage`，设计上尽量减少泄露面：

- **不打印完整 key**：表格只显示 `…尾 8 位`，详情显示 `前 16 位…尾 8 位`；完整 key 只留在内存里用于复制。
- **不写缓存**：程序不落盘保存额度数据或 key。
- **配置文件权限**：keys 文件默认 0600；权限过宽时启动会在 stderr 警告。Windows 不检查 POSIX 权限位。
- **日志不含 key**：`-log` 只记录状态码、耗时、数量、路径等；不会写入完整 key 或 `-key` 参数。
- **`-key` 会进 `ps`**：在命令行直接传 key 时，同机其他用户可能通过进程列表看到。优先用 keys 文件或 `OPENCODE_GO_KEYS`。
- **剪贴板清理只清自己的内容**：`-clipboard-clear` 在清理前会回读并比对哈希，内容被你换成别的东西时不会动它；只处理本次复制的那一份。

## 已知边界

- 账户分组依赖上游返回的窗口重置时间（`CYCLE-END`）推断，不涉及额外凭证。
- 工具不绕过任何机器验证 / 风控；遇到 429 / 网关拦截只会提示并退避。
