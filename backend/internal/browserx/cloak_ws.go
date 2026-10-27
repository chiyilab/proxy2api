package browserx

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-rod/rod/lib/cdp"
	"github.com/gorilla/websocket"
)

// cloakWS 是 rod 的 WebSocketable 实现：在握手时带上 Origin，
// 因为 cloakserve 有 WS Origin 校验，rod 自带的 dialer 不带 Origin 会 400。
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

// dialCloakWS 连 cloakserve 的浏览器 ws 地址，尝试多种 Origin 直到握手上。
func dialCloakWS(wsURL string) (*cloakWS, error) {
	u, err := url.Parse(wsURL)
	if err != nil {
		return nil, err
	}
	origins := []string{
		"http://" + u.Host,
		"http://localhost:9222",
		"http://127.0.0.1:9222",
		"devtools://devtools",
	}
	var lastErr error
	for _, origin := range origins {
		d := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
		h := http.Header{}
		h.Set("Origin", origin)
		h.Set("User-Agent", "Mozilla/5.0")
		conn, _, derr := d.Dial(wsURL, h)
		if derr == nil {
			return &cloakWS{conn: conn}, nil
		}
		lastErr = derr
		if !strings.Contains(derr.Error(), "400") && !strings.Contains(derr.Error(), "403") {
			break
		}
	}
	if lastErr == nil {
		lastErr = errors.New("unknown handshake error")
	}
	return nil, lastErr
}

// NewCloakClient 返回一个已连接外部反检测浏览器的 rod client（带 Origin 握手）。
func dialCloakCDP(wsURL string) (*cdp.Client, error) {
	ws, err := dialCloakWS(wsURL)
	if err != nil {
		return nil, err
	}
	return cdp.New().Start(ws), nil
}
