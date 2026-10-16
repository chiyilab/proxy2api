package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// 上游错误分类：池内按类决定是否换号重试。
type UpstreamErrKind int

const (
	UpstreamRetryable UpstreamErrKind = iota // 网络/5xx/超时/429：换渠道重试
	UpstreamJobFailed                        // 上游 failed 帧：文案已是用户可读
	UpstreamInvalid                          // 4xx：参数类拒绝，透传不重试
	UpstreamAuth                             // 401/403：该账号 key 失效
)

type UpstreamError struct {
	Kind UpstreamErrKind
	Msg  string
}

func (e *UpstreamError) Error() string { return e.Msg }

func upstreamErr(kind UpstreamErrKind, format string, args ...any) *UpstreamError {
	return &UpstreamError{Kind: kind, Msg: fmt.Sprintf(format, args...)}
}

// UpstreamClient 同构 /v1 协议上游的 HTTP 客户端：任务提交走
// POST {base}/v1/generate 的 NDJSON 流（首帧 jobId → 心跳空行 → 终态帧），
// 断流后携 jobId 重发续等；参考素材先经 {base}/v1/uploads 预签名重传，
// 换回上游自己的对象 key 再随任务提交。
type UpstreamClient struct {
	HTTP *http.Client
}

func NewUpstreamClient() *UpstreamClient {
	// 不设总超时：Generate 的 NDJSON 流可等几十分钟，生命周期由调用方 ctx 控制。
	return &UpstreamClient{HTTP: &http.Client{}}
}

// New fun autowire 钩子：reflect.New 零值后回调补 HTTP 客户端。
func (c *UpstreamClient) New() { c.HTTP = &http.Client{} }

// NormalizeBaseURL 去尾斜杠；要求 http(s) 绝对地址。
func NormalizeBaseURL(raw string) (string, error) {
	base := strings.TrimSpace(raw)
	base = strings.TrimRight(base, "/")
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return "", errors.New("渠道地址需为 http:// 或 https:// 开头的完整地址")
	}
	return base, nil
}

// V1Frame NDJSON 流单帧。
type V1Frame struct {
	JobID          string `json:"jobId"`
	Status         string `json:"status"`
	Result         string `json:"result"`
	Error          string `json:"error"`
	CreditsCharged int64  `json:"creditsCharged"`
}

// Stream 打开一次 /v1/generate 并返回 200 响应（调用方负责 Close + 逐行消费）。
// 非 200 已按错误分类关闭并返回 *UpstreamError。
func (c *UpstreamClient) Stream(ctx context.Context, baseURL, apiKey string, payload []byte, waitSeconds int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/generate", bytes.NewReader(payload))
	if err != nil {
		return nil, upstreamErr(UpstreamRetryable, "build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	if waitSeconds > 0 {
		req.Header.Set("X-Wait-Seconds", fmt.Sprintf("%d", waitSeconds))
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, upstreamErr(UpstreamRetryable, "upstream request: %v", err)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		resp.Body.Close() //nolint:errcheck
		return nil, upstreamErr(UpstreamAuth, "upstream auth failed: HTTP %d", resp.StatusCode)
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		resp.Body.Close() //nolint:errcheck
		return nil, upstreamErr(UpstreamRetryable, "upstream HTTP %d", resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		defer resp.Body.Close() //nolint:errcheck
		msg := fmt.Sprintf("upstream rejected: HTTP %d", resp.StatusCode)
		var eb struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096)); json.Unmarshal(data, &eb) == nil && eb.Error.Message != "" {
			msg = eb.Error.Message
		}
		return nil, upstreamErr(UpstreamInvalid, "%s", msg)
	}
	return resp, nil
}

// Generate 提交生成任务并等待终态；返回产物 URL；断流携 jobId 续等一次。
func (c *UpstreamClient) Generate(ctx context.Context, baseURL, apiKey string, payload []byte, waitSeconds int64) (string, error) {
	result, jobID, err := c.generateOnce(ctx, baseURL, apiKey, payload, waitSeconds, "")
	if err == nil || jobID == "" {
		return result, err
	}
	var ue *UpstreamError
	if !errors.As(err, &ue) || ue.Kind != UpstreamRetryable {
		return "", err
	}
	result, _, err = c.generateOnce(ctx, baseURL, apiKey, payload, waitSeconds, jobID)
	return result, err
}

