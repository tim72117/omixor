package office

import (
	"errors"
	"net/http"
	"time"

	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

// API 路由(都在 /api/orgs/{org}/office/ 底下,組織取自路徑;每一條都要 omx token 或網頁登入,而且是這個組織的成員):
//
//	GET  state            角色最後狀態、檢視器、命令狀態、地點(成員)
//	POST command          下命令:{"text":"engineer go meeting"} 或 {"action","agents","target"},可帶 "wait" 秒數(成員;只收 omx token,網頁沒有開放)
//	GET  events           SSE(給檢視器):hello、snapshot、command、role、ping(成員;網頁開放)
//	POST report           檢視器回報(成員;只採用主檢視器的;網頁開放)
//	GET  files/{path...}  檢視器(files/viewer/)與它載入的 glb、json,從磁碟讀(成員;網頁開放)
//
// 檢視器是瀏覽器裡的一個靜態頁面,用網頁登入的 cookie 呼叫 state、events、report(web.go 宣告),所以不需要另外的「本機使用者」:
// 組織的隔離、成員檢查與寫入的 CSRF 規則和其他路由一樣,由核心判斷。
// 命令只有 omx token(CLI、MCP 工具 office_move)能下:網頁畫面不下命令(檢視器自己的命令列只動它自己的畫面)。

const base = "/api/orgs/{org}/office"

// 寫給 SSE 每次寫出的期限:網路半斷時 Write 不會永遠卡住(測試可以縮短)
var writeTimeout = 10 * time.Second

// membershipRecheck SSE 連線多久重新確認一次呼叫者還是組織成員(被移出組織就斷線)
var membershipRecheck = time.Minute

const (
	maxCommandBody = 64 << 10
	maxReportBody  = 256 << 10
	maxWaitSeconds = 120
)

func routes(mux *http.ServeMux, a module.API) { mountRoutes(mux, a, registryOf(a.Svc)) }

// hubHandler 路由外殼:確認呼叫者是路徑上這個組織的成員,再交給 f(拿這個組織的 Hub)
func hubHandler(a module.API, reg *registry, f func(w http.ResponseWriter, r *http.Request, p *model.Principal, org string, hub *Hub)) http.HandlerFunc {
	return a.Authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		org := r.PathValue("org")
		if err := a.Svc.RequireViewer(p, org); err != nil {
			a.Reply(w, nil, err)
			return
		}
		f(w, r, p, org, reg.hub(org))
	})
}

// writable 寫入(命令、回報)不收唯讀的身分
func writable(p *model.Principal) error {
	if p.ReadOnly {
		return service.Fail(403, "This credential is read-only.")
	}
	return nil
}

func mountRoutes(mux *http.ServeMux, a module.API, reg *registry) {
	mux.HandleFunc("GET "+base+"/state", hubHandler(a, reg, func(w http.ResponseWriter, r *http.Request, p *model.Principal, org string, hub *Hub) {
		a.Reply(w, hub.Snapshot(0), nil)
	}))

	mux.HandleFunc("POST "+base+"/command", hubHandler(a, reg, func(w http.ResponseWriter, r *http.Request, p *model.Principal, org string, hub *Hub) {
		if err := writable(p); err != nil {
			a.Reply(w, nil, err)
			return
		}
		args := map[string]any{}
		r.Body = http.MaxBytesReader(w, r.Body, maxCommandBody)
		if err := a.Read(r, &args); err != nil {
			a.Bad(w, err)
			return
		}
		wait, err := waitArg(args)
		if err != nil {
			a.Reply(w, nil, err)
			return
		}
		out, err := hub.Move(r.Context(), args, wait)
		a.Reply(w, out, httpError(err))
	}))

	mux.HandleFunc("POST "+base+"/report", hubHandler(a, reg, func(w http.ResponseWriter, r *http.Request, p *model.Principal, org string, hub *Hub) {
		if err := writable(p); err != nil {
			a.Reply(w, nil, err)
			return
		}
		var rep Report
		r.Body = http.MaxBytesReader(w, r.Body, maxReportBody)
		if err := a.Read(r, &rep); err != nil {
			a.Bad(w, err)
			return
		}
		out, err := hub.Report(rep)
		a.Reply(w, out, httpError(err))
	}))

	mux.HandleFunc("GET "+base+"/events", hubHandler(a, reg, func(w http.ResponseWriter, r *http.Request, p *model.Principal, org string, hub *Hub) {
		serveEvents(w, r, hub, func() error { return a.Svc.RequireViewer(p, org) }, a)
	}))

	mux.HandleFunc("GET "+base+"/files/{path...}", hubHandler(a, reg, func(w http.ResponseWriter, r *http.Request, p *model.Principal, org string, hub *Hub) {
		name := r.PathValue("path")
		if name == "" || name == "viewer" { // 沒給檔案:導去檢視器(相對路徑要靠結尾的 / 才對)
			http.Redirect(w, r, "/api/orgs/"+org+"/office/files/viewer/", http.StatusFound)
			return
		}
		rel, ct, ok := staticPath(name)
		if !ok {
			http.NotFound(w, r)
			return
		}
		serveStatic(w, r, hub.src, rel, ct)
	}))
}

