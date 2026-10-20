//go:build windows

package aistudio

import (
	"os"
	"strings"
	"time"
)

// localAccountLocale Windows 没有 LC_* 约定:先认 LANG 系列环境变量,
// 取不到退回 fallbackAccountLocale(部署在 Linux 容器,本地仅开发用)。
func localAccountLocale() string {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		value := strings.TrimSpace(os.Getenv(name))
		if value == "" || strings.EqualFold(value, "C") || strings.EqualFold(value, "POSIX") {
			continue
		}
		value, _, _ = strings.Cut(value, ".")
		value, _, _ = strings.Cut(value, "@")
		return strings.ReplaceAll(value, "_", "-")
	}
	return fallbackAccountLocale
}

// localAccountTimezone Windows time.Local 是 "China Standard Time" 这类
// 显示名,IANA 装载不了;认 TZ 环境变量,取不到退回 fallbackAccountTimezone。
func localAccountTimezone() string {
	for _, value := range []string{os.Getenv("TZ"), time.Local.String()} {
		value = strings.TrimSpace(strings.TrimPrefix(value, ":"))
		if value == "" || value == "Local" {
			continue
		}
		if _, err := time.LoadLocation(value); err == nil {
			return value
		}
	}
	return fallbackAccountTimezone
}
