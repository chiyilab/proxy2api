package aistudio

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
)

// Worker 包装单个 goWAARuntime:proof 生成串行,发送/流式并发
type Worker struct {
	accountID   string
	runtime     *goWAARuntime
	operationMu sync.Mutex
}

// NewWorker 启动一个纯 Go WAA runtime
func NewWorker(ctx context.Context, accountID string, options Options) (*Worker, error) {
	if accountID == "" {
		return nil, fmt.Errorf("缺少账户 ID")
	}
	runtime, err := newGoWAARuntime(ctx, options)
	if err != nil {
		return nil, err
	}
	return &Worker{accountID: accountID, runtime: runtime}, nil
}

// Prepare 生成 fresh proof 并写入请求指定的 WAA field(每个 proof 只绑一次请求)
func (worker *Worker) Prepare(ctx context.Context, request ProtectedRequest) (PreparedProtectedRequest, error) {
	start, end, err := arrayElementSpan(request.Body, request.ProofField-1)
	if err != nil {
		return PreparedProtectedRequest{}, fmt.Errorf("受保护请求缺少 WAA field %d: %w", request.ProofField, err)
	}
	worker.operationMu.Lock()
	defer worker.operationMu.Unlock()
	digest := sha256.Sum256([]byte(request.Prompt))
	proof, err := worker.runtime.Proof(ctx, fmt.Sprintf("%x", digest), request.PagePrompt)
	if err != nil {
		return PreparedProtectedRequest{}, fmt.Errorf("生成 fresh WAA proof: %w", err)
	}
	encoded, err := json.Marshal(proof)
	if err != nil {
		return PreparedProtectedRequest{}, fmt.Errorf("编码 WAA proof: %w", err)
	}
	body := make([]byte, 0, len(request.Body)-(end-start)+len(encoded))
	body = append(append(append(body, request.Body[:start]...), encoded...), request.Body[end:]...)
	headers, err := worker.runtime.ProtocolHeaders(ctx)
	if err != nil {
		return PreparedProtectedRequest{}, err
	}
	return PreparedProtectedRequest{Body: body, Headers: headers}, nil
}

// SendProtected 以官网页面 fetch 的请求形状流式发送受保护请求
func (worker *Worker) SendProtected(ctx context.Context, rawURL string, headers http.Header, body []byte) (*ProtectedResponse, error) {
	return worker.runtime.SendProtected(ctx, rawURL, headers, body)
}

// ProtocolHeaders 返回官网动态公共头
func (worker *Worker) ProtocolHeaders(ctx context.Context) (http.Header, error) {
	return worker.runtime.ProtocolHeaders(ctx)
}

// StorageCookies 导出当前 storage cookies(Set-Cookie 合并后的最新状态)
func (worker *Worker) StorageCookies(ctx context.Context) ([]byte, error) {
	return worker.runtime.StorageCookies(ctx)
}

// State 返回 runtime 可观察状态
func (worker *Worker) State() State {
	return worker.runtime.State()
}

// Close 结束 VM 生命周期
func (worker *Worker) Close() error {
	return worker.runtime.Close()
}

// arrayElementSpan 返回紧凑 JSON 顶层数组第 index 个元素的字节范围
func arrayElementSpan(body []byte, index int) (int, int, error) {
	depth, element, start := 0, 0, -1
	inString, escaped := false, false
	for position, char := range body {
		if inString {
			switch {
			case escaped:
				escaped = false
			case char == '\\':
				escaped = true
			case char == '"':
				inString = false
			}
			continue
		}
		switch char {
		case '"':
			inString = true
		case '[', '{':
			depth++
			if depth == 1 {
				continue
			}
		case ']', '}':
			depth--
			if depth == 0 {
				if element == index && start >= 0 {
					return start, position, nil
				}
				return 0, 0, fmt.Errorf("顶层数组只有 %d 个元素", element+1)
			}
		case ',':
			if depth == 1 {
				if element == index {
					return start, position, nil
				}
				element++
				start = -1
				continue
			}
		}
		if depth >= 1 && element == index && start < 0 {
			start = position
		}
	}
	return 0, 0, fmt.Errorf("顶层数组只有 %d 个元素", element)
}
