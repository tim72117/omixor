package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"omixor-core/egress"
	"regexp"
	"strconv"
	"strings"
	"time"

	"omixor-core/service"
)

// GitLab v4 API 的呼叫層:token 只送連線網址那一台主機(API 一律用相對路徑,分頁的下一頁網址同主機才跟,轉址由 egress 守門);
// 錯誤一律是對外安全的(不含 token、query、上游回應內容)。

// glSession 一次讀取用的連線資訊(已通過權限與設定檢查)
type glSession struct {
	client *http.Client
	base   *url.URL
	root   string // base 去掉結尾 / 的字串
	token  string
	now    func() time.Time
}

// glStatusErr 上游回非 2xx(或限流)。Status 是上游的狀態碼,Wait 是限流時建議等多久(0 = 不知道)。
// 對外的狀態碼與句子由 Unwrap 的 *service.Error 決定
type glStatusErr struct {
	Status int
	Wait   time.Duration
	err    error
}

func (e *glStatusErr) Error() string { return e.err.Error() }
func (e *glStatusErr) Unwrap() error { return e.err }

// newGLStatusErr 上游狀態碼 → 對外錯誤:401/403(憑證有問題)與其他上游錯誤回 502(不要讓畫面以為使用者登出),404 與 429 照轉
func newGLStatusErr(status int, wait time.Duration) error {
	return &glStatusErr{Status: status, Wait: wait, err: upstreamStatusError("GitLab", status)}
}

func glStatusOf(err error) (*glStatusErr, bool) {
	var se *glStatusErr
	ok := errors.As(err, &se)
	return se, ok
}

// glProjectPath API 路徑:/api/v4/projects/<id 或 URL 編碼的路徑>
func glProjectPath(key string) string { return "/api/v4/projects/" + url.PathEscape(key) }

// do GET 一個相對路徑(/api/v4/…);2xx 以外回 glStatusErr
func (s *glSession) do(ctx context.Context, path string) (*egress.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.root+path, nil)
	if err != nil {
		return nil, service.Fail(400, "invalid GitLab request path")
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Accept", "application/json")
	r, err := egress.Fetch(s.client, req)
	if err != nil {
		return nil, err
	}
	if rl := egress.ParseRateLimit(r.Status, r.Header, s.now()); rl.Limited {
		return nil, newGLStatusErr(http.StatusTooManyRequests, rl.Wait(s.now()))
	}
	if !r.OK() {
		return nil, newGLStatusErr(r.Status, 0)
	}
	return r, nil
}

var errGLFormat = service.Fail(502, "GitLab returned an unexpected response format")

// glGet GET 並把 JSON 解進 out
func glGet[T any](ctx context.Context, s *glSession, path string) (T, error) {
	var out T
	r, err := s.do(ctx, path)
	if err != nil {
		return out, err
	}
	if json.Unmarshal(r.Body, &out) != nil {
		return out, errGLFormat
	}
	return out, nil
}

// glGetAll 讀全部分頁(X-Next-Page;沒有時看 Link rel="next",要同一台主機才跟),最多 maxPages 頁
func glGetAll[T any](ctx context.Context, s *glSession, path string, maxPages int) ([]T, error) {
	if !strings.Contains(path, "per_page=") {
		path = glSetQuery(path, "per_page", "100")
	}
	out := []T{}
	for next, page := path, 0; next != "" && page < maxPages; page++ {
		r, err := s.do(ctx, next)
		if err != nil {
			return nil, err
		}
		var items []T
		if json.Unmarshal(r.Body, &items) != nil {
			return nil, errGLFormat
		}
		out = append(out, items...)
		next = s.nextPage(path, r.Header)
	}
	return out, nil
}

// nextPage 下一頁的相對路徑;沒有(或下一頁網址指到別的主機)回 ""
func (s *glSession) nextPage(path string, h http.Header) string {
	if np := strings.TrimSpace(h.Get("X-Next-Page")); np != "" {
		if _, err := strconv.Atoi(np); err == nil {
			return glSetQuery(path, "page", np)
		}
		return ""
	}
	link := glLinkNext(h.Get("Link"))
	if link == "" {
		return ""
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != s.base.Scheme || !egress.SameHost(u, s.base) {
		return ""
	}
	// 只取路徑與參數,接在連線網址後面(token 不會跟著換主機)
	p := u.EscapedPath()
	if bp := strings.TrimSuffix(s.base.EscapedPath(), "/"); bp != "" {
		p = strings.TrimPrefix(p, bp)
	}
	return p + "?" + u.RawQuery
}

// glSetQuery 設定 query 參數(同名的取代)
func glSetQuery(path, k, v string) string {
	p, q, _ := strings.Cut(path, "?")
	parts := []string{}
	for _, kv := range strings.Split(q, "&") {
		if kv != "" && !strings.HasPrefix(kv, k+"=") {
			parts = append(parts, kv)
		}
	}
	parts = append(parts, k+"="+v)
	return p + "?" + strings.Join(parts, "&")
}

var glLinkRe = regexp.MustCompile(`<([^>]+)>\s*;\s*rel="?next"?`)

func glLinkNext(h string) string {
	if m := glLinkRe.FindStringSubmatch(h); m != nil {
		return m[1]
	}
	return ""
}

// glText GET 純文字(job 紀錄)
func glText(ctx context.Context, s *glSession, path string) (string, error) {
	r, err := s.do(ctx, path)
	if err != nil {
		return "", err
	}
	return strings.ToValidUTF8(string(r.Body), "�"), nil
}
