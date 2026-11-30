package integrations

import (
	"fmt"
	"net/http"
	"net/url"
	"omixor-core/egress"
	"strings"
	"sync/atomic"

	"omixor-core/config"
	"omixor-core/connectflow"
)

// 模組的維運設定(環境變數)集中在這個檔:伺服器啟動時 module.ConfigureAll 呼叫 configure,
// 讀、檢查、存進 current;之後 For() 建 Service 時取用。其他檔案不直接讀環境變數。
//
//	OMIXOR_GCP_PROJECTS               ADC 可讀的專案允許清單(格式不對:拒絕啟動)
//	OMIXOR_INTEGRATION_ALLOWED_HOSTS  可以解析到內網位址的主機(GitLab);OMIXOR_GITLAB_URL 的主機自動算在內
//	OMIXOR_GITLAB_CA_FILE             自建 GitLab 的 CA(PEM;讀不到或不是 PEM:拒絕啟動)

// Config 模組的維運設定。零值 = 沒有 ADC 專案、沒有內網主機例外、沒有自訂 CA(最嚴格的預設)
type Config struct {
	GCPProjects  GCPAllowList
	AllowedHosts []string
	GitLabCAFile string

	// 以下只有測試注入(export_test.go):假的對外 transport、假的 metadata 伺服器網址
	transport    http.RoundTripper
	metadataBase string
}

var current atomic.Pointer[Config]

// loadConfig 目前的設定(沒設定過 = 零值)
func loadConfig() Config {
	if c := current.Load(); c != nil {
		return *c
	}
	return Config{}
}

// configure module.Module.Configure:讀環境變數、檢查,通過才生效
func configure(cfg *config.Config) error {
	c, err := ConfigFrom(cfg)
	if err != nil {
		return err
	}
	current.Store(&c)
	return connectflow.Configure(cfg)
}

// ConfigFrom 從啟動設定組出模組設定並檢查(GCP 專案清單格式、主機名稱、CA 檔)。錯誤訊息不含整串設定值
func ConfigFrom(cfg *config.Config) (Config, error) {
	projects, err := ParseGCPProjects(cfg.Str(gcpProjectsVar))
	if err != nil {
		return Config{}, err
	}
	hosts, err := parseAllowedHosts(cfg.Str(allowedHostsVar), cfg.Str(config.GitLabURL))
	if err != nil {
		return Config{}, err
	}
	c := Config{GCPProjects: projects, AllowedHosts: hosts, GitLabCAFile: cfg.Str(gitLabCAFileVar)}
	if c.GitLabCAFile != "" {
		if _, err := egress.LoadCAPool(c.GitLabCAFile); err != nil {
			return Config{}, fmt.Errorf("OMIXOR_GITLAB_CA_FILE 讀不到或不是 PEM 憑證:%w", err)
		}
	}
	return c, nil
}

// parseAllowedHosts 逗號分隔的主機名稱(去空白、轉小寫、去重),加上 OMIXOR_GITLAB_URL 的主機。
// 只收主機名稱:帶 scheme、路徑、連接埠或空白的視為格式錯誤(不猜,避免以為放行了其實沒有)
func parseAllowedHosts(list, gitlabURL string) ([]string, error) {
	var out []string
	add := func(h string) {
		if h = strings.ToLower(h); h != "" && !containsFold(out, h) {
			out = append(out, h)
		}
	}
	for _, h := range strings.Split(list, ",") {
		if h = strings.TrimSpace(h); h == "" {
			continue
		}
		if strings.ContainsAny(h, "/:@ \t?#") {
			return nil, fmt.Errorf("OMIXOR_INTEGRATION_ALLOWED_HOSTS 的項目要是單純的主機名稱(不含 http://、連接埠或路徑):%q", trunc(h, 60))
		}
		add(h)
	}
	if u, err := url.Parse(strings.TrimSpace(gitlabURL)); err == nil {
		add(u.Hostname())
	}
	return out, nil
}
