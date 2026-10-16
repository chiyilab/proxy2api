package chatgpt

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/rand"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/sha3"
)

// 与 image2api 同源的 sentinel PoW/指纹配置（chatgpt.com 反爬握手核心）。
// 常量需与请求头 oai-client-version / oai-client-build-number 保持一致。

// defaultPOWScriptSrc 与参考实现一致：真实握手时会从 chatgpt.com 的 HTML 里解析
// script src/data-build，这里用其兜底值（不额外发一次页面请求）。
const defaultPOWScriptSrc = "https://chatgpt.com/backend-api/sentinel/sdk.js"

// procStart 进程起点：perf 字段用"启动至今毫秒"，与 JS performance.now() 同量级。
var procStart = time.Now()

var (
	cores             = []int{8, 16, 24, 32}
	documentKeys      = []string{"__reactContainer$fzelfjyxej8", "_reactListening5dehydibo78", "location"}
	screenResolutions = [][2]int{{1920, 1080}, {1440, 900}, {2560, 1440}, {3840, 2160}}
	navKeys           = []string{
		"registerProtocolHandler−function registerProtocolHandler() { [native code] }",
		"storage−[object StorageManager]",
		"locks−[object LockManager]",
		"appCodeName−Mozilla",
		"permissions−[object Permissions]",
		"share−function share() { [native code] }",
		"webdriver−false",
		"managed−[object NavigatorManagedData]",
		"canShare−function canShare() { [native code] }",
		"vendor−Google Inc.",
		"mediaDevices−[object MediaDevices]",
		"vibrate−function vibrate() { [native code] }",
		"storageBuckets−[object StorageBucketManager]",
		"mediaCapabilities−[object MediaCapabilities]",
		"cookieEnabled−true",
		"virtualKeyboard−[object VirtualKeyboard]",
		"product−Gecko",
		"presentation−[object Presentation]",
		"onLine−true",
		"mimeTypes−[object MimeTypeArray]",
		"credentials−[object CredentialsContainer]",
		"serviceWorker−[object ServiceWorkerContainer]",
		"keyboard−[object Keyboard]",
		"gpu−[object GPU]",
		"doNotTrack",
		"serial−[object Serial]",
		"pdfViewerEnabled−true",
		"language−zh-CN",
		"geolocation−[object Geolocation]",
		"userAgentData−[object NavigatorUAData]",
		"getUserMedia−function getUserMedia() { [native code] }",
		"sendBeacon−function sendBeacon() { [native code] }",
		"hardwareConcurrency−32",
		"windowControlsOverlay−[object WindowControlsOverlay]",
		"0",
		"window",
		"self",
		"document",
		"name",
		"location",
		"customElements",
		"history",
		"navigation",
		"innerWidth",
		"innerHeight",
		"scrollX",
		"scrollY",
		"visualViewport",
		"screenX",
		"screenY",
		"outerWidth",
		"outerHeight",
		"devicePixelRatio",
		"screen",
		"chrome",
		"navigator",
		"onresize",
		"performance",
		"crypto",
		"indexedDB",
		"sessionStorage",
		"localStorage",
		"scheduler",
		"alert",
		"atob",
		"btoa",
		"fetch",
		"matchMedia",
		"postMessage",
		"queueMicrotask",
		"requestAnimationFrame",
		"setInterval",
		"setTimeout",
		"caches",
		"__NEXT_DATA__",
		"__BUILD_MANIFEST",
		"__NEXT_PRELOADREADY",
	}
	winKeys = []string{
		"0",
		"window",
		"self",
		"document",
		"name",
		"location",
		"customElements",
		"history",
		"navigation",
		"innerWidth",
		"innerHeight",
		"scrollX",
		"scrollY",
		"visualViewport",
		"screenX",
		"screenY",
		"outerWidth",
		"outerHeight",
		"devicePixelRatio",
		"screen",
		"chrome",
		"navigator",
		"onresize",
		"performance",
		"crypto",
		"indexedDB",
		"sessionStorage",
		"localStorage",
		"scheduler",
		"alert",
		"atob",
		"btoa",
		"fetch",
		"matchMedia",
		"postMessage",
		"queueMicrotask",
		"requestAnimationFrame",
		"setInterval",
		"setTimeout",
		"caches",
		"__NEXT_DATA__",
		"__BUILD_MANIFEST",
		"__NEXT_PRELOADREADY",
	}
)

