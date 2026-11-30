package service_test

import (
	"testing"

	"omixor-core/service"
)

// 兩個 redirect 驗證都是 STRICT(拿到 code / token 的人就是收件者):只放 http 的本機位址,主機名稱要「完全相同」
// (不分大小寫的比對、*.localhost、127/8 其他位址都不收)。auth 欄位是 "http://" + 欄位值 + 路徑。
var redirectAuthorities = []struct {
	auth          string
	cli, register bool // LoopbackRedirectAllowed(/cb)、OAuthRedirectAllowed(/callback)
}{
	{"localhost:1234", true, true}, {"LOCALHOST:1234", false, false}, {"foo.localhost:1234", false, false},
	{"127.0.0.1:1234", true, true}, {"127.0.0.2:1234", false, false}, {"127.255.255.255:1234", false, false},
	{"[::1]:1234", true, false}, {"::1:1234", false, false}, {"0.0.0.0:1234", false, false}, {"localhost.:1234", false, false},
	{"127.example.com:1234", false, false}, {"10.0.0.1:1234", false, false}, {":1234", false, false},
	{"localhost", false, true}, // CLI 一定要帶連接埠;OAuth 註冊的連接埠可省略
}

func TestLoopbackRedirectAllowedStrictTable(t *testing.T) {
	for _, c := range redirectAuthorities {
		if got := service.LoopbackRedirectAllowed("http://" + c.auth + "/cb"); got != c.cli {
			t.Errorf("LoopbackRedirectAllowed(http://%s/cb) = %v, want %v", c.auth, got, c.cli)
		}
	}
	for _, bad := range []string{"https://localhost:1234/cb", "http://user@localhost:1234/cb", "http://localhost:1234/cb?x=1", "http://localhost:1234/cb#f", "http://localhost:0/cb", "http://localhost:65536/cb"} {
		if service.LoopbackRedirectAllowed(bad) {
			t.Errorf("LoopbackRedirectAllowed(%q) 不該通過", bad)
		}
	}
}

func TestOAuthRedirectAllowedStrictTable(t *testing.T) {
	for _, c := range redirectAuthorities {
		if got := service.OAuthRedirectAllowed("http://" + c.auth + "/callback"); got != c.register {
			t.Errorf("OAuthRedirectAllowed(http://%s/callback) = %v, want %v", c.auth, got, c.register)
		}
	}
}
