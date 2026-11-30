package jira

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"omixor-core/config"
	"omixor-core/egress"
)

// 模組的維運設定(環境變數)集中在這個檔:伺服器啟動時 module.ConfigureAll 呼叫 configure,讀、檢查、存進 current;
// 之後建 Service 時取用。其他檔案不直接讀環境變數。
//
//	OMIXOR_JIRA_ALLOWED_HOSTS  可以解析到內網位址的主機(自建 Jira;格式不對:拒絕啟動)
//	OMIXOR_JIRA_CA_FILE        自建 Jira 的 CA(PEM;讀不到或不是 PEM:拒絕啟動)

// Config 模組的維運設定。零值 = 沒有內網主機例外、沒有自訂 CA(最嚴格的預設)
type Config struct {
	AllowedHosts []string
	CAFile       string

	// 只有測試注入(export_test.go):假的對外 transport
	transport http.RoundTripper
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
	return nil
}

// ConfigFrom 從啟動設定組出模組設定並檢查(主機名稱格式、CA 檔)。錯誤訊息不含整串設定值
func ConfigFrom(cfg *config.Config) (Config, error) {
	hosts, err := parseAllowedHosts(cfg.Str(allowedHostsVar))
	if err != nil {
		return Config{}, err
	}
	c := Config{AllowedHosts: hosts, CAFile: cfg.Str(caFileVar)}
	if c.CAFile != "" {
		if _, err := egress.LoadCAPool(c.CAFile); err != nil {
			return Config{}, fmt.Errorf("OMIXOR_JIRA_CA_FILE 讀不到或不是 PEM 憑證:%w", err)
		}
	}
	return c, nil
}

// parseAllowedHosts 逗號分隔的主機名稱(去空白、轉小寫、去重)。
// 只收主機名稱:帶 scheme、路徑、連接埠或空白的視為格式錯誤(不猜,避免以為放行了其實沒有)
func parseAllowedHosts(list string) ([]string, error) {
	var out []string
	for _, h := range strings.Split(list, ",") {
		if h = strings.TrimSpace(h); h == "" {
			continue
		}
		if strings.ContainsAny(h, "/:@ \t?#") {
			return nil, fmt.Errorf("OMIXOR_JIRA_ALLOWED_HOSTS 的項目要是單純的主機名稱(不含 https://、連接埠或路徑):%q", clip(h, 60))
		}
		if h = strings.ToLower(h); !containsFold(out, h) {
			out = append(out, h)
		}
	}
	return out, nil
}

// ---- 對外連線的 client(同一份設定只建一次) ----

// 兩種 client:api 不跟轉址到別的主機;media 只多允許 Jira Cloud 附件下載的轉址目的地(換主機時 egress 會拿掉憑證標頭)
var doers struct {
	sync.Mutex
	cfg        *Config
	api, media egress.Doer
}

// cloudMediaHosts Jira Cloud 的附件網址會轉址到這些主機取檔(固定名單,不是使用者給的)
var cloudMediaHosts = []string{"api.media.atlassian.com"}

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

// configDoers 依目前設定建的兩個 client(設定換了才重建)
func configDoers(c Config) (api, media egress.Doer) {
	doers.Lock()
	defer doers.Unlock()
	if cur := current.Load(); doers.api == nil || doers.cfg != cur {
		doers.cfg = cur
		o := egress.Options{Transport: c.transport, AllowedHosts: c.AllowedHosts, CAFile: c.CAFile}
		doers.api = newDoer(o)
		o.RedirectHosts = cloudMediaHosts
		doers.media = newDoer(o)
	}
	return doers.api, doers.media
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// clip 截到最多 n 個字(以字為單位),給錯誤訊息回顯輸入用
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
