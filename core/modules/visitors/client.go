package visitors

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"omixor-core/egress"
	"omixor-core/service"
)

// 對網站後台 API 的呼叫層:GET <網址>/api/admin/overview?range=…,管理員 token 放 Authorization(Bearer),只送到設定的那台主機
// (網址是組織設定的 https 網址;轉址由 egress 守門:換主機一律拒絕、換主機會拿掉憑證標頭)。
// 錯誤一律是對外安全的(不含 token、query、上游回應內容)。

const platformName = "The website admin API"

// 對外連線的 client 依維運設定建,同一份設定只建一次(讀取器與憑證驗證共用)
var doers struct {
	sync.Mutex
	cfg *Config
	d   egress.Doer
}

func sharedDoer() egress.Doer {
	doers.Lock()
	defer doers.Unlock()
	if cur := current.Load(); doers.d == nil || doers.cfg != cur {
		doers.cfg, doers.d = cur, loadConfig().client()
	}
	return doers.d
}

// statusErr 上游回非 2xx(含限流)。Status 是上游的狀態碼,Wait 是限流時建議等多久(0 = 不知道);對外的狀態碼與句子由 Unwrap 的 *service.Error 決定
type statusErr struct {
	Status int
	Wait   time.Duration
	err    error
}

func (e *statusErr) Error() string { return e.err.Error() }
func (e *statusErr) Unwrap() error { return e.err }

func (e *statusErr) rateLimited() bool { return e.Status == http.StatusTooManyRequests }

// newStatusErr 上游狀態碼 → 對外錯誤:404 與 429 照轉;其他(含 401/403 憑證被拒)是上游的問題,回 502,不要讓畫面以為使用者登出
func newStatusErr(status int, wait time.Duration) error {
	code := http.StatusBadGateway
	if status == http.StatusNotFound || status == http.StatusTooManyRequests {
		code = status
	}
	return &statusErr{Status: status, Wait: wait, err: service.Fail(code, "%s", egress.StatusError(platformName, status).Error())}
}

var errFormat = service.Fail(502, "%s returned an unexpected response format", platformName)

// fetchOverview 讀一個範圍的統計並寬鬆解碼。base 是已正規化的網址;rng 是 siteRanges 其中之一
func fetchOverview(ctx context.Context, d egress.Doer, now func() time.Time, base, token, rng string) (SiteOverview, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+overviewPath(rng), nil)
	if err != nil {
		return SiteOverview{}, service.Fail(400, "invalid website URL")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	r, err := egress.Fetch(d, req)
	if err != nil {
		return SiteOverview{}, service.Fail(http.StatusBadGateway, "%s", err.Error()) // egress 的公開句子(不含 token、query),對外一律 502
	}
	if rl := egress.ParseRateLimit(r.Status, r.Header, now()); rl.Limited {
		return SiteOverview{}, newStatusErr(http.StatusTooManyRequests, rl.Wait(now()))
	}
	if !r.OK() {
		return SiteOverview{}, newStatusErr(r.Status, 0)
	}
	var obj any
	if json.Unmarshal(r.Body, &obj) != nil {
		return SiteOverview{}, errFormat
	}
	o, err := DecodeSiteOverview(obj)
	if errors.Is(err, errOverviewFormat) {
		return SiteOverview{}, errFormat
	}
	return o, err
}

func asStatus(err error) (*statusErr, bool) {
	var se *statusErr
	return se, errors.As(err, &se)
}
