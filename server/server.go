// Package server 啟動 omixor server(omixor-core 的 HTTP API + 健康檢查),引用 omixor-core 的 api、service、store。cmd/omixor-server 呼叫它。
//
// 環境變數:全部在 core/config/vars.go 宣告,說明見 docs/configuration.md(由 vars.go 產生)。
// 設定不完整或格式不對(整合、LDAP、GitLab)會直接啟動失敗;OMIXOR_UI_DIR 要搭配 OMIXOR_PUBLIC_URL 才掛 /console/ 與瀏覽器登入(webui.go、webauth.go);
// 沒設 OMIXOR_SECRET_KEY 時整合憑證存不進去(secrets.go;輪替用 omixor-server secrets reseal)。
//
// 路由(只列 server 自己掛的;/api/* 核心 API 的路由見 core/api/api.go):
//
//	/                              形象網站(OMIXOR_SITE_DIR,見 site.go;找不到的頁面回 site/404.html)
//	/health                        健康檢查
//	/console/                      操作畫面(OMIXOR_UI_DIR 加 OMIXOR_PUBLIC_URL 才有;/console 轉址到 /console/,見 webui.go)
//	/api/auth/web/…                瀏覽器登入(同上才有):status、evoleap/start、evoleap/callback、logout;cookie 與規則見 webauth.go
//	/api/web/…                     cookie 認證的 REST(白名單 webRoutes,預設拒絕;寫入要 CSRF 標頭與同源,見 webauth.go)
//	/mcp/agent                     角色端點:Bearer <agentId>:<secret>(領取任務時發的憑證),白名單工具
//	/mcp/worker/{org}              執行者專用 MCP(dispatch_queue/claim/status/release)
//	/mcp                           統一入口 MCP:Bearer omx_…(使用者 token)或 OAuth access token(omo_…,預設唯讀);每次呼叫用 org 參數指定組織
//	/mcp/org/{org}                 組織管理用 MCP:認證同 /mcp,權限同該使用者
//	/oauth/…、/.well-known/…       OAuth 2.1 授權伺服器(Claude 自訂 connector 用);要設 OMIXOR_PUBLIC_URL 才掛,見 core/oauth
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"omixor-core/api"
	"omixor-core/config"
	"omixor-core/module"
	"omixor-core/oauth"
	"omixor-core/service"
	"omixor-core/store"
	"omixor-core/version"
)

// Handler /health 加上核心 API(設定用 config.Current();要指定設定用 HandlerWith)
func Handler(svc *service.Service) http.Handler { return HandlerWith(svc, config.Current()) }

// HandlerWith 同 Handler,用指定的設定(OMIXOR_PUBLIC_URL、OMIXOR_SITE_DIR、OMIXOR_UI_DIR)
func HandlerWith(svc *service.Service, cfg *config.Config) http.Handler {
	mux := http.NewServeMux()
	// Cloud Run 保留 /healthz,不能用
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") })
	// 版本資訊(免登入):{version, commit, buildTime}
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		info := version.Info()
		if svc.GitLabEnabled() { // 能力偵測:客戶端據此決定要不要提供 GitLab 登入
			info.Features = append(info.Features, version.FeatureGitLabLogin)
		}
		_ = json.NewEncoder(w).Encode(info)
	})
	// 操作畫面(/console)與瀏覽器登入:只有設了 OMIXOR_UI_DIR 才掛(webui.go、webauth.go);沒掛時核心 API 只收 Bearer
	core := api.New(svc)
	core.RejectWebBearer = true // 畫面關掉後,之前發的 web session 也不能當 Bearer
	ui := loadWebUI(cfg)
	if ui != nil {
		core.Session = coreSession(ui.sessionName(), newWriteThrottle(), withAudit(svc.Audit), withOrgAdmin(svc.RequireOrgAdmin))
		ui.mount(mux)
		ui.mountAuth(mux, svc)
		mux.Handle("/api/", guardCookieResponses(ui.sessionName(), core.Handler()))
	} else {
		mux.Handle("/api/", core.Handler())
	}

	// MCP:角色端點與管理端點(協定與工具都在 omixor-core/mcp,這裡只接路由與認證;文件櫃工具是核心內建的,不用另外掛)
	public := strings.TrimRight(cfg.Str(config.PublicURL), "/")
	agentURL := ""
	if public != "" {
		agentURL = public + "/mcp/agent"
	}
	// OAuth(Claude 自訂 connector 唯讀連 /mcp 或 /mcp/org/{org}):需要對外網址(issuer、resource 都由它推導),沒設就不掛
	var oa *oauth.Handler
	if public != "" {
		oa = oauth.New(svc, public)
		oa.Mount(mux)
	}
	// 四種 MCP 端點(/mcp/agent、/mcp/org/{org}、/mcp、/mcp/worker/{org};認證、OAuth 資源綁定、觀測 log 都在 core/oauth 的 MCPMount,和 console 的對外 MCP 連接埠共用)
	(&oauth.MCPMount{Svc: svc, Public: public, OAuth: oa, Cloud: cfg.Str(config.KService) != "", AgentEndpoint: agentURL}).Mount(mux)
	// 對外的形象網站(英文版;只有設了 OMIXOR_SITE_DIR 才提供,見 site.go)
	// 有掛上網站時,找不到的頁面回 site/404.html(不影響 /api/、/mcp/、/health 與既有路由)
	if dir := cfg.Str(config.SiteDir); mountSite(mux, dir) {
		return siteNotFound(mux, dir)
	}
	return mux
}