func buildLegacyRequirementsToken(userAgent string) string {
	cfg := buildPOWConfig(userAgent)
	body, _ := json.Marshal(cfg)
	return "gAAAAAC" + base64.StdEncoding.EncodeToString(body)
}

func buildProofToken(seed, difficulty, userAgent string) (string, error) {
	cfg := buildPOWConfig(userAgent)
	answer, solved := powGenerate(seed, difficulty, cfg, 500000)
	if !solved {
		return "", errors.New("failed to solve proof token")
	}
	return "gAAAAAB" + answer, nil
}

func buildPOWConfig(userAgent string) []any {
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	screen := screenResolutions[rng.Intn(len(screenResolutions))]
	// 与 chatgpt2api 对齐：本地时间用美东（GMT-0500），语言 en-US。
	loc := time.FixedZone("GMT-0500", -5*3600)
	legacyTime := time.Now().In(loc).Format("Mon Jan 02 2006 15:04:05") + " GMT-0500 (Eastern Standard Time)"
	// perf 量级对齐 time.perf_counter()*1000：进程启动以来的毫秒数
	perfMS := float64(time.Since(procStart).Microseconds()) / 1000.0
	return []any{
		screen[0] + screen[1],
		legacyTime,
		4294705152,
		1,
		userAgent,
		defaultPOWScriptSrc,
		"",
		"en-US",
		"en-US,es-US,en,es",
		rng.Float64(),
		navKeys[rng.Intn(len(navKeys))],
		documentKeys[rng.Intn(len(documentKeys))],
		winKeys[rng.Intn(len(winKeys))],
		perfMS,
		newUUID(),
		"",
		cores[rng.Intn(len(cores))],
		float64(timeMillis()) - perfMS,
		0, 0, 0, 0, 0, 0,
		0, // 0 = edge/chrome, 1 = firefox
	}
}

func powGenerate(seed, difficulty string, cfg []any, limit int) (string, bool) {
	target, err := hex.DecodeString(strings.TrimSpace(difficulty))
	if err != nil {
		return "", false
	}
	diffLen := len(strings.TrimSpace(difficulty)) / 2
	seedBytes := []byte(seed)
	head1, _ := json.Marshal(cfg[:3])
	head2, _ := json.Marshal(cfg[4:9])
	head3, _ := json.Marshal(cfg[10:])
	static1 := []byte(string(head1[:len(head1)-1]) + ",")
	static2 := []byte("," + string(head2[1:len(head2)-1]) + ",")
	static3 := []byte("," + string(head3[1:]))

	for i := 0; i < limit; i++ {
		finalJSON := append([]byte{}, static1...)
		finalJSON = append(finalJSON, []byte(strconv.Itoa(i))...)
		finalJSON = append(finalJSON, static2...)
		finalJSON = append(finalJSON, []byte(strconv.Itoa(i>>1))...)
		finalJSON = append(finalJSON, static3...)
		encoded := base64.StdEncoding.EncodeToString(finalJSON)
		sum := sha3.Sum512(append(seedBytes, []byte(encoded)...))
		if bytesCompare(sum[:diffLen], target) <= 0 {
			return encoded, true
		}
	}
	fallback := "wQ8Lk5FbGpA2NcR9dShT6gYjU7VxZ4D" + base64.StdEncoding.EncodeToString([]byte(`"`+seed+`"`))
	return fallback, false
}

func bytesCompare(a, b []byte) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

func timeMillis() int64 { return time.Now().UnixNano() / int64(time.Millisecond) }