// generateOnce 发一次 /v1/generate；resumeJobID 非空时走重连模式。
func (c *UpstreamClient) generateOnce(ctx context.Context, baseURL, apiKey string, payload []byte, waitSeconds int64, resumeJobID string) (string, string, error) {
	body := payload
	if resumeJobID != "" {
		resume, _ := json.Marshal(map[string]any{"jobId": resumeJobID})
		body = resume
	}
	resp, err := c.Stream(ctx, baseURL, apiKey, body, waitSeconds)
	if err != nil {
		return "", resumeJobID, err
	}
	defer resp.Body.Close() //nolint:errcheck

	var jobID = resumeJobID
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue // 心跳空行
		}
		var frame V1Frame
		if json.Unmarshal([]byte(line), &frame) != nil {
			continue
		}
		if frame.JobID != "" {
			jobID = frame.JobID
		}
		switch frame.Status {
		case "succeeded":
			if frame.Result == "" {
				return "", jobID, upstreamErr(UpstreamJobFailed, "上游任务成功但未返回产物地址")
			}
			return frame.Result, jobID, nil
		case "failed":
			msg := strings.TrimSpace(frame.Error)
			if msg == "" {
				msg = "上游任务失败"
			}
			return "", jobID, upstreamErr(UpstreamJobFailed, "%s", msg)
		}
	}
	if err := scanner.Err(); err != nil {
		return "", jobID, upstreamErr(UpstreamRetryable, "stream read: %v", err)
	}
	return "", jobID, upstreamErr(UpstreamRetryable, "stream closed before terminal frame")
}

// UploadRef 经上游 /v1/uploads 预签名重传参考素材，返回上游对象 key。
func (c *UpstreamClient) UploadRef(ctx context.Context, baseURL, apiKey, kind, mime string, data []byte) (string, error) {
	reqBody, _ := json.Marshal(map[string]string{"kind": kind, "mime": mime})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/uploads", bytes.NewReader(reqBody))
	if err != nil {
		return "", upstreamErr(UpstreamRetryable, "build uploads request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", upstreamErr(UpstreamRetryable, "uploads request: %v", err)
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", upstreamErr(UpstreamAuth, "upstream auth failed: HTTP %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return "", upstreamErr(UpstreamRetryable, "uploads HTTP %d", resp.StatusCode)
	}
	var presign struct {
		Key string `json:"key"`
		URL string `json:"url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&presign); err != nil || presign.Key == "" || presign.URL == "" {
		return "", upstreamErr(UpstreamRetryable, "uploads bad response")
	}
	put, err := http.NewRequestWithContext(ctx, http.MethodPut, presign.URL, bytes.NewReader(data))
	if err != nil {
		return "", upstreamErr(UpstreamRetryable, "build PUT: %v", err)
	}
	put.Header.Set("Content-Type", mime)
	putResp, err := c.HTTP.Do(put)
	if err != nil {
		return "", upstreamErr(UpstreamRetryable, "PUT object: %v", err)
	}
	defer putResp.Body.Close() //nolint:errcheck
	if putResp.StatusCode/100 != 2 {
		return "", upstreamErr(UpstreamRetryable, "PUT object HTTP %d", putResp.StatusCode)
	}
	return presign.Key, nil
}

// UpstreamModel 上游 /v1/models 返回的模型规格。
type UpstreamModel struct {
	ID              string            `json:"id"`
	Kind            string            `json:"kind"`
	Qualities       []string          `json:"qualities"`
	Duration        *UpstreamDuration `json:"duration,omitempty"`
	RefImages       int64             `json:"refImages"`
	RefVideos       int64             `json:"refVideos"`
	RefAudios       int64             `json:"refAudios"`
	RefVideoSeconds int64             `json:"refVideoSeconds,omitempty"`
	RefAudioSeconds int64             `json:"refAudioSeconds,omitempty"`
}

// UpstreamDuration 上游模型的时长能力：fixed/options/range；缺省 = 无时长概念。
type UpstreamDuration struct {
	Mode    string  `json:"mode"`
	Seconds int64   `json:"seconds,omitempty"`
	Min     int64   `json:"min,omitempty"`
	Max     int64   `json:"max,omitempty"`
	Options []int64 `json:"options,omitempty"`
}

// Models 拉取上游可售模型列表（GET /v1/models）。
func (c *UpstreamClient) Models(ctx context.Context, baseURL, apiKey string) ([]UpstreamModel, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/models", nil)
	if err != nil {
		return nil, upstreamErr(UpstreamRetryable, "build models request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, upstreamErr(UpstreamRetryable, "models request: %v", err)
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, upstreamErr(UpstreamAuth, "upstream auth failed: HTTP %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, upstreamErr(UpstreamRetryable, "models HTTP %d", resp.StatusCode)
	}
	var models []UpstreamModel
	if err := json.NewDecoder(resp.Body).Decode(&models); err != nil {
		return nil, upstreamErr(UpstreamRetryable, "models decode: %v", err)
	}
	return models, nil
}

// Balance 上游 /v1/balance：只取 balance 字段，其余字段忽略。
func (c *UpstreamClient) Balance(ctx context.Context, baseURL, apiKey string) (*int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/balance", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("balance HTTP %d", resp.StatusCode)
	}
	var b struct {
		Balance int64 `json:"balance"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&b); err != nil {
		return nil, err
	}
	return &b.Balance, nil
}
