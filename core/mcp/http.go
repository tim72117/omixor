package mcp

import (
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"omixor-core/config"
)

// 傳輸和 Swift 版的 MCPServer 一樣:Streamable HTTP 的最小實作。
//   - POST /mcp 收 JSON-RPC、回 application/json;只有通知時回 202
//   - 不開 SSE(GET、DELETE 回 405,Allow: POST),不用 session
//   - 每個請求處理完就關閉連線(Connection: close)
//   - 帶 Origin 的請求只接受本機來源(防 DNS rebinding)
//   - body 最大 4 MB;不接受 chunked(411)

// MaxBody 一則請求內容的上限
const MaxBody = 4 << 20

// HTTPHandler 回傳處理 MCP 的 http.Handler;handle 處理一個請求的 body(回傳 nil 表示只有通知)
func HTTPHandler(handle func(body []byte) []byte) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		if origin := r.Header.Get("Origin"); origin != "" && !IsLocalOrigin(origin) {
			text(w, 403, "Forbidden origin")
			return
		}
		if r.URL.Path != "/mcp" {
			text(w, 404, "Not found. MCP endpoint is /mcp")
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.Header().Set("Content-Length", "0")
			w.WriteHeader(405)
			return
		}
		for _, te := range r.TransferEncoding {
			if strings.EqualFold(te, "chunked") {
				text(w, 411, "Chunked bodies are not supported; send Content-Length")
				return
			}
		}
		if r.ContentLength > MaxBody {
			text(w, 413, "Body too large")
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, MaxBody+1))
		if err != nil || len(body) > MaxBody {
			text(w, 413, "Body too large")
			return
		}
		// MCP 2026-07-28(只有 _meta 帶 protocolVersion 的請求):先驗版本、clientCapabilities 與路由標頭;舊版請求不受影響
		status, rej, modern := modernPreflight(r, body)
		if rej != nil {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", strconv.Itoa(len(rej)))
			w.WriteHeader(status)
			_, _ = w.Write(rej)
			return
		}
		out := handle(body)
		if modern && out != nil {
			status = modernStatus(out)
		} else {
			status = 200
		}
		if out == nil {
			w.Header().Set("Content-Length", "0")
			w.WriteHeader(202)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(out)))
		w.WriteHeader(status)
		_, _ = w.Write(out)
	})
}

func text(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(msg)))
	w.WriteHeader(status)
	_, _ = io.WriteString(w, msg)
}

// IsLocalOrigin Origin 標頭的主機是不是本機(GENERAL 規則,見 config/loopback.go:localhost、*.localhost、127.0.0.0/8、::1)
func IsLocalOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return config.IsLoopbackGeneral(u.Hostname())
}
