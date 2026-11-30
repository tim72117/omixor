package voice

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
// 之後建對外 client 時取用。其他檔案不直接讀環境變數。
//
//	OMIXOR_VOICE_ALLOWED_HOSTS  可以解析到內網位址的主機(格式不對:拒絕啟動)
//	OMIXOR_VOICE_CA_FILE        網站的內部 CA(PEM;讀不到或不是 PEM:拒絕啟動)

// Config 模組的維運設定。零值 = 沒有內網主機例外、沒有自訂 CA(最嚴格的預設)
type Config struct {
	AllowedHosts []string
	CAFile       string

	// 只有測試注入(export_test.go):假的對外 transport、建 client 的工廠
	transport http.RoundTripper
	newClient func(egress.Options) (*http.Client, error)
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

// ConfigFrom 從啟動設定組出模組設定並檢查(主機名稱、CA 檔)。錯誤訊息不含整串設定值
func ConfigFrom(cfg *config.Config) (Config, error) {
	hosts, err := parseAllowedHosts(cfg.Str(allowedHostsVar))
	if err != nil {
		return Config{}, err
	}
	c := Config{AllowedHosts: hosts, CAFile: cfg.Str(caFileVar)}
	if c.CAFile != "" {
		if _, err := egress.LoadCAPool(c.CAFile); err != nil {
			return Config{}, fmt.Errorf("OMIXOR_VOICE_CA_FILE 讀不到或不是 PEM 憑證:%w", err)
		}
	}
	return c, nil
}

// parseAllowedHosts 逗號分隔的主機名稱(去空白、轉小寫、去重)。
// 只收主機名稱:帶 scheme、路徑、連接埠或空白的視為格式錯誤(不猜,避免以為放行了其實沒有)
func parseAllowedHosts(list string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, h := range strings.Split(list, ",") {
		if h = strings.TrimSpace(h); h == "" {
			continue
		}
		if strings.ContainsAny(h, "/:@ \t?#") {
			return nil, fmt.Errorf("OMIXOR_VOICE_ALLOWED_HOSTS 的項目要是單純的主機名稱(不含 https://、連接埠或路徑):%q", cut(h, 60))
		}
		if h = strings.ToLower(h); !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out, nil
}

// cut 錯誤訊息裡回顯輸入時截短(以字為單位)
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// client 用維運設定建對外 client;建不出來(例如 CA 檔壞掉)回每次都失敗的 Doer,錯誤是公開句子
func (c Config) client() egress.Doer {
	o := egress.Options{AllowedHosts: c.AllowedHosts, CAFile: c.CAFile, Transport: c.transport}
	mk := egress.NewClient
	if c.newClient != nil {
		mk = c.newClient
	}
	cl, err := mk(o)
	if err != nil {
		return failDoer{err}
	}
	return cl
}

type failDoer struct{ err error }

func (f failDoer) Do(*http.Request) (*http.Response, error) { return nil, f.err }

// 對外連線的 client 依維運設定建,同一份設定只建一次(憑證驗證與發佈共用)
var doers struct {
	sync.Mutex
	cfg *Config
	d   egress.Doer
}

func sharedDoer() egress.Doer {
	doers.Lock()
	defer doers.Unlock()
	if cur := current.Load(); doers.d == nil || doers.cfg != cur {
		doers.cfg, doers.d = cur, loadConfig().client()
	}
	return doers.d
}
