package chatgpt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// chatRequirements sentinel 握手产物：三个请求头 token。
type chatRequirements struct {
	Token          string // OpenAI-Sentinel-Chat-Requirements-Token（finalize 返回）
	ProofToken     string // OpenAI-Sentinel-Proof-Token（本地 PoW）
	TurnstileToken string // OpenAI-Sentinel-Turnstile-Token（本地解 dx；空串也放行）
}

// siteBase 站点根。path 一律写全 /backend-api/... 前缀（对齐 image2api 的 baseURL+path 写法）。
const siteBase = "https://chatgpt.com"

func apiURL(path string) string { return siteBase + path }

// getChatRequirements 反爬握手（对齐 image2api）：
// prepare{"p":指纹配置} → 读 proofofwork/turnstile → 本地计算 → finalize → requirements token。
// 2026-08-25 实测：free 账号 pow/turnstile 均 required，turnstile 解出空串可通过。
func (b *Browser) getChatRequirements(ctx context.Context, credential string) (*chatRequirements, error) {
	p := buildLegacyRequirementsToken(ChromeUA)

	path := "/backend-api/sentinel/chat-requirements/prepare"
	var prepare map[string]any
	if err := b.jsonFull(ctx, "POST", apiURL(path), credential, path,
		map[string]any{"p": p}, &prepare); err != nil {
		return nil, err
	}
	if arkose, _ := prepare["arkose"].(map[string]any); arkose["required"] == true {
		return nil, errors.New("chat-requirements requires arkose token")
	}
	proofToken := ""
	if powInfo, _ := prepare["proofofwork"].(map[string]any); powInfo["required"] == true {
		var err error
		proofToken, err = buildProofToken(strings.TrimSpace(stringValue(powInfo["seed"])),
			strings.TrimSpace(stringValue(powInfo["difficulty"])), ChromeUA)
		if err != nil {
			return nil, err
		}
	}
	turnstileToken := ""
	if tsInfo, _ := prepare["turnstile"].(map[string]any); tsInfo["required"] == true {
		turnstileToken = solveTurnstileToken(strings.TrimSpace(stringValue(tsInfo["dx"])), p)
	}

	path = "/backend-api/sentinel/chat-requirements/finalize"
	var data map[string]any
	if err := b.jsonFull(ctx, "POST", apiURL(path), credential, path,
		map[string]any{
			"prepare_token":   stringValue(prepare["prepare_token"]),
			"proof_token":     proofToken,
			"turnstile_token": turnstileToken,
		}, &data); err != nil {
		return nil, err
	}
	token := strings.TrimSpace(stringValue(data["token"]))
	if token == "" {
		return nil, errors.New("chat-requirements missing token")
	}
	return &chatRequirements{Token: token, ProofToken: proofToken, TurnstileToken: turnstileToken}, nil
}

// jsonFull 带全套浏览器头的 JSON 请求（握手/prepare/提交共用）。
func (b *Browser) jsonFull(ctx context.Context, method, u, credential, path string, body any, out any) error {
	req, err := b.newReq(method, u)
	if err != nil {
		return err
	}
	hdr := map[string]string{"Content-Type": "application/json", "Accept": "application/json"}
	b.fullHeaders(req, credential, path, hdr)
	if body != nil {
		bs, _ := json.Marshal(body)
		req.SetBodyBytes(bs)
	}
	resp, err := req.SendWithContext(ctx)
	if err != nil {
		return err
	}
	defer resp.Close()
	if code := resp.StatusCode(); code < 200 || code >= 300 {
		return classifyStatusError(code, short(resp.String(), 200))
	}
	if out != nil {
		return json.Unmarshal(resp.Body(), out)
	}
	return nil
}

// stringValue / intValue / newUUID：image2api util 同款宽松取值
func stringValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}

func intValue(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case float32:
		return int(x)
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	default:
		return 0
	}
}

func newUUID() string { return uuid.NewString() }

// contentPolicyMarkers ChatGPT 内容审核拒绝的稳定话术（image2api 同款）。
// 命中即终态：不重试、不换账号——同提示词在任何号上都会被拒。
var contentPolicyMarkers = []string{
	"this request may violate our content polic",
	"this prompt may violate our content polic",
	"may violate our content policies",
	"该提示可能违反",
	"可能违反",
	"违反我们的内容政策",
	"i can't help with",
	"i can\u2019t help with",
	"i cannot help with",
	"i can't assist with",
	"i can\u2019t assist with",
	"i cannot assist with",
	"i'm unable to help with",
	"i\u2019m unable to help with",
	"can't create images",
	"can\u2019t create images",
	"cannot create images",
	"can't generate images",
	"can\u2019t generate images",
	"cannot generate images",
	"unable to create images",
	"unable to generate images",
}

// detectContentPolicyRejection 产出文本是否为审核拒绝（大小写不敏感）。
func detectContentPolicyRejection(text string) bool {
	if text == "" {
		return false
	}
	lower := strings.ToLower(text)
	for _, m := range contentPolicyMarkers {
		if strings.Contains(text, m) || strings.Contains(lower, m) {
			return true
		}
	}
	return false
}