// waitArg 命令的 wait 參數(秒數,0–120;從 args 拿掉)
func waitArg(args map[string]any) (time.Duration, error) {
	v, ok := args["wait"]
	if !ok {
		return 0, nil
	}
	delete(args, "wait")
	f, isNum := v.(float64)
	if !isNum || f < 0 || f > maxWaitSeconds {
		return 0, service.Fail(400, "wait must be a number of seconds from 0 to %d", maxWaitSeconds)
	}
	return time.Duration(f * float64(time.Second)), nil
}

// httpError Hub 的錯誤 → 帶狀態碼的錯誤:不合法的參數 400、檢視器太多或找不到 office3d 資料夾 503;其他原樣交給 Reply(只回通用訊息)
func httpError(err error) error {
	var ve ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return service.Fail(400, "%s", ve.Msg)
	case isUnavailable(err):
		return service.Fail(503, "%s", err.Error())
	}
	return err
}

// isUnavailable 辦公室資料不可用(沒有 office3d、places.json 壞了、檢視器到上限)
func isUnavailable(err error) bool {
	var ce catalogError
	return errors.Is(err, ErrTooManyViewers) || errors.As(err, &ce)
}

// ---------------------------------------------------------------------- SSE

// serveEvents 檢視器的 SSE:hello、snapshot 之後是 command、role 事件與定期的 ping。
// 連線結束(用戶端斷線、寫出失敗、緩衝塞滿被踢、被移出組織)一律 Unsubscribe;每次寫出前設寫入期限
func serveEvents(w http.ResponseWriter, r *http.Request, hub *Hub, stillMember func() error, a module.API) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	v, err := hub.Subscribe()
	if err != nil {
		w.Header().Set("Retry-After", "10")
		a.Reply(w, nil, httpError(err))
		return
	}
	defer hub.Unsubscribe(v)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	send := func(b []byte) error {
		_ = rc.SetWriteDeadline(time.Now().Add(writeTimeout)) // 不支援就降級成沒有期限
		if _, err := w.Write(b); err != nil {
			return err
		}
		if err := rc.Flush(); err != nil {
			if !errors.Is(err, http.ErrNotSupported) {
				return err
			}
			fl.Flush()
		}
		return nil
	}
	w.WriteHeader(http.StatusOK)
	if err := send([]byte("retry: 3000\n\n")); err != nil {
		return
	}
	ping := time.NewTicker(hub.Heartbeat())
	defer ping.Stop()
	recheck := time.NewTicker(membershipRecheck)
	defer recheck.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-v.Gone:
			return
		case m := <-v.C:
			if err := send(FormatSSE(m)); err != nil {
				return
			}
			if m.CmdID != "" {
				hub.Delivered(v, m.CmdID)
			}
		case <-ping.C:
			if err := send([]byte("event: ping\ndata: {}\n\n")); err != nil {
				return
			}
		case <-recheck.C:
			if stillMember() != nil {
				return
			}
		}
	}
}
