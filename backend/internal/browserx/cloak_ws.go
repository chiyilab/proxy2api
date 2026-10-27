package browserx

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-rod/rod/lib/cdp"
	"github.com/gorilla/websocket"
)

// cloakWS 是 rod 的 WebSocketable 实现：握手时带 Origin，
// 因为 cloakserve 有 WS Origin 校验，rod 自带 dialer 不带 Origin 会被 400。
type cloakWS struct {
	conn *websocket.Conn
}

func (w *cloakWS) Send(data []byte) error {
	return w.conn.WriteMessage(websocket.TextMessage, data)
}

func (w *cloakWS) Read() ([]byte, error) {
	for {
		_, data, err := w.conn.ReadMessage()
		if err != nil {
			return nil, err
		}
		if len(data) > 0 {
			return data, nil
		}
	}
}

// dialCloakWS 连 cloakserve 的浏览器 ws 地址。
// cloakserve 启动需要时间，且对 Origin 有校验，这里会：
//   - 最多重试 60 秒（等浏览器起来）
//   - 逐个尝试多种 Origin
//   - 失败时把 HTTP 状态与响应体带进错误里，便于定位
func dialCloakWS(wsURL string) (*cloakWS, error) {
	u, err := url.Parse(wsURL)
	if err != nil {
		return nil, err
	}
	origins := []string{
		"http://" + u.Host,
		"http://localhost:9222",
		"http://127.0.0.1:9222",
		"http://localhost",
		"devtools://devtools",
	}
	deadline := time.Now().Add(60 * time.Second)
	var lastErr error
	for attempt := 0; time.Now().Before(deadline); attempt++ {
		for _, origin := range origins {
			d := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
			h := http.Header{}
			h.Set("Origin", origin)
			h.Set("User-Agent", "Mozilla/5.0")
			conn, resp, derr := d.Dial(wsURL, h)
			if derr == nil {
				return &cloakWS{conn: conn}, nil
			}
			if resp != nil {
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
				resp.Body.Close()
				lastErr = fmt.Errorf("origin=%s status=%d body=%s", origin, resp.StatusCode, strings.TrimSpace(string(body)))
			} else {
				lastErr = fmt.Errorf("origin=%s %w", origin, derr)
			}
		}
		time.Sleep(3 * time.Second)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("cloakserve 无响应")
	}
	return nil, lastErr
}

// dialCloakCDP 用带 Origin 的 WS 传输构造 rod 的 CDP 客户端。
func dialCloakCDP(wsURL string) (*cdp.Client, error) {
	ws, err := dialCloakWS(wsURL)
	if err != nil {
		return nil, err
	}
	return cdp.New().Start(ws), nil
}
