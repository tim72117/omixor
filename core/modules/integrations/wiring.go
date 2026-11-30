package integrations

import (
	"net/http"

	"omixor-core/egress"
	"omixor-core/model"
)

// Service 把維運設定(config.go)接到三個平台:對外連線的 Options、各平台讀取器的依賴(憑證驗證在 kinds.go,用同一份設定建 client)。
// 接線只在這個檔(module.go 的 routes 取用),各平台的檔案不知道設定從哪來。

// readAccess 唯讀資料(REST 與 MCP 工具共用)的門檻:組織成員,而且組織有開這個功能。
// 設定與憑證的路由不用這個:功能還沒開也要能先設定好
func (s *Service) readAccess(feature string) func(p *model.Principal, org string) error {
	return func(p *model.Principal, org string) error {
		if err := s.Svc.RequireViewer(p, org); err != nil {
			return err
		}
		return s.Svc.RequireFeature(org, feature)
	}
}

// httpOptions 對外連線的共同設定(GitHub、GCP、驗證用);只有測試會有 Transport
func (s *Service) httpOptions() egress.Options { return egress.Options{Transport: s.conf.transport} }

// gitlabOptions GitLab 的連線設定:加上內網主機例外與自訂 CA
func (s *Service) gitlabOptions() egress.Options {
	o := s.httpOptions()
	o.AllowedHosts, o.CAFile = s.conf.AllowedHosts, s.conf.GitLabCAFile
	return o
}

// client GitHub、GCP 用的對外 client(第一次用到才建、之後共用)
func (s *Service) client() egress.Doer {
	s.clientOnce.Do(func() { s.doer = newDoer(s.httpOptions()) })
	return s.doer
}

type failDoer struct{ err error }

func (f failDoer) Do(*http.Request) (*http.Response, error) { return nil, f.err }

// newDoer 建不出 client(例如 CA 檔壞掉)時回每次都失敗的 Doer,錯誤是公開句子
func newDoer(o egress.Options) egress.Doer {
	c, err := egress.NewClient(o)
	if err != nil {
		return failDoer{err}
	}
	return c
}

// gitlabDeps GitLab 讀取器的依賴
func (s *Service) gitlabDeps() gitlabDeps {
	d := gitlabDepsFor(s, s.source())
	o := s.gitlabOptions()
	d.AllowedHosts, d.CAFile, d.Transport = o.AllowedHosts, o.CAFile, o.Transport
	return d
}

// gcpDeps GCP 讀取器(與驗證)的依賴
func (s *Service) gcpDeps() gcpDeps {
	d := newGCPDeps(s, s.source(), s.client(), s.conf.GCPProjects)
	d.MetadataBase = s.conf.metadataBase
	return d
}
