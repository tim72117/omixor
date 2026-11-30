package facebook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"omixor-core/egress"
	"omixor-core/redact"
	"omixor-core/service"
)

// 對 Meta Graph API 的呼叫層。主機固定是 graph.facebook.com(不是使用者給的,所以沒有 SSRF 白名單的環境變數),
// Page access token 只放 Authorization: Bearer 標頭(不放網址 query:egress 的錯誤與 log 都不會帶到);
// 分頁的 paging.next 只跟同一台主機。錯誤一律是對外安全的句子(Graph 的說明會先拿掉權杖與控制字元)。

const (
	graphHost         = "graph.facebook.com"
	defaultGraphBase  = "https://" + graphHost
	defaultAPIVersion = "v24.0"
	platformName      = "Facebook"
	maxGraphBody      = 8 << 20
	upstreamLimit     = 30 * time.Second
)

// graphHooks 測試注入(export_test.go):換 Graph 的位址與對外的 client。零值 = 正式的 graph.facebook.com
type graphHooks struct {
	base string
	doer egress.Doer
}

var hooks atomic.Pointer[graphHooks]

// 對外連線的 client 只建一次(正式環境;測試用 hooks 的 doer)
var realDoer = sync.OnceValue(func() egress.Doer {
	c, err := egress.NewClient(egress.Options{MaxBody: maxGraphBody})
	if err != nil {
		return failDoer{err}
	}
	return c
})

type failDoer struct{ err error }

func (f failDoer) Do(*http.Request) (*http.Response, error) { return nil, f.err }

// graph 一個 Graph API 版本的客戶端
type graph struct {
	base    string
	version string
	doer    egress.Doer
	now     func() time.Time
	// secrets 同一份憑證裡的全部權杖:Graph 回的說明裡出現任何一個都要遮掉(不只是這次請求用的那個)
	secrets []string
}

// withSecrets 登記要從對外訊息遮掉的權杖
func (g graph) withSecrets(pages []credPage) graph {
	for _, p := range pages {
		g.secrets = append(g.secrets, p.Token)
	}
	return g
}

func newGraph(version string, now func() time.Time) graph {
	g := graph{base: defaultGraphBase, version: version, doer: realDoer(), now: now}
	if g.version == "" {
		g.version = defaultAPIVersion
	}
	if h := hooks.Load(); h != nil {
		if h.base != "" {
			g.base = strings.TrimRight(h.base, "/")
		}
		if h.doer != nil {
			g.doer = h.doer
		}
	}
	return g
}

// graphErr Graph 回的錯誤。Status 是 HTTP 狀態碼、Code 與 Subcode 是 Graph 的錯誤碼、Wait 是限流時建議等多久(0 = 沒說);
// 對外的狀態碼與句子由 Unwrap 的 *service.Error 決定
type graphErr struct {
	Status, Code, Subcode int
	Wait                  time.Duration
	limited               bool
	err                   error
}

func (e *graphErr) Error() string { return e.err.Error() }
func (e *graphErr) Unwrap() error { return e.err }

// tokenProblem 權杖過期、被撤銷或沒有權限(code 190、102,或 401)
func (e *graphErr) tokenProblem() bool { return e.Code == 190 || e.Code == 102 || e.Status == 401 }

// invalidMetric 指標不存在或已被 Meta 淘汰:(#100) The value must be a valid insights metric
func (e *graphErr) invalidMetric() bool {
	return e.Code == 100 && (e.Subcode == 0 || strings.Contains(strings.ToLower(e.err.Error()), "metric"))
}

// Graph 用 HTTP 400 加錯誤碼表示限流(不是 429):應用程式、使用者、專頁的呼叫量與其他節流
var rateLimitCodes = map[int]bool{4: true, 17: true, 32: true, 613: true, 80001: true, 80002: true, 80003: true, 80004: true, 80005: true, 80006: true, 80008: true, 80009: true, 80014: true}

// transportErr 沒拿到 Graph 的回應
type transportErr struct{ public, cause error }

func (e *transportErr) Error() string   { return e.public.Error() }
func (e *transportErr) Unwrap() []error { return []error{e.public, e.cause} }

var errFormat = service.Fail(502, "%s returned an unexpected response format", platformName)

// publicMessage Graph 的說明(給人看的,例如權限不足)清掉權杖、控制字元並限長;空的換成通用句
func publicMessage(raw string, secrets []string) string {
	for _, s := range secrets {
		if len(s) >= 8 {
			raw = strings.ReplaceAll(raw, s, "[redacted]")
		}
	}
	raw = redact.Secrets(raw)
	raw = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw)
	raw = strings.TrimSpace(redact.Cap(raw, 300))
	if raw == "" {
		return "Graph API error"
	}
	return raw
}

