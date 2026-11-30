package integrations

import (
	"net/http"
	"strconv"

	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/service"
)

// 路由的共用零件(外殼與查詢參數);getOrg、withBody 在 module.go

// readHandler 唯讀查詢的外殼:組織取自路徑,其餘參數由 f 從 request 讀
func readHandler(a module.API, f func(r *http.Request, p *model.Principal, org string) (any, error)) module.Handler {
	return func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		v, err := f(r, p, r.PathValue("org"))
		a.Reply(w, v, err)
	}
}

// optInt 數字參數:空字串 = 0(由 service 套預設或回「必填」);不是整數 400
func optInt(s, name string) (int, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, service.Fail(400, "%s must be an integer", name)
	}
	return n, nil
}

// queryInt 查詢參數 name 的整數(寫法同 optInt)
func queryInt(r *http.Request, name string) (int, error) {
	return optInt(r.URL.Query().Get(name), name)
}

// refreshParam ?refresh=:true、1 等(strconv.ParseBool 認得的)要重新讀,其餘當作 false
func refreshParam(r *http.Request) bool {
	v, _ := strconv.ParseBool(r.URL.Query().Get("refresh"))
	return v
}
