package oauth

import (
	"strings"
	"testing"

	"omixor-core/config"
	"omixor-core/gitlabauth"
	"omixor-core/ldapauth"
	"omixor-core/service"
)

func diagCfg(env map[string]string) *config.Config {
	return config.LoadFrom(func(k string) string { return env[k] }, config.Server)
}

// 啟動自我檢查:每個條件的等級與訊息(致命的要回報為致命、FatalError 不為 nil)
func TestDiagnose(t *testing.T) {
	evo := func(url string, off bool) []IdentityProvider {
		return []IdentityProvider{&EvoleapProvider{Svc: &service.Service{Evoleap: url, OAuthEvoleapOff: off}, Public: "x"}, &PairProvider{}}
	}
	proxied := map[string]string{"OMIXOR_PUBLIC_URL": "https://o.example.com", "OMIXOR_TRUSTED_PROXY_HOPS": "1"}
	ldap := &LDAPProvider{Svc: &service.Service{LDAP: &ldapauth.Authenticator{}}}
	cases := []struct {
		name  string
		env   Env
		want  Level  // 要出現的最高等級
		match string // 該等級的項目要含這段;空 = 不檢查
		none  string // 整份摘要不能含這段;空 = 不檢查
	}{
		{"server 沒設網址", Env{Cfg: diagCfg(nil)}, Info, "OAuth 未啟用", ""},
		{"server https 正常", Env{Cfg: diagCfg(map[string]string{"OMIXOR_PUBLIC_URL": "https://o.example.com/", "OMIXOR_TRUSTED_PROXY_HOPS": "1"}), Providers: evo("https://evoleap.io", false)},
			Info, "https://o.example.com/oauth/evoleap/callback", "!"},
		{"server http 公開網址只警告", Env{Cfg: diagCfg(map[string]string{"OMIXOR_PUBLIC_URL": "http://o.example.com"})}, Warn, "https", ""},
		{"server 網址帶路徑警告", Env{Cfg: diagCfg(map[string]string{"OMIXOR_PUBLIC_URL": "https://o.example.com/x", "OMIXOR_TRUSTED_PROXY_HOPS": "1"})}, Warn, "不含路徑", ""},
		{"server evoleap 被關掉", Env{Cfg: diagCfg(map[string]string{"OMIXOR_PUBLIC_URL": "https://o.example.com", "OMIXOR_TRUSTED_PROXY_HOPS": "1"}), Providers: evo("https://evoleap.io", true)},
			Warn, "只剩配對碼", ""},
		{"server 沒有 evoleap 網址", Env{Cfg: diagCfg(map[string]string{"OMIXOR_PUBLIC_URL": "https://o.example.com", "OMIXOR_TRUSTED_PROXY_HOPS": "1"}), Providers: evo("", false)},
			Warn, "只剩配對碼", ""},
		{"代理層數 0 + 公開 https", Env{Cfg: diagCfg(map[string]string{"OMIXOR_PUBLIC_URL": "https://o.example.com"})}, Warn, "OMIXOR_TRUSTED_PROXY_HOPS", ""},
		{"代理層數 0 + 本機位址不警告", Env{Cfg: diagCfg(map[string]string{"OMIXOR_PUBLIC_URL": "http://localhost:8080"})}, Info, "", "!"},
		{"server evoleap 關掉但有 LDAP 不警告", Env{Cfg: diagCfg(proxied), Providers: append(evo("https://evoleap.io", true), ldap)},
			Info, "LDAP 帳號密碼登入已啟用", "!"},
	}
	for _, c := range cases {
		ps := Diagnose(c.env)
		top, hit := Info, c.match == ""
		for _, p := range ps {
			top = max(top, p.Level)
			if p.Level == c.want && strings.Contains(p.Msg+p.Fix, c.match) {
				hit = true
			}
		}
		if top != c.want || !hit {
			t.Errorf("%s:要有 %v 等級含 %q,實際最高 %v\n%s", c.name, c.want, c.match, top, Summary(ps))
		}
		if c.none != "" && strings.Contains(Summary(ps), c.none) {
			t.Errorf("%s:摘要不該含 %q\n%s", c.name, c.none, Summary(ps))
		}
		if gotFatal := FatalError(ps) != nil; gotFatal != (c.want == Fatal) {
			t.Errorf("%s:FatalError 與等級不一致(致命 %v)", c.name, gotFatal)
		}
	}
}

func TestStartupPrintsSummary(t *testing.T) {
	var out string
	e := Env{Cfg: diagCfg(map[string]string{"OMIXOR_PUBLIC_URL": "https://o.example.com", "OMIXOR_TRUSTED_PROXY_HOPS": "1"}),
		Providers: []IdentityProvider{&EvoleapProvider{Svc: &service.Service{Evoleap: "https://evoleap.io"}}}}
	if err := Startup(e, func(f string, a ...any) { out = strings.TrimSpace(strings.ReplaceAll(f, "%s", a[0].(string))) }); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"OAuth 啟動檢查:", "✓ 對外網址 https://o.example.com", "https://o.example.com/oauth/evoleap/callback"} {
		if !strings.Contains(out, w) {
			t.Errorf("摘要缺 %q:\n%s", w, out)
		}
	}
}

func TestGitLabProviderCheck(t *testing.T) {
	on := (&GitLabProvider{Svc: &service.Service{GitLab: &service.GitLabLogin{Client: &gitlabauth.Client{}}}}).Check("https://omixor.example.com")
	if len(on) != 1 || on[0].Level != Info || !strings.Contains(on[0].Msg, "https://omixor.example.com/oauth/gitlab/callback") {
		t.Fatalf("啟用時要印出要登記的回呼網址:%v", on)
	}
	off := (&GitLabProvider{Svc: &service.Service{}}).Check("https://omixor.example.com")
	if len(off) != 1 || off[0].Level != Info || !strings.Contains(off[0].Msg, "OMIXOR_GITLAB_URL") {
		t.Fatalf("沒啟用只是提示:%v", off)
	}
}