// 發行版本代號,給 module.RejectSingleProcess:雲端伺服器不能掛單行程模組,本機守護服務可以
const (
	DistCloud = "cloud"
	DistLocal = "local"
)

func Run() {
	if len(os.Args) > 1 && (os.Args[1] == "-h" || os.Args[1] == "--help" || os.Args[1] == "help") {
		fmt.Println("omixor-server:omixor 的線上服務(沒有旗標,全部用環境變數設定)")
		fmt.Println()
		fmt.Print(config.Usage(config.Server))
		return
	}
	// 設定集中載入並驗證一次(型別、必填、互斥;有問題一次列完);之後不再直接讀環境變數
	cfg := config.MustLoad(config.Server)
	// 啟動順序:模組設定 → 單行程模組檢查 → 開資料庫 → 模組遷移 → 路由 → 背景工作(見 bootServer)
	if err := module.ConfigureAll(cfg); err != nil { // 選用模組的維運設定(例如整合模組的 OMIXOR_GCP_PROJECTS);格式不對就不啟動
		log.Fatal(err)
	}
	if err := module.RejectSingleProcess(DistCloud); err != nil { // 宣告只能單行程的模組不能掛在雲端伺服器
		log.Fatal(err)
	}
	st, err := store.NewPG(cfg.Str(config.DatabaseURL))
	if err != nil {
		log.Fatalf("PostgreSQL:%v", cfg.Redact(err.Error()))
	}
	if err := module.Migrate(context.Background(), st, log.Printf); err != nil { // 模組的資料庫遷移;失敗不啟動
		st.Close()
		log.Fatalf("PostgreSQL:%v", cfg.Redact(err.Error()))
	}
	svc := &service.Service{Store: st, Bootstrap: cfg.Str(config.AdminBootstrapEmail)}
	if h := cfg.Float(config.AgentCredHours); h > 0 {
		svc.AgentCredTTL = time.Duration(h * float64(time.Hour))
	}
	if err := setupLogins(svc, cfg, log.Printf); err != nil { // evoleap、整合憑證的加密金鑰(沒設只警告)、LDAP、GitLab、OAuth 啟動自我檢查(logins.go)
		log.Fatal(err)
	}
	if err := svc.EnsureOrgsForIssues(); err != nil {
		log.Fatalf("補建組織失敗:%v", err)
	}
	// 例行任務排程:每 60 秒檢查一次,到時間的替角色排任務
	svc.StartRoutines(time.Minute, nil)
	addr := cfg.Str(config.Addr)
	if addr == "" {
		addr = ":" + cfg.Str(config.Port)
	}
	log.Printf("omixor server 在 %s", addr)
	hs := &http.Server{Addr: addr, Handler: HandlerWith(svc, cfg), ReadHeaderTimeout: 10 * time.Second}
	hs.RegisterOnShutdown(api.CloseEventStreams) // 即時更新的連線不會自己結束,關閉時要一起關
	// 模組背景工作在處理器準備好之後才啟動;收到 SIGTERM(Cloud Run 縮容、部署換版)時先停 HTTP、再停模組、最後關資料庫
	stopModules := module.Start(context.Background(), svc, st)
	if err := serveUntilSignal(hs, shutdownSteps{stopModules, st.Close}); err != nil {
		log.Fatal(err)
	}
}

// shutdownSteps 結束時要做的事:模組背景工作一定要在關資料庫之前停(租約佔著連線池的連線,PG.Close 會等它放掉)
type shutdownSteps struct{ stopModules, closeStore func() }

// run 依序執行:先停模組、再關資料庫
func (s shutdownSteps) run() {
	s.stopModules()
	s.closeStore()
}

// serveUntilSignal 開始服務,直到 HTTP 出錯或收到 SIGINT / SIGTERM:收到訊號就優雅關閉 HTTP(最多等 10 秒),
// 然後依 shutdownSteps 收尾;HTTP 出錯也先收尾再回傳錯誤
func serveUntilSignal(hs *http.Server, steps shutdownSteps) error {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	select {
	case err := <-errc:
		steps.run()
		return err
	case s := <-sig:
		log.Printf("收到 %s,結束", s)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = hs.Shutdown(ctx)
		steps.run()
		return nil
	}
}
