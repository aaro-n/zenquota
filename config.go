package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

// configFileName 是与二进制同目录的默认配置文件名；不存在时不做任何覆盖。
const configFileName = "zenquota-config.json"

// overrideSkip 列出不允许被环境变量/配置文件覆盖的参数：这些是“一次性动作”
// 或由专属通道提供的参数（key 有 OPENCODE_GO_KEYS 与 keys 文件），
// 用配置去改容易造成意外。其余参数全部可覆盖。
var overrideSkip = map[string]bool{
	"init":        true,
	"init-config": true,
	"force":       true,
	"version":     true,
	"key":         true,
	"config":      true,
}

// configTemplate 是 -init-config 写入的模板：所有键都显式列出（值等于默认值），
// 改值即可，不用手动增删逗号。
const configTemplate = `// zenquota 配置文件（可选）。文件不存在时全部使用命令行默认值。
//
// 优先级：命令行参数 > 环境变量 > 本文件 > 默认值
// 环境变量规则：OPENCODE_GO_ + 参数名大写，连字符换成下划线：
//   -pause 30s            ->  OPENCODE_GO_PAUSE=30s
//   -invalid-mode dim     ->  OPENCODE_GO_INVALID_MODE=dim
//   -clipboard-clear 5m   ->  OPENCODE_GO_CLIPBOARD_CLEAR=5m
//   -show-utc             ->  OPENCODE_GO_SHOW_UTC=1
//   -name gmail,项目       ->  OPENCODE_GO_NAME=gmail,项目
// keys 专用：OPENCODE_GO_KEYS（label=key 列表）、OPENCODE_GO_KEYS_FILE、OPENCODE_GO_CONFIG
// 不可覆盖：-key / -init / -init-config / -force / -version / -config
{
  // 保持交互：true = 等到按 q / ctrl-alt-k / enter；false = 打印完就退出
  "hold": true,
  // >0 时覆盖 hold：最多保持多久后自动关闭（"0s" = 不限制）
  "pause": "30s",
  // 交互模式下无效输入的倒计时，到时关闭（“0s” 表示立即关闭）
  "closeDelay": "3s",
  // 名称模糊匹配的确认等待时长（超时后进入关闭倒计时）
  "suggestTimeout": "10s",
  // 默认只显示有效 key；true = 同时显示查询失败的 key
  "showInvalid": false,
  // 复制 key 的方式：auto / osc52 / 外部命令（如 clip.exe）
  "clipboard": "auto",
  // 复制后多久自动清除剪贴板（仅当内容仍是本次 key；"0s" = 关闭）
  "clipboardClear": "0s",
  // 无效 key 的展示方式：hide / dim / show
  "invalidMode": "hide",

  // 输出格式（互斥，优先级 raw > csv > json）
  "json": false,
  "csv": false,
  "raw": false,

  // 时间显示时区："local"（默认，运行环境本地时区）、"UTC"、"Asia/Shanghai" 或 "+08:00"
  "tz": "local",
  // 详情里是否额外显示 UTC 时间（默认关闭）
  "showUtc": false,

  // 只看名称包含这些子串的 key（数组或逗号分隔）
  "name": [],

  // 以下均为值等于默认值的可选项
  "width": 0,
  "noteWidth": 0,
  "keyPreview": 8,
  "sort": "config",
  "remaining": false,
  "noColor": false,
  "noLegend": false,
  "zebra": true,
  // ASCII 兼容模式（不用 ● ▲ █ ░ ■ □）
  "ascii": false,
  // 429 限流时按 Retry-After 等（最多 2s）重试一次
  "retry": true,
  // 日志："" 关闭、"-" 写 stderr、on/1 写默认文件、其他值为文件或目录
  "log": "",
  // 日志级别：debug / info / warn / error
  "logLevel": "info",
  "concurrency": 4,
  "timeout": "10s",
  "warn": 85,
  "failOnWarn": false

  // keys 文件路径可显式指定（默认：二进制同目录的 zenquota-keys.json）
  // "keysFile": "/path/to/zenquota-keys.json"
}
`