// newGraphErr 把 Graph 的錯誤轉成對外錯誤:限流 429、權杖問題與其他都是上游的問題(502,不要讓畫面以為使用者登出)、找不到 404
func newGraphErr(status, code, sub int, msg string, wait time.Duration, secrets []string) *graphErr {
	e := &graphErr{Status: status, Code: code, Subcode: sub, Wait: wait}
	e.limited = status == http.StatusTooManyRequests || rateLimitCodes[code]
	switch {
	case e.limited:
		e.err = service.Fail(429, "%s rate limit reached; retry later", platformName)
	case e.tokenProblem():
		e.err = service.Fail(502, "%s rejected the Page token (expired, revoked or missing permission, code %d); an organization admin must save the credential again", platformName, code)
	case status == http.StatusNotFound:
		e.err = service.Fail(404, "%s resource not found", platformName)
	default:
		text := publicMessage(msg, secrets)
		if code > 0 {
			e.err = service.Fail(502, "%s: %s (code %d)", platformName, text, code)
		} else {
			e.err = service.Fail(502, "%s: %s", platformName, text)
		}
	}
	return e
}

func asGraph(err error) (*graphErr, bool) {
	var ge *graphErr
	return ge, errors.As(err, &ge)
}

// request 一次 Graph 請求的內容
type request struct {
	method, path string
	query        url.Values
	body         []byte
	contentType  string
}

// do 送出請求並解成 JSON 物件。token 只放標頭;非 2xx 或帶 error 物件回 *graphErr
func (g graph) do(ctx context.Context, token string, rq request) (map[string]any, error) {
	u := g.base + "/" + g.version + rq.path
	if len(rq.query) > 0 {
		u += "?" + rq.query.Encode()
	}
	return g.send(ctx, token, rq.method, u, rq.body, rq.contentType)
}

func (g graph) send(ctx context.Context, token, method, rawURL string, body []byte, ctype string) (map[string]any, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rd)
	if err != nil {
		return nil, service.Fail(400, "invalid %s request", platformName)
	}
	if token != "" { // 換權杖的端點(login.go)用 App ID 與 secret,不帶權杖
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/json")
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	r, err := egress.Fetch(g.doer, req)
	if err != nil {
		// egress 的公開句子(不含權杖、query),對外一律 502;保留原錯誤的種類給發佈判斷有沒有送出去
		return nil, &transportErr{public: service.Fail(http.StatusBadGateway, "%s", err.Error()), cause: err}
	}
	var obj map[string]any
	_ = json.Unmarshal(r.Body, &obj)
	secrets := append([]string{token}, g.secrets...)
	if e, ok := obj["error"].(map[string]any); ok {
		rl := egress.ParseRateLimit(r.Status, r.Header, g.now())
		return nil, newGraphErr(r.Status, jInt(e["code"]), jInt(e["error_subcode"]), jStr(e["message"]), rl.Wait(g.now()), secrets)
	}
	if !r.OK() {
		rl := egress.ParseRateLimit(r.Status, r.Header, g.now())
		return nil, newGraphErr(r.Status, 0, 0, fmt.Sprintf("HTTP %d", r.Status), rl.Wait(g.now()), secrets)
	}
	if obj == nil {
		return nil, errFormat
	}
	return obj, nil
}

func (g graph) get(ctx context.Context, token, path string, q url.Values) (map[string]any, error) {
	return g.do(ctx, token, request{method: http.MethodGet, path: path, query: q})
}

// getAll 跟著 paging.next 讀完(最多 maxPages 頁;limit <= 0 = 不限);next 只接受和 Graph 同一個主機,而且不帶 access_token(權杖在標頭)
func (g graph) getAll(ctx context.Context, token, path string, q url.Values, maxPages, limit int) ([]map[string]any, error) {
	out := []map[string]any{}
	first := g.base + "/" + g.version + path + "?" + q.Encode()
	next := first
	for page := 0; next != "" && page < maxPages; page++ {
		obj, err := g.send(ctx, token, http.MethodGet, next, nil, "")
		if err != nil {
			return nil, err
		}
		out = append(out, jMaps(obj["data"])...)
		if limit > 0 && len(out) >= limit {
			return out[:limit], nil
		}
		next = g.sameHostNext(jStr(jMap(obj["paging"])["next"]))
	}
	return out, nil
}

func (g graph) sameHostNext(raw string) string {
	if raw == "" {
		return ""
	}
	nu, err := url.Parse(raw)
	bu, err2 := url.Parse(g.base)
	if err != nil || err2 != nil || !strings.EqualFold(nu.Host, bu.Host) {
		return ""
	}
	q := nu.Query()
	q.Del("access_token")
	nu.RawQuery = q.Encode()
	return nu.String()
}

// postForm application/x-www-form-urlencoded
func (g graph) postForm(ctx context.Context, token, path string, f url.Values) (map[string]any, error) {
	return g.do(ctx, token, request{method: http.MethodPost, path: path, body: []byte(f.Encode()), contentType: "application/x-www-form-urlencoded"})
}

// postPhoto 上傳圖片(multipart:欄位 + source 檔案;權杖在標頭,不在欄位)
func (g graph) postPhoto(ctx context.Context, token, path string, fields map[string]string, filename, mime string, data []byte) (map[string]any, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			return nil, err
		}
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="source"; filename=%q`, filename))
	h.Set("Content-Type", mime)
	part, err := mw.CreatePart(h)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	return g.do(ctx, token, request{method: http.MethodPost, path: path, body: buf.Bytes(), contentType: mw.FormDataContentType()})
}

func (g graph) delete(ctx context.Context, token, path string) (map[string]any, error) {
	return g.do(ctx, token, request{method: http.MethodDelete, path: path})
}
