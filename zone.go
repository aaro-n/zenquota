package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// zoneInfo 是当前使用的时间显示时区。
// 所有展示给用户的绝对时间都用它换算，UTC 只在详情里作为辅助信息出现。
type zoneInfo struct {
	Location *time.Location
	Label    string // 展示名：IANA 名 / UTC / 本地时区 / 固定偏移
}

// resolveZone 解析 -tz 的取值：
//   - 空 / local → 运行环境本地时区
//   - UTC / Z    → UTC
//   - +08:00     → 固定偏移
//   - 其它       → IANA 名称（如 Asia/Shanghai），失败时报错
func resolveZone(value string) (zoneInfo, error) {
	trimmed := strings.TrimSpace(value)
	switch strings.ToLower(trimmed) {
	case "", "local":
		return zoneInfo{Location: time.Local, Label: "本地时区"}, nil
	case "utc", "z":
		return zoneInfo{Location: time.UTC, Label: "UTC"}, nil
	}

	if location, ok := parseFixedOffset(trimmed); ok {
		return zoneInfo{Location: location, Label: trimmed}, nil
	}

	location, err := time.LoadLocation(trimmed)
	if err != nil {
		return zoneInfo{}, fmt.Errorf("未知时区 %q：可用 IANA 名称（如 Asia/Shanghai）、local、UTC 或 +08:00", value)
	}
	return zoneInfo{Location: location, Label: trimmed}, nil
}

// parseFixedOffset 解析 `+08:00` / `-05:30` 这种固定偏移。
func parseFixedOffset(value string) (*time.Location, bool) {
	if len(value) != 6 || (value[0] != '+' && value[0] != '-') || value[3] != ':' {
		return nil, false
	}
	hours, err := strconv.Atoi(value[1:3])
	if err != nil || hours > 23 {
		return nil, false
	}
	minutes, err := strconv.Atoi(value[4:6])
	if err != nil || minutes > 59 {
		return nil, false
	}
	offset := hours*3600 + minutes*60
	if value[0] == '-' {
		offset = -offset
	}
	return time.FixedZone(value, offset), true
}

// offsetLabel 返回某一时刻在该时区的数字偏移，如 `+0800`。
func offsetLabel(loc *time.Location, at time.Time) string {
	return at.In(loc).Format("-0700")
}

// zoneWithOffset 组合展示名与偏移，如 `Asia/Shanghai（+0800）`。
func zoneWithOffset(zone zoneInfo, at time.Time) string {
	return fmt.Sprintf("%s（%s）", zone.Label, offsetLabel(zone.Location, at))
}
