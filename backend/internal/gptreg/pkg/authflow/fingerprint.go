package authflow

import (
	"crypto/rand"
	"fmt"
	mathrand "math/rand"
	"net/url"
	"time"
)

// ChromeProfile 是一套**内部自洽**的桌面 Chrome 指纹。
//
// 自洽是关键：HTTP 层发的 UA/sec-ch-ua 必须与喂给 sentinel sdk.js 的
// navigator/platform/vendor/屏幕/语言完全一致，任何一处"漏发/错配"都会让
// Cloudflare / OpenAI 的对端一眼看穿（上游 warmup 403 的教训）。
type ChromeProfile struct {
	UserAgent           string
	SecChUA             string
	SecChUAMobile       string
	SecChUAPlatform     string
	FullVersionList     string
	Arch                string
	Bitness             string
	PlatformVersion     string
	Model               string
	Platform            string // navigator.platform
	Vendor              string
	Language            string
	LangFull            string // Accept-Language 值
	ScreenW             int
	ScreenH             int
	HardwareConcurrency int
	DeviceMemory        int
	MaxTouchPoints      int
	DevicePixelRatio    float64
	// Timezone 每次会话初始化时由调用方注入（IP 国家联动），见 DefaultProfile。
	Timezone string
}

// DefaultProfile 返回固定的一套桌面 Chrome/146 画像（与 TransportProfile=chrome_146
// 的 TLS/HTTP2 指纹一致）。
// timezone 空则用默认 UTC（调用方可先打 cloudflare trace 再按国家覆盖）。
func DefaultProfile(timezone string) ChromeProfile {
	if timezone == "" {
		timezone = "UTC"
	}
	return ChromeProfile{
		UserAgent:           "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/146.0.0.0 Safari/537.36",
		SecChUA:             `"Chromium";v="146", "Google Chrome";v="146", "Not.A/Brand";v="24"`,
		SecChUAMobile:       "?0",
		SecChUAPlatform:     `"Windows"`,
		FullVersionList:     `"Chromium";v="146.0.0.0", "Google Chrome";v="146.0.0.0", "Not.A/Brand";v="24.0.0.0"`,
		Arch:                `"x86"`,
		Bitness:             `"64"`,
		PlatformVersion:     `"15.0.0"`,
		Model:               `""`,
		Platform:            "Win32",
		Vendor:              "Google Inc.",
		Language:            "en-US",
		LangFull:            "en-US,en;q=0.9",
		ScreenW:             1920,
		ScreenH:             1080,
		HardwareConcurrency: 8,
		DeviceMemory:        8,
		MaxTouchPoints:      0,
		DevicePixelRatio:    1,
		Timezone:            timezone,
	}
}

// CountryTimezone 把 CF trace 的国家码映射到合理的 IANA 时区。
// 未命中时返回 ""（调用方保持默认）。
func CountryTimezone(country string) string {
	m := map[string]string{
		"US": "America/New_York", "CA": "America/Toronto", "BR": "America/Sao_Paulo",
		"GB": "Europe/London", "DE": "Europe/Berlin", "FR": "Europe/Paris",
		"NL": "Europe/Amsterdam", "PL": "Europe/Warsaw", "UA": "Europe/Kyiv",
		"TR": "Europe/Istanbul", "RU": "Europe/Moscow",
		"IN": "Asia/Kolkata", "JP": "Asia/Tokyo", "KR": "Asia/Seoul",
		"SG": "Asia/Singapore", "HK": "Asia/Hong_Kong", "TW": "Asia/Taipei",
		"TH": "Asia/Bangkok", "VN": "Asia/Ho_Chi_Minh", "ID": "Asia/Jakarta",
		"AE": "Asia/Dubai", "IL": "Asia/Jerusalem",
		"AU": "Australia/Sydney", "NZ": "Pacific/Auckland",
		"EG": "Africa/Cairo", "ZA": "Africa/Johannesburg",
		"MX": "America/Mexico_City", "AR": "America/Argentina/Buenos_Aires",
		"PH": "Asia/Manila", "MY": "Asia/Kuala_Lumpur",
	}
	return m[country]
}

// TimezoneFromCountry 便捷入口：给国家码返回带联动时区的 profile。
func (p ChromeProfile) WithCountry(country string) ChromeProfile {
	if tz := CountryTimezone(country); tz != "" {
		p.Timezone = tz
	}
	return p
}

// commonHeaders 是 XHR/JSON 类请求的头（Referer 同源 → Origin 同源）。
func (p ChromeProfile) commonHeaders(referer string, deviceID string, datadog map[string]string) map[string]string {
	origin := "https://chatgpt.com"
	if u, err := url.Parse(referer); err == nil && u.Scheme != "" && u.Host != "" {
		origin = u.Scheme + "://" + u.Host
	}
	h := p.baseHeaders(referer)
	h["Accept"] = "application/json"
	h["Origin"] = origin
	h["Sec-Fetch-Dest"] = "empty"
	h["Sec-Fetch-Mode"] = "cors"
	h["Sec-Fetch-Site"] = "same-origin"
	h["Priority"] = "u=1, i"
	if hostContains(origin, "auth.openai.com") && deviceID != "" {
		h["oai-device-id"] = deviceID
	}
	mergeDatadog(h, datadog)
	return h
}

