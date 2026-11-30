package api

import (
	"net/http"

	"omixor-core/model"
	"omixor-core/service"
)

// runnerRoutes omixor-runner 的狀態、執行紀錄、遠端指令與角色設定(規則見 service/runners.go、runner_settings.go)
func (a *API) runnerRoutes(mux *http.ServeMux) {
	const org = "/api/orgs/{org}"
	// runner 定期回報:{"name", "remoteControl", "paused", "logsOff"?, "taskId"?, "runs"?, "settings"?, "settingResults"?} → {"command"?, "changes"?}
	mux.HandleFunc("POST "+org+"/runners/{runner}/sync", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in service.RunnerSyncInput
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		res, err := a.Svc.SyncRunner(p, r.PathValue("org"), r.PathValue("runner"), in)
		reply(w, res, err)
	}))
	mux.HandleFunc("GET "+org+"/runners", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		l, err := a.Svc.ListRunners(p, r.PathValue("org"))
		reply(w, l, err)
	}))
	mux.HandleFunc("GET "+org+"/runner-runs", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		l, err := a.Svc.ListRunnerRuns(p, r.PathValue("org"), r.URL.Query().Get("task"))
		reply(w, l, err)
	}))
	mux.HandleFunc("GET "+org+"/runners/{runner}/runs/{run}", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		run, err := a.Svc.GetRunnerRun(p, r.PathValue("org"), r.PathValue("runner"), r.PathValue("run"))
		reply(w, run, err)
	}))
	mux.HandleFunc("GET "+org+"/runners/{runner}/settings", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		v, err := a.Svc.GetRunnerSettings(p, r.PathValue("org"), r.PathValue("runner"))
		reply(w, v, err)
	}))
	// 網頁改角色設定:{"agentId", "autoRun", "model", "effort", "timeoutMinutes", "baseRevision"}(其他欄位一律忽略)
	mux.HandleFunc("POST "+org+"/runners/{runner}/settings", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in model.RunnerSettingInput
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		reply(w, true, a.Svc.ChangeRunnerSetting(p, r.PathValue("org"), r.PathValue("runner"), in))
	}))
	// 網頁下指令:{"action": "pause|resume|stop|start", "taskId"?}
	mux.HandleFunc("POST "+org+"/runners/{runner}/command", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in model.RunnerCommand
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		reply(w, true, a.Svc.CommandRunner(p, r.PathValue("org"), r.PathValue("runner"), in))
	}))
}
