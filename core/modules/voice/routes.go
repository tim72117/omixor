package voice

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

// REST 路由。都只收人的 omx_ token 或網頁登入(a.Authed;OAuth 與角色憑證進不來),權限在 svc 檢查。
// 沒有任何讀回憑證的路由:憑證(網站後台的管理員 token)走核心的 /api/orgs/{org}/integrations/credentials/voice(write-only)。
//
//	GET  …/integrations/voice/settings                {baseUrl, bucket, isProduction, saved, updatedAt?, updatedBy?}(組織成員)
//	POST …/integrations/voice/settings                {baseUrl?, bucket?, isProduction?} 沒給的欄位不動、空字串清掉(組織管理員;網址只收 https)
//	GET  …/integrations/voice/jobs?state=a,b          工作清單 [{id, kind, state, script, options, files:[{path, sha256, size, publish?}], audioCount, …}],新的在前(組織成員;檔案沒有內容)
//	GET  …/integrations/voice/jobs/{id}               詳情:files 帶 unified diff、audio 清單、log(組織成員)
//	POST …/integrations/voice/jobs                    {kind, script, options?} 送出工作(組織管理員;collect 與 options.all 可以不給 script)
//	POST …/integrations/voice/jobs/{id}/cancel        取消排隊中 / 執行中 / 待審核的工作(組織管理員)
//	POST …/integrations/voice/jobs/{id}/retry         失敗的工作放回排隊(組織管理員)
//	POST …/integrations/voice/jobs/{id}/discard       移除已結束(published、cancelled、failed)的工作(組織管理員)
//	POST …/integrations/voice/jobs/{id}/publish       {confirm: true} 發佈待審核的工作到網站(只有網頁登入的組織管理員;瀏覽器路徑另有限頻與稽核 web.publish)
//
// 代理路由(只收 omx_ 使用者 token、不開放給瀏覽器;協定見 agent.go):
//
//	POST …/integrations/voice/agent/next
//	POST …/integrations/voice/agent/jobs/{id}/report
const routeBase = "/api/orgs/{org}/integrations/voice/"

// readJSON 讀 body(空的不算錯);超過 max 413、不是 JSON 400(訊息不回顯內容)
func readJSON(r *http.Request, max int64, v any) error {
	if r.Body == nil {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	if err != nil {
		return service.Fail(400, "the request body could not be read")
	}
	if int64(len(b)) > max {
		return service.Fail(413, "the request body is larger than %d bytes", max)
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil
	}
	if json.Unmarshal(b, v) != nil {
		return service.Fail(400, "the request body is not valid JSON")
	}
	return nil
}

// statesParam ?state=queued,review(也可重複 ?state=a&state=b);空 = nil
func statesParam(r *http.Request) []string {
	var out []string
	for _, raw := range r.URL.Query()["state"] {
		for _, s := range strings.Split(raw, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func routes(mux *http.ServeMux, a module.API) {
	v := installSvc(a.Svc, a.DB)
	// post 註冊 POST 路由:讀 body(上限 max)、交給 fn;fn 的錯誤與結果用核心的方式回
	post := func(pattern string, max int64, fn func(r *http.Request, p *model.Principal, body []byte) (any, error)) {
		mux.HandleFunc("POST "+routeBase+pattern, a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
			var raw json.RawMessage
			if err := readJSON(r, max, &raw); err != nil {
				a.Reply(w, nil, err)
				return
			}
			out, err := fn(r, p, raw)
			a.Reply(w, out, err)
		}))
	}
	decode := func(raw []byte, in any) error {
		if len(raw) == 0 {
			return nil
		}
		if json.Unmarshal(raw, in) != nil {
			return service.Fail(400, "the request body has the wrong shape")
		}
		return nil
	}

	mux.HandleFunc("GET "+routeBase+"settings", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		s, err := v.docs.Get(p, r.PathValue("org"))
		a.Reply(w, s, err)
	}))
	post("settings", maxInputBytes, func(r *http.Request, p *model.Principal, body []byte) (any, error) {
		var in SettingsInput
		if err := decode(body, &in); err != nil {
			return nil, err
		}
		return v.docs.Save(p, r.PathValue("org"), in)
	})
	mux.HandleFunc("GET "+routeBase+"jobs", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		l, err := v.List(r.Context(), p, r.PathValue("org"), statesParam(r))
		a.Reply(w, l, err)
	}))
	mux.HandleFunc("GET "+routeBase+"jobs/{id}", a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		d, err := v.Detail(r.Context(), p, r.PathValue("org"), r.PathValue("id"))
		a.Reply(w, d, err)
	}))
	post("jobs", maxInputBytes, func(r *http.Request, p *model.Principal, body []byte) (any, error) {
		var in EnqueueInput
		if err := decode(body, &in); err != nil {
			return nil, err
		}
		return v.Enqueue(r.Context(), p, r.PathValue("org"), in)
	})
	post("jobs/{id}/cancel", maxInputBytes, func(r *http.Request, p *model.Principal, _ []byte) (any, error) {
		return v.Cancel(r.Context(), p, r.PathValue("org"), r.PathValue("id"))
	})
	post("jobs/{id}/retry", maxInputBytes, func(r *http.Request, p *model.Principal, _ []byte) (any, error) {
		return v.Retry(r.Context(), p, r.PathValue("org"), r.PathValue("id"))
	})
	post("jobs/{id}/discard", maxInputBytes, func(r *http.Request, p *model.Principal, _ []byte) (any, error) {
		return map[string]any{}, v.Discard(r.Context(), p, r.PathValue("org"), r.PathValue("id"))
	})
	post("jobs/{id}/publish", maxInputBytes, func(r *http.Request, p *model.Principal, body []byte) (any, error) {
		var in PublishInput
		if err := decode(body, &in); err != nil {
			return nil, err
		}
		return v.Publish(r.Context(), p, r.PathValue("org"), r.PathValue("id"), in)
	})

	post("agent/next", maxInputBytes, func(r *http.Request, p *model.Principal, body []byte) (any, error) {
		var in NextInput
		if err := decode(body, &in); err != nil {
			return nil, err
		}
		return v.Next(r.Context(), p, r.PathValue("org"), in)
	})
	post("agent/jobs/{id}/report", maxBodyBytes, func(r *http.Request, p *model.Principal, body []byte) (any, error) {
		var in ReportInput
		if err := decode(body, &in); err != nil {
			return nil, err
		}
		return v.Report(r.Context(), p, r.PathValue("org"), r.PathValue("id"), in)
	})
}
