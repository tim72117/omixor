package connectflow

import (
	"crypto/sha256"
	"net/http"
	"net/url"
	"strings"
	"time"

	"omixor-core/cookie"
	"omixor-core/rnd"
)

// 回呼的結果(固定代碼,放進導回畫面的網址;畫面只認這幾個)
const (
	ResultOK      = "ok"
	ResultDenied  = "denied"
	ResultExpired = "expired"
)

// Flow 一種平台的授權流程。T 是呼叫端要記到完成時的資料(不可放進瀏覽器的東西:版本、PKCE verifier、回呼網址…)。
// 設定欄位建立後不改;交易表零值可用
type Flow[T any] struct {
	// Label 平台名稱(英文,放進錯誤訊息)
	Label string
	// Cookie 綁定 cookie 的名稱(https 時加 __Host- 前綴)
	Cookie string
	// CallbackPath 回呼路徑(固定;不在 /api/orgs/ 底下,因為平台只認完全相同的網址)
	CallbackPath string
	// ReturnURL 回呼之後導回的畫面;結果代碼接在後面
	ReturnURL string

	pending pendingTxs[T]
}

// RedirectURI 要登記在平台的回呼網址;沒設對外網址是空字串
func (f *Flow[T]) RedirectURI() string {
	if base := Base(); base != "" {
		return base + f.CallbackPath
	}
	return ""
}

// Start 開一筆交易(同一個組織 + 使用者的舊交易作廢),回傳要放進授權網址的 state 與放進綁定 cookie 的值
func (f *Flow[T]) Start(now time.Time, org, user string, data T) (state, binding string, err error) {
	state, err = rnd.URLSafe(32)
	if err != nil {
		return "", "", err
	}
	binding, err = rnd.URLSafe(32)
	if err != nil {
		return "", "", err
	}
	err = f.pending.put(now, pendingTx[T]{org: org, user: user, stateHash: sha256.Sum256([]byte(state)), bindHash: sha256.Sum256([]byte(binding)),
		expires: now.Add(TTL), data: data}, f.Label)
	if err != nil {
		return "", "", err
	}
	return state, binding, nil
}

// Receive 處理回呼的參數;denied = 平台回了 error
func (f *Flow[T]) Receive(now time.Time, state, binding, code string, denied bool) string {
	if denied {
		code = ""
	} else if code == "" || len(code) > maxCodeSize {
		return ResultExpired
	}
	switch {
	case state == "" || binding == "" || !f.pending.receive(now, state, binding, code):
		return ResultExpired
	case denied:
		return ResultDenied
	}
	return ResultOK
}

// Ready 這個人、這個瀏覽器有沒有等著完成的授權
func (f *Flow[T]) Ready(now time.Time, org, user, binding string) bool {
	return f.pending.ready(now, org, user, binding)
}

// Take 取走收到授權碼的交易(只能一次)
func (f *Flow[T]) Take(now time.Time, org, user, binding string) (code string, data T, ok bool) {
	p, ok := f.pending.take(now, org, user, binding)
	return p.code, p.data, ok
}

func secureCookies() bool { return strings.HasPrefix(Base(), "https://") }

// SetCookie Lax:平台導回來是跨站的頂層 GET。value 空字串 = 清掉
func (f *Flow[T]) SetCookie(w http.ResponseWriter, value string) {
	maxAge := int(TTL.Seconds())
	if value == "" {
		maxAge = -1
	}
	https := secureCookies()
	http.SetCookie(w, cookie.New(f.Cookie, value, "/api", maxAge, cookie.Opts{SameSite: http.SameSiteLaxMode, Secure: https, HostPrefix: https}))
}

// Binding 請求帶的綁定 cookie(沒有是空字串)
func (f *Flow[T]) Binding(r *http.Request) string {
	name := f.Cookie
	if secureCookies() {
		name = "__Host-" + name
	}
	if c, err := r.Cookie(name); err == nil {
		return c.Value
	}
	return ""
}

// Callback 回呼的處理函式(不用登入):記下授權碼後一律轉回畫面,網址只帶固定代碼。now 是呼叫端的時鐘
func (f *Flow[T]) Callback(now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		q := r.URL.Query()
		result := f.Receive(now(), q.Get("state"), f.Binding(r), q.Get("code"), q.Get("error") != "")
		http.Redirect(w, r, f.ReturnURL+url.QueryEscape(result), http.StatusSeeOther)
	}
}
