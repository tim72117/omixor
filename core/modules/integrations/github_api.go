package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"omixor-core/egress"
	"strings"
	"sync"
	"time"

	"omixor-core/model"
	"omixor-core/service"
)

// GitHub API 呼叫層:憑證來自 TokenSource、只走 egress 的 client(SSRF 防護、大小上限、錯誤不帶機密)、
// 條件請求(ETagCache,key = 憑證指紋 + "|" + 路徑)、速率限制追蹤。不碰機密的輸出:錯誤一律是固定句子。

// errGHRateLimited 額度用完(或剛被 GitHub 限流):不再打 GitHub,等重置
var errGHRateLimited = service.Fail(429, "GitHub rate limit reached; showing cached data when available, retry later")

// ghStatusError 上游非 2xx 對外的錯誤:狀態碼換成對呼叫者有意義的(404 不存在;憑證被拒是上游的問題,回 502),文字用 egress 的固定句子
func ghStatusError(status int) error { return upstreamStatusError("GitHub", status) }

// ghErrMsg 錯誤的對外文字:只有公開錯誤(service.Error、egress 的 PublicError)照給,其他一律固定句子
func ghErrMsg(err error) string {
	var se *service.Error
	var he interface{ HTTPError() (int, map[string]any) }
	if errors.As(err, &se) || errors.As(err, &he) {
		return err.Error()
	}
	return "could not read from GitHub"
}

// ---- 速率限制追蹤(每個憑證指紋一筆;只在記憶體) ----

type ghRate struct {
	remaining, limit int
	reset            time.Time
	blockedUntil     time.Time // 被限流(429 / 403 限流)時,到這個時間之前不再打
}

type ghRateTracker struct {
	mu sync.Mutex
	m  map[string]ghRate
}

// note 記下一次回應的速率標頭
func (t *ghRateTracker) note(fp string, status int, h http.Header, now time.Time) {
	rl := egress.ParseRateLimit(status, h, now)
	if rl.Remaining < 0 && !rl.Limited {
		return
	}
	limit, _ := egress.HeaderInt(h, "X-RateLimit-Limit", "RateLimit-Limit")
	st := ghRate{remaining: rl.Remaining, limit: limit, reset: rl.Reset}
	if rl.Limited {
		wait := rl.Wait(now)
		if wait <= 0 {
			wait = time.Minute
		}
		st.blockedUntil = now.Add(wait)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string]ghRate{}
	}
	t.m[fp] = st
}

// blocked 還在限流等待期間
func (t *ghRateTracker) blocked(fp string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return now.Before(t.m[fp].blockedUntil)
}

// low 剩餘額度不到 10%(或被限流):該改用快取
func (t *ghRateTracker) low(fp string, now time.Time) bool {
	t.mu.Lock()
	st, ok := t.m[fp]
	t.mu.Unlock()
	if !ok {
		return false
	}
	if now.Before(st.blockedUntil) {
		return true
	}
	fresh := st.reset.IsZero() || now.Before(st.reset) // 重置時間過了就不再相信舊的剩餘額度
	return fresh && st.limit > 0 && st.remaining >= 0 && st.remaining*10 < st.limit
}

// info 目前已知的額度(沒看過回 nil)
func (t *ghRateTracker) info(fp string) *GHRateInfo {
	t.mu.Lock()
	st, ok := t.m[fp]
	t.mu.Unlock()
	if !ok {
		return nil
	}
	ri := &GHRateInfo{Remaining: st.remaining, Limit: st.limit}
	if !st.reset.IsZero() {
		ri.ResetAt = &model.Time{Time: st.reset.UTC()}
	}
	return ri
}

// ---- 單次請求 ----

// ghSession 一個組織的一份憑證:本次請求用的 token 與快取 key 的指紋
type ghSession struct {
	r      *githubReader
	secret string
	fp     string
}

// get GET 一個 GitHub API 路徑(含 query),回傳解開的 JSON。帶 If-None-Match,304 用快取內容(不扣額度)
func (s *ghSession) get(ctx context.Context, path string) (any, error) {
	now := s.r.deps.now()
	if s.r.rate.blocked(s.fp, now) {
		return nil, errGHRateLimited
	}
	req, err := s.newRequest(ctx, s.r.deps.API, path)
	if err != nil {
		return nil, err
	}
	resp, err := s.r.etags.Do(s.r.deps.API, req, s.fp+"|"+path)
	if err != nil {
		return nil, err
	}
	if err := s.checkStatus(resp); err != nil {
		return nil, err
	}
	var v any
	if json.Unmarshal(resp.Body, &v) != nil {
		return nil, service.Fail(502, "GitHub returned an unexpected response")
	}
	return v, nil
}

// getText 取原始文字(job log):走 Logs client(允許轉址到 log 主機),不進 ETag 快取
func (s *ghSession) getText(ctx context.Context, path string) (string, error) {
	if s.r.rate.blocked(s.fp, s.r.deps.now()) {
		return "", errGHRateLimited
	}
	req, err := s.newRequest(ctx, s.r.deps.Logs, path)
	if err != nil {
		return "", err
	}
	resp, err := egress.Fetch(s.r.deps.Logs, req)
	if err != nil {
		return "", err
	}
	if err := s.checkStatus(resp); err != nil {
		return "", err
	}
	return strings.ToValidUTF8(string(resp.Body), "�"), nil
}

func (s *ghSession) newRequest(ctx context.Context, d egress.Doer, path string) (*http.Request, error) {
	if d == nil {
		return nil, service.Fail(503, "GitHub access is not configured on this server")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubAPIBase+path, nil)
	if err != nil {
		return nil, service.Fail(400, "invalid GitHub request")
	}
	req.Header.Set("Authorization", "Bearer "+s.secret)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "omixor")
	return req, nil
}

// checkStatus 記下速率標頭;被限流回 errGHRateLimited,其他非 2xx 回固定句子的錯誤
func (s *ghSession) checkStatus(resp *egress.Response) error {
	now := s.r.deps.now()
	s.r.rate.note(s.fp, resp.Status, resp.Header, now)
	if egress.ParseRateLimit(resp.Status, resp.Header, now).Limited {
		return errGHRateLimited
	}
	if !resp.OK() {
		return ghStatusError(resp.Status)
	}
	return nil
}

// ---- 路徑 ----

// ghRepoPath /repos/owner/name(repo 已經過 ghRepoArg 驗證,這裡再逐段編碼當第二道防線)
func ghRepoPath(repo string) string {
	owner, name, _ := strings.Cut(repo, "/")
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name)
}