// defaultConfigFile 返回与二进制同目录的 zenquota-config.json；取不到可执行文件路径时退回当前目录。
func defaultConfigFile() string {
	if exe, err := os.Executable(); err == nil && exe != "" {
		return filepath.Join(filepath.Dir(exe), configFileName)
	}
	if wd, err := os.Getwd(); err == nil {
		return filepath.Join(wd, configFileName)
	}
	return configFileName
}

// writeConfigTemplate 写出配置模板（权限 0600）；已存在时需 -force。
func writeConfigTemplate(path string, force bool) error {
	if !force {
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("%s 已存在（如需覆盖请加 -force）", path)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(configTemplate), 0o600)
}

// envNameFor 把参数名映射成环境变量名：key-preview -> OPENCODE_GO_KEY_PREVIEW。
func envNameFor(flagName string) string {
	return "OPENCODE_GO_" + strings.ToUpper(strings.ReplaceAll(flagName, "-", "_"))
}

// normalizeConfigKey 把配置文件里的键归一成参数名，同时接受 keyPreview 与 key-preview。
func normalizeConfigKey(key string) string {
	var out strings.Builder
	for i, r := range key {
		if unicode.IsUpper(r) {
			if i > 0 {
				out.WriteByte('-')
			}
			out.WriteRune(unicode.ToLower(r))
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

// configValueString 把配置里的 JSON 值转成 flag 能解析的文本。
func configValueString(raw any) (string, bool) {
	switch value := raw.(type) {
	case string:
		return value, value != ""
	case bool:
		return strconv.FormatBool(value), true
	case json.Number:
		return value.String(), true
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64), true
	}
	return "", false
}

// readConfigFile 读取配置文件并去掉 JSONC 注释；文件不存在时返回空配置。
func readConfigFile(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	trimmed := strings.TrimSpace(string(stripJSONComments(data)))
	if trimmed == "" {
		return nil, nil
	}
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	decoder.UseNumber()
	var config map[string]any
	if err := decoder.Decode(&config); err != nil {
		return nil, fmt.Errorf("%s 不是合法的 JSON: %w", path, err)
	}
	return config, nil
}

// applyConfigOverrides 按“环境变量 > 配置文件”的顺序，为命令行没有显式设置的参数取值。
// 命令行显式传入的参数优先级最高，不会被覆盖。
func applyConfigOverrides(fs *flag.FlagSet, explicit map[string]bool, path string) error {
	values := make(map[string]string)
	multi := make(map[string][]string)
	// setValue 对可重复参数（如 -name）按逗号拆分，其余直接赋值。
	setValue := func(name, raw string) {
		if _, ok := fs.Lookup(name).Value.(*multiFlag); ok {
			for _, part := range strings.Split(raw, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					multi[name] = append(multi[name], trimmed)
				}
			}
			return
		}
		values[name] = raw
	}

	fs.VisitAll(func(f *flag.Flag) {
		if overrideSkip[f.Name] || explicit[f.Name] {
			return
		}
		if value, ok := os.LookupEnv(envNameFor(f.Name)); ok && value != "" {
			setValue(f.Name, value)
		}
	})

	config, err := readConfigFile(path)
	if err != nil {
		return err
	}
	for key, raw := range config {
		name := normalizeConfigKey(key)
		if overrideSkip[name] || explicit[name] {
			continue
		}
		if fs.Lookup(name) == nil {
			continue // 忽略旧版本残留的参数名，避免升级后启动失败
		}
		if _, ok := values[name]; ok {
			continue // 环境变量优先
		}
		if _, ok := multi[name]; ok {
			continue
		}
		// 可重复参数支持数组形式："name": ["gmail", "项目"]
		if list, ok := raw.([]any); ok {
			for _, item := range list {
				if value, ok := configValueString(item); ok {
					setValue(name, value)
				}
			}
			continue
		}
		if value, ok := configValueString(raw); ok {
			setValue(name, value)
		}
	}

	for name, value := range values {
		if err := fs.Set(name, value); err != nil {
			return fmt.Errorf("配置项 %s=%q 无效: %w", name, value, err)
		}
	}
	for name, parts := range multi {
		for _, part := range parts {
			if err := fs.Set(name, part); err != nil {
				return fmt.Errorf("配置项 %s=%q 无效: %w", name, part, err)
			}
		}
	}
	return nil
}
