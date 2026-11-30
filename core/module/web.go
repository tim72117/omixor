package module

import (
	"fmt"
	"strings"
)

// WebKind 模組網頁路由的性質(server 的網頁登入層依它決定限流與審計)
type WebKind int

const (
	// WebRead 只讀
	WebRead WebKind = iota + 1
	// WebWrite 一般寫入
	WebWrite
	// WebCredentialWrite 寫入憑證 / 機密(必須有 Throttle)
	WebCredentialWrite
	// WebPublish 對外發布(必須有 Throttle)
	WebPublish
)

// WebRoute 模組開放給網頁登入(瀏覽器 session)呼叫的一條路由
type WebRoute struct {
	// Pattern 例如 "GET /api/orgs/{org}/integrations";方法只能 GET 或 POST,路徑要在 /api/orgs/{org}/ 底下
	Pattern string
	Kind    WebKind
	// Throttle 限流群組名稱;WebCredentialWrite 與 WebPublish 必填
	Throttle string
}

// WebCaps 模組在網頁上的能力:要顯示的區段與各區段下的分頁
type WebCaps struct {
	Sections []string
	Tabs     map[string][]string
}

// WebSurface 模組的網頁介面宣告
type WebSurface struct {
	Routes []WebRoute
	Caps   WebCaps
}

const webPathPrefix = "/api/orgs/{org}/"

// 網頁層絕不能開放的字樣(大小寫不拘),擋住管理、認領、背景工作、token、配對類路由
var webForbidden = []string{"/api/admin", "claim", "worker", "token", "pair"}

// checkWeb 網頁路由宣告錯誤在啟動時就 panic
func checkWeb(m Module) {
	if m.Web == nil {
		return
	}
	seen := map[string]bool{}
	for _, mm := range modules {
		if mm.Web != nil {
			for _, r := range mm.Web.Routes {
				seen[r.Pattern] = true
			}
		}
	}
	for _, r := range m.Web.Routes {
		where := fmt.Sprintf("模組 %s 的網頁路由 %q", m.ID, r.Pattern)
		method, path, ok := strings.Cut(r.Pattern, " ")
		switch {
		case !ok || (method != "GET" && method != "POST"):
			panic(where + " 要以 GET 或 POST 開頭")
		case !strings.HasPrefix(path, webPathPrefix) || len(path) == len(webPathPrefix):
			panic(where + " 路徑要在 " + webPathPrefix + " 底下")
		case r.Kind < WebRead || r.Kind > WebPublish:
			panic(where + " Kind 不合法")
		case (r.Kind == WebCredentialWrite || r.Kind == WebPublish) && strings.TrimSpace(r.Throttle) == "":
			panic(where + " 寫入憑證或發布的路由必須宣告 Throttle")
		case seen[r.Pattern]:
			panic(where + " 重複")
		}
		low := strings.ToLower(r.Pattern)
		for _, bad := range webForbidden {
			if strings.Contains(low, bad) {
				panic(where + " 不可包含 " + bad)
			}
		}
		seen[r.Pattern] = true
	}
}

// WebRoutes 已註冊模組開放給網頁的路由(依模組 id、各模組宣告的順序)
func WebRoutes() []WebRoute {
	var out []WebRoute
	for _, m := range All() {
		if m.Web != nil {
			out = append(out, m.Web.Routes...)
		}
	}
	return out
}

// WebCapabilities 已註冊模組網頁能力的聯集(Go 的型別與函式不能同名,所以函式叫這個):區段依模組 id 與宣告順序去重;分頁依區段合併(同樣去重、保留首次出現的順序)
func WebCapabilities() WebCaps {
	out := WebCaps{Tabs: map[string][]string{}}
	for _, m := range All() {
		if m.Web == nil {
			continue
		}
		out.Sections = appendNew(out.Sections, m.Web.Caps.Sections...)
		for sec, tabs := range m.Web.Caps.Tabs {
			out.Tabs[sec] = appendNew(out.Tabs[sec], tabs...)
		}
	}
	return out
}

// appendNew 把 add 裡還沒出現的項目依序加到 dst
func appendNew(dst []string, add ...string) []string {
	have := map[string]bool{}
	for _, s := range dst {
		have[s] = true
	}
	for _, s := range add {
		if !have[s] {
			have[s] = true
			dst = append(dst, s)
		}
	}
	return dst
}