// navigationHeaders 是整页导航类请求的头（warmup/authorize 跳转）。
// referer 为空时 site=none（首次直达），否则调用方再按跳转语义覆盖。
func (p ChromeProfile) navigationHeaders() map[string]string {
	h := map[string]string{
		"Accept":                    "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8",
		"Accept-Language":           p.LangFull,
		"Accept-Encoding":           "gzip, deflate, br, zstd",
		"Sec-Fetch-Dest":            "document",
		"Sec-Fetch-Mode":            "navigate",
		"Sec-Fetch-Site":            "none",
		"Sec-Fetch-User":            "?1",
		"Upgrade-Insecure-Requests": "1",
		"Priority":                  "u=0, i",
	}
	p.injectClientHints(h)
	h["User-Agent"] = p.UserAgent
	return h
}

// baseHeaders 公共头 + Chromium client hints 全套。
func (p ChromeProfile) baseHeaders(referer string) map[string]string {
	h := map[string]string{
		"User-Agent":      p.UserAgent,
		"Referer":         referer,
		"Accept-Language": p.LangFull,
		"Accept-Encoding": "gzip, deflate, br, zstd",
	}
	p.injectClientHints(h)
	return h
}

// injectClientHints 只给 Chromium 画像发；Safari/Firefox 画像这组键全空 → 一个都不发。
func (p ChromeProfile) injectClientHints(h map[string]string) {
	h["sec-ch-ua"] = p.SecChUA
	h["sec-ch-ua-mobile"] = p.SecChUAMobile
	h["sec-ch-ua-platform"] = p.SecChUAPlatform
	if p.FullVersionList != "" {
		h["sec-ch-ua-full-version-list"] = p.FullVersionList
	}
	if p.Arch != "" {
		h["sec-ch-ua-arch"] = p.Arch
	}
	if p.Bitness != "" {
		h["sec-ch-ua-bitness"] = p.Bitness
	}
	if p.Model != "" && p.Model != `""` {
		h["sec-ch-ua-model"] = p.Model
	}
	if p.PlatformVersion != "" {
		h["sec-ch-ua-platform-version"] = p.PlatformVersion
	}
}

func hostContains(origin, substr string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return contains(u.Host, substr)
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || (len(s) > len(sub) && (indexOf(s, sub) >= 0)))
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// datadogTrace 生成一组 Datadog RUM 追踪头（对齐上游，避免 OTP silent-drop）。
func datadogTrace() map[string]string {
	tid := randHex(16)
	now := time.Now().Unix()
	sid := rand63()
	pid := rand63()
	return map[string]string{
		"traceparent":                 fmt.Sprintf("00-0000000000000000%s-%016x-01", tid, randUint64()),
		"x-datadog-trace-id":          sid,
		"x-datadog-parent-id":         pid,
		"x-datadog-sampling-priority": "1",
		"x-datadog-origin":            "rum",
		"x-datadog-tags":              fmt.Sprintf("_dd.p.id=%s,_dd.p.tid=%08x00000000,_dd.b.sr=1", tid, now),
	}
}

func mergeDatadog(h map[string]string, dd map[string]string) {
	if dd == nil {
		return
	}
	for k, v := range dd {
		h[k] = v
	}
}

func randHex(n int) string {
	b := make([]byte, n/2)
	_, _ = rand.Read(b)
	const hexd = "0123456789abcdef"
	out := make([]byte, n)
	for i, x := range b {
		out[2*i] = hexd[x>>4]
		out[2*i+1] = hexd[x&0x0f]
	}
	return string(out)
}

func randUint64() uint64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return uint64(b[0])<<56 | uint64(b[1])<<48 | uint64(b[2])<<40 | uint64(b[3])<<32 |
		uint64(b[4])<<24 | uint64(b[5])<<16 | uint64(b[6])<<8 | uint64(b[7])
}

func rand63() string {
	return fmt.Sprintf("%d", randUint64()>>1)
}

func pick[T any](items []T) T {
	return items[mathrand.Intn(len(items))]
}

var (
	firstNames = []string{"James", "John", "Robert", "Michael", "William", "David", "Richard", "Joseph", "Thomas", "Charles", "Mary", "Patricia", "Jennifer", "Linda", "Elizabeth", "Barbara", "Susan", "Jessica", "Sarah", "Karen"}
	lastNames  = []string{"Smith", "Johnson", "Williams", "Brown", "Jones", "Garcia", "Miller", "Davis", "Rodriguez", "Martinez", "Wilson", "Anderson", "Taylor", "Thomas"}
)

// randomName 与上游同口径的随机英文名。
func randomName() string { return pick(firstNames) + " " + pick(lastNames) }

// randomBirthdate 1985-2000 之间的随机日期。
func randomBirthdate() string {
	return fmt.Sprintf("%d-%02d-%02d",
		1985+mathrand.Intn(16), 1+mathrand.Intn(12), 1+mathrand.Intn(28))
}

// randomPassword 16 位随机密码（不含易混淆字符）。
func randomPassword() string {
	const charset = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789!@#$%^&*"
	b := make([]byte, 16)
	for i := range b {
		b[i] = charset[mathrand.Intn(len(charset))]
	}
	return string(b)
}
