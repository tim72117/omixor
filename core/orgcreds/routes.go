package orgcreds

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

// 整個請求 body 的上限
const maxCredBody = 32 << 10

// Routes 組織憑證的 REST 路由(write-only:token 只能寫入,沒有任何路由讀得回來);由 core/api 掛上,不屬於任何模組。
// 只收 omx_ 使用者 token(Authed):角色憑證不行;瀏覽器 cookie session 預設不行,由宿主(server 的 webRoutes)另外開放給畫面的組織管理員(並限每人頻率)。
//
//	GET  /api/orgs/{org}/integrations/credentials                 [{kind, method, configured, account, hint, scopes, checkedAt, checkError, updatedAt}](成員;沒有 token)
//	POST /api/orgs/{org}/integrations/credentials/{kind}          {method?, token | serviceAccountJson} 驗證後加密存起來(組織管理員)→ 狀態
//	                                                              沒設 OMIXOR_SECRET_KEY 503、驗證不過 400(不存)、body 超過 32 KiB 413
//	POST /api/orgs/{org}/integrations/credentials/{kind}/delete   刪除(組織管理員)
//	POST /api/orgs/{org}/integrations/credentials/{kind}/test     重新驗證並更新 checkedAt、checkError(組織管理員)
//
// kind 是有登記的種類(RegisterKind);沒登記的 400。路徑固定是 /integrations/credentials(server 的瀏覽器白名單用同一組路徑)
func Routes(mux *http.ServeMux, a module.API) {
	svc := New(a.Svc)
	base := "/api/orgs/{org}/integrations/credentials"
	mux.HandleFunc("GET "+base, a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		l, err := svc.ListCredentials(p, r.PathValue("org"))
		a.Reply(w, l, err)
	}))
	mux.HandleFunc("POST "+base+"/{kind}", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		in, err := readCredentialBody(w, r)
		if err != nil {
			a.Reply(w, nil, err)
			return
		}
		v, err := svc.SetCredential(r.Context(), p, r.PathValue("org"), r.PathValue("kind"), in)
		a.Reply(w, v, err)
	}))
	mux.HandleFunc("POST "+base+"/{kind}/delete", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		v, err := svc.DeleteCredential(p, r.PathValue("org"), r.PathValue("kind"))
		a.Reply(w, v, err)
	}))
	mux.HandleFunc("POST "+base+"/{kind}/test", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		v, err := svc.TestCredential(r.Context(), p, r.PathValue("org"), r.PathValue("kind"))
		a.Reply(w, v, err)
	}))
}

// readCredentialBody 讀 JSON body:有上限(超過 413),格式不對只回固定句子(不回顯 body 的任何內容,解析器的訊息也不用)
func readCredentialBody(w http.ResponseWriter, r *http.Request) (CredentialInput, error) {
	var in CredentialInput
	if r.ContentLength > maxCredBody {
		return in, errBodyTooLarge
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCredBody))
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		return in, errBodyTooLarge
	case err != nil:
		return in, service.Fail(400, "cannot read the request body")
	case strings.TrimSpace(string(b)) == "":
		return in, service.Fail(400, "request body is required")
	}
	if json.Unmarshal(b, &in) != nil {
		return in, service.Fail(400, "request body must be a JSON object with method and token (or serviceAccountJson)")
	}
	return in, nil
}

var errBodyTooLarge = service.Fail(413, "request body is too large")
