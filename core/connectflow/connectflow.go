// Package connectflow 是「網頁登入的組織管理員用瀏覽器授權第三方」的共用零件(facebook 的 Meta 登入、integrations 的 GitHub / GitLab / Google 登入):
//
//	connectflow.go  對外網址(OMIXOR_PUBLIC_URL)、網頁登入的組織管理員門檻
//	flow.go        一次授權流程:一次性 state、瀏覽器綁定 cookie、回呼
//	pending.go     進行中的交易(只在記憶體)
//
// 流程(三步都不把任何權杖、client secret、授權碼回給瀏覽器):
//
//	Start    網頁登入的組織管理員 → 一次性 state + 瀏覽器綁定 cookie(10 分鐘),呼叫端回傳平台的授權頁網址
//	Receive  平台導回來的回呼(沒有登入身分:session cookie 是 SameSite=Strict)。只在 state 與綁定 cookie 都對上時記下授權碼,不做任何寫入
//	Take     網頁登入的組織管理員按「完成連線」(有 session、CSRF、權限檢查)→ 呼叫端換權杖並存憑證
//
// 回呼網址固定是 <OMIXOR_PUBLIC_URL><CallbackPath>,不收任何呼叫端給的回呼網址。
package connectflow

import (
	"strings"
	"sync/atomic"

	"omixor-core/config"
	"omixor-core/model"
	"omixor-core/service"
)

// publicURL 伺服器的對外網址(Configure 時設定;空字串 = 不能用瀏覽器授權)
var publicURL atomic.Value

// Configure 讀 OMIXOR_PUBLIC_URL;沒設或不適合當 OAuth 網址就停用瀏覽器授權(不讓伺服器啟動失敗)。
// 用到的模組在自己的 Configure 呼叫(重複呼叫沒有影響)
func Configure(cfg *config.Config) error {
	u := ""
	if config.PublicURLProblem(cfg) == "" {
		u = strings.TrimRight(cfg.Str(config.PublicURL), "/")
	}
	publicURL.Store(u)
	return nil
}

// Base 對外網址(沒有結尾 /);空字串 = 沒設
func Base() string {
	u, _ := publicURL.Load().(string)
	return u
}

// UsePublicURL 測試用:設定對外網址(空字串 = 沒設),測試結束還原
func UsePublicURL(t interface{ Cleanup(func()) }, u string) {
	prev := Base()
	publicURL.Store(u)
	t.Cleanup(func() { publicURL.Store(prev) })
}

// RequireAdmin 只有網頁登入的組織管理員(omx_ token、OAuth、唯讀、角色一律 403)。what 是功能名稱(英文,放進錯誤訊息)
func RequireAdmin(svc *service.Service, p *model.Principal, org, what string) error {
	if !p.Browser {
		return service.Fail(403, "%s is only available to an organization admin in the signed-in web UI", what)
	}
	return svc.RequireWebPublisher(p, org)
}
