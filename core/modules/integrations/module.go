// Package integrations 是選用模組「程式碼倉庫(GitHub、GitLab)」:組織的 GitHub、GitLab 設定(追蹤的 repo、GitLab 網址與專案)。
//
// 用法:入口程式 `import _ "omixor-core/modules/integrations"` 才會編進去(見 core/module);沒 import 時
// /api/orgs/{org}/integrations/github|gitlab 不存在(404),功能清單沒有 development.repos(開發進度不顯示 Repositories 分頁)。
//
// GitHub、GitLab 做成一個模組(不拆兩個):兩者共用設定頁(設定 › 程式碼倉庫)、同一組加減清單的規則與鎖、同一張 PG 表,
// web 的同步層(本機舊設定匯入、背景讀核心)也是同一份;拆開沒有實際好處,只會多一倍的註冊與轉接。
//
// 內容:
//
//	model.go    設定的資料格式與正規化
//	service.go  規則(權限、加減清單、匯入);存在核心 store 的通用組織設定文件(kind = github、gitlab)
//	module.go   註冊(功能、API 路由的入口、共用輔助)
//	web.go      開放給瀏覽器的路由與畫面能力(網頁登入的白名單由模組自己宣告)
//	routes_github.go、routes_gitlab.go  各平台的 API 路由
//	tools.go、tools_github.go、tools_gitlab.go、tools_gcp.go  MCP 唯讀工具(github*、gitlab*、gcp*;和 REST 路由共用讀取器)
//	creds.go、secrets.go、verify.go、routes_secrets.go  整合憑證(加密存放、write-only API、取用介面 TokenSource;P1)
//	oauth_app.go、oauth_provider.go、oauth_token.go、oauth_connect.go  瀏覽器授權(使用 GitHub / GitLab / Google 登入):
//	              組織的 OAuth 應用程式、平台差異、權杖換新與撤銷、授權流程與路由(共用零件在 core/connectflow)
//	github_*.go、routes_github_read.go  GitHub 唯讀(概況、Actions 執行與 job log、PR;用組織憑證)
//	gitlab_*.go、routes_gitlab_read.go  GitLab 唯讀(MR、Pipeline、job 紀錄;用組織憑證,可連內網主機與自訂 CA)
//	gcp_*.go、routes_gcp.go             GCP 唯讀(Cloud Run、Logging、Monitoring;組織的服務帳戶金鑰或伺服器的 ADC)
//	shared_*.go 三個唯讀服務共用的零件(快取與節流、log 尾巴、錯誤與追蹤清單、設定存取、路由參數)
//	config.go   維運設定(環境變數 OMIXOR_GCP_PROJECTS、OMIXOR_INTEGRATION_ALLOWED_HOSTS、OMIXOR_GITLAB_CA_FILE;啟動時 Configure 檢查)
//	wiring.go   把維運設定接到各平台的連線、讀取器依賴與憑證驗證(接線只在這裡)
//	backend.go  給 web 這類用戶端:Local(同一個程式裡的核心)、Remote(連線上的 server)
//	client.go   HTTP client
package integrations

import (
	"net/http"

	"omixor-core/model"
	"omixor-core/module"
)

// ModuleID 模組代號
const ModuleID = "integrations"

// Features 模組擁有的功能(登記到 model.Features)。
//
// development.repos:開發進度 › Repositories,組織追蹤的 GitHub repo 與 GitLab 專案(用標籤標平台),點進去看 PR/MR 與
// Actions/Pipeline(唯讀,用各裝置的 token)。原本的 GitHub 分頁(development.github)與 web 獨有的 GitLab 分頁併進來;
// 舊的 development.github 設定讀的時候當作 development.repos 的值(見 model.LegacyFeatureKeys)
var Features = []model.Feature{
	{Key: "development.repos", Parent: "development", Name: "Repositories", Description: "追蹤中的 GitHub repo 與 GitLab 專案:PR/MR 與 Actions/Pipeline(唯讀,用各裝置的 token)", Default: true},
}

func init() {
	module.Register(module.Module{
		ID:            ModuleID,
		Name:          "程式碼倉庫(GitHub、GitLab)",
		Description:   "組織追蹤的 GitHub repo、GitLab 網址與專案,GitHub、GitLab、GCP 的整合憑證(加密存放、只能寫入),以及用這些憑證的唯讀資料(PR、Actions、Pipeline、Cloud Run)",
		Features:      Features,
		Configure:     configure,
		Routes:        routes,
		Tools:         moduleTools(),
		Web:           webSurface(),
		ImportConsole: importConsole,
	})
}

// routes 註冊這個模組的全部 API 路由:
//
//	設定(非機密):/api/orgs/{org}/integrations/github|gitlab(routes_github.go、routes_gitlab.go;裝置端仍可自己讀 PR、Actions)
//	憑證(write-only):/api/orgs/{org}/integrations/credentials(routes_secrets.go)
//	瀏覽器授權:/api/orgs/{org}/integrations/connect/{kind}[/finish]、回呼 /api/integrations/{kind}/oauth/callback(oauth_connect.go)
//	唯讀資料(用組織憑證,只收 omx_ 人類 token;角色憑證、OAuth 連線與瀏覽器 cookie 預設都不行):
//	  /integrations/github/{overview,runs,runs/{id}/jobs,jobs/{id}/log,pull}(routes_github_read.go)
//	  /integrations/gitlab/{overview,pipelines/{id}/jobs,jobs/{id}/log,mr}(routes_gitlab_read.go)
//	  /integrations/gcp/{settings,overview,revisions,executions,logs,metrics}(routes_gcp.go)
//
// 組織沒開 development.repos(GitHub、GitLab)或 infrastructure.gcp(GCP)時唯讀資料是 403(和 MCP 一致);設定與憑證路由照常。
//
// 瀏覽器 cookie 不能用這些唯讀路由是刻意的:畫面要用的由 web.go 宣告,server 的網頁層才會開放
func routes(mux *http.ServeMux, a module.API) {
	svc := For(a.Svc)
	rs := installReaders(a.Svc) // 讀取器與 MCP 工具共用(快取、重新整理節流在讀取器裡)
	githubRoutes(mux, a, svc)
	gitlabRoutes(mux, a, svc)
	githubReadRoutes(mux, a, rs.gh)
	gitlabReadRoutes(mux, a, rs.gl)
	gcpRoutes(rs.gcp)(mux, a)
	connectRoutes(mux, a, newConnector(svc))
}

// 路由處理函式的共用外殼(組織取自路徑 {org};成功與錯誤都交給 a.Reply)

// getOrg 讀:只需要組織
func getOrg[Out any](a module.API, f func(p *model.Principal, org string) (Out, error)) module.Handler {
	return func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		x, err := f(p, r.PathValue("org"))
		a.Reply(w, x, err)
	}
}

// withBody 寫:先讀 JSON body(格式不對 400),再交給 service
func withBody[In, Out any](a module.API, f func(p *model.Principal, org string, in In) (Out, error)) module.Handler {
	return func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in In
		if err := a.Read(r, &in); err != nil {
			a.Bad(w, err)
			return
		}
		x, err := f(p, r.PathValue("org"), in)
		a.Reply(w, x, err)
	}
}
