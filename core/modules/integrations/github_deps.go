package integrations

import (
	"omixor-core/egress"
	"strconv"
	"time"

	"omixor-core/model"
)

// githubDeps GitHub 唯讀 reader 的依賴:全部可注入,測試不需要資料庫、不連外。
type githubDeps struct {
	// Access 檢查呼叫者能讀這個組織(成員,而且組織有開功能);否則回 403
	Access func(p *model.Principal, org string) error
	// Repos 組織追蹤的 repo 清單(owner/name);只有清單裡的 repo 讀得到
	Repos func(org string) ([]string, error)
	// Tokens 取組織的 GitHub 憑證
	Tokens TokenSource
	// API 打 api.github.com 的 client(NewClient 建的)
	API egress.Doer
	// Logs 下載 job log 的 client:GitHub 把 log 轉址到別的主機,這個 client 只准轉到 githubLogHosts,換主機時拿掉憑證
	Logs egress.Doer
	// Now 時鐘;nil = time.Now
	Now func() time.Time
}

func (d githubDeps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

const githubAPIBase = "https://api.github.com"

// githubLogHosts GitHub Actions log 下載會轉址到的主機(明列,不是萬用字元;維運上看到新的主機再補)。
// productionresultssa0..19 是 GitHub 存 log 的 Azure blob 帳號
var githubLogHosts = func() []string {
	hosts := []string{"pipelines.actions.githubusercontent.com", "results-receiver.actions.githubusercontent.com"}
	for i := 0; i < 20; i++ {
		hosts = append(hosts, "productionresultssa"+strconv.Itoa(i)+".blob.core.windows.net")
	}
	return hosts
}()

// githubLogMaxBody log 下載的大小上限(一般 API 回應用預設 16 MiB;log 可能很大,只取最後幾行,但仍要有上限)
const githubLogMaxBody = 64 << 20

// githubClients 用同一組基本設定建 API 與 log 兩個 client(宿主可以在 o 放 AllowedHosts、測試放 Transport)
func githubClients(o egress.Options) (api, logs egress.Doer, err error) {
	a, err := egress.NewClient(o)
	if err != nil {
		return nil, nil, err
	}
	lo := o
	lo.RedirectHosts = append(append([]string{}, o.RedirectHosts...), githubLogHosts...)
	lo.MaxBody = githubLogMaxBody
	l, err := egress.NewClient(lo)
	if err != nil {
		return nil, nil, err
	}
	return a, l, nil
}

// githubDeps 用這個模組的 Service 組出預設依賴(核心的成員檢查、追蹤清單、憑證來源、對外 client)。
// 建不出 client 時(例如 CA 檔壞掉)API、Logs 換成每次都回錯的 Doer,錯誤是公開句子
func (s *Service) githubDeps() githubDeps {
	api, logs, err := githubClients(s.httpOptions())
	if err != nil {
		api, logs = failDoer{err}, failDoer{err}
	}
	return githubDeps{
		Access: s.readAccess(featureRepos),
		Repos: func(org string) ([]string, error) {
			x, err := loadSettings(s, org, githubKind)
			return x.Repos, err
		},
		Tokens: s.source(),
		API:    api,
		Logs:   logs,
	}
}
