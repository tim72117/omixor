package integrations

import (
	"net/http"
	"omixor-core/egress"
	"time"

	"omixor-core/model"
)

// GitLab 唯讀(P4):讀組織追蹤的專案的 MR、Pipeline、Job、紀錄。
// 讀取器(gitlabReader)只依賴這份 gitlabDeps,不碰 store、不碰 *core.App;宿主(module.go)組好再傳進來。

// gitlabDeps 讀取器的外部依賴
type gitlabDeps struct {
	// Access 檢查呼叫者能讀這個組織(組織成員,而且組織有開功能;通常是 Service.readAccess)
	Access func(p *model.Principal, org string) error
	// Tokens 取組織的 GitLab 憑證(PAT / group / project token,需要 read_api),種類是 CredGitLab
	Tokens TokenSource
	// Settings 組織的 GitLab 設定(網址與追蹤的專案)
	Settings func(org string) (GitLabSettings, error)
	// AllowedHosts 維運者允許解析到內網位址的主機(OMIXOR_INTEGRATION_ALLOWED_HOSTS);其他主機只能連公開位址
	AllowedHosts []string
	// CAFile 自訂 CA 憑證檔路徑(PEM,自架 GitLab 用內部 CA);沒有「略過憑證驗證」的選項
	CAFile string
	// Transport 測試注入;nil = 用 egress 的預設 transport(含 SSRF 撥號檢查)
	Transport http.RoundTripper
	// NewClient 建立 outbound client 的工廠;nil = egress.NewClient。測試可以換成真的 transport 來驗證 SSRF 檢查
	NewClient func(egress.Options) (*http.Client, error)
	// Now 時鐘;nil = time.Now
	Now func() time.Time
}

func (d gitlabDeps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d gitlabDeps) options() egress.Options {
	return egress.Options{AllowedHosts: d.AllowedHosts, CAFile: d.CAFile, Transport: d.Transport}
}

func (d gitlabDeps) newClient() (*http.Client, error) {
	if d.NewClient != nil {
		return d.NewClient(d.options())
	}
	return egress.NewClient(d.options())
}

// gitlabDepsFor 用 Service 與憑證來源組出一般用法的依賴(權限:組織成員且功能開著;設定:組織的 GitLab 設定文件)。
// AllowedHosts、CAFile 由呼叫端再設
func gitlabDepsFor(svc *Service, tokens TokenSource) gitlabDeps {
	return gitlabDeps{
		Access:   svc.readAccess(featureRepos),
		Tokens:   tokens,
		Settings: func(org string) (GitLabSettings, error) { return loadSettings(svc, org, gitlabKind) },
	}
}
