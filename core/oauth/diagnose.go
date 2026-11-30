package oauth

import (
	"errors"
	"net/url"
	"strings"

	"omixor-core/config"
)

// OAuth 啟動自我檢查:啟動時把 OAuth 要成功需要的條件逐項檢查,印成一份看得懂的摘要(✓ 正常 / ! 警告 / ✗ 致命),
// 致命的問題讓啟動失敗,而不是等到使用者授權時才看到一句「授權失敗」。
// omixor-server 啟動時呼叫 Startup;各 provider 自己的條件由它實作 checker(見 EvoleapProvider.Check),
// 「同意畫面到底有哪些登入方式」看全部 provider 才知道,在 loginProblems。
// 對外網址的格式規則在 config.PublicURLProblem。

// Level 問題的嚴重程度
type Level int

const (
	Info  Level = iota // ✓ 正常或提示(例如要登記的回呼網址)
	Warn               // ! 可以啟動,但很可能出問題
	Fatal              // ✗ 不能啟動
)

// Problem 檢查的一個項目;Fix 是怎麼修(可為空)
type Problem struct {
	Level Level
	Msg   string
	Fix   string
}

func (p Problem) String() string {
	mark := map[Level]string{Info: "✓", Warn: "!", Fatal: "✗"}[p.Level]
	if p.Fix == "" {
		return mark + " " + p.Msg
	}
	return mark + " " + p.Msg + "(" + p.Fix + ")"
}

// checker provider 可以選擇性地實作:回這個 provider 的條件與要登記的回呼網址(public 是對外網址,不含結尾斜線);沒實作 = 沒有條件
type checker interface{ Check(public string) []Problem }

// Env 檢查需要的輸入
type Env struct {
	Cfg       *config.Config
	Providers []IdentityProvider
}

// Diagnose 逐項檢查,回傳全部項目(含正常的);沒啟用 OAuth(沒設對外網址)回一則提示
func Diagnose(e Env) []Problem {
	if !e.Cfg.IsSet(config.PublicURL) {
		return []Problem{{Level: Info, Msg: "OAuth 未啟用(沒設 OMIXOR_PUBLIC_URL)"}}
	}
	public := strings.TrimRight(e.Cfg.Str(config.PublicURL), "/")
	ps := publicProblems(e, public)
	ps = append(ps, proxyProblems(e, public)...)
	for _, p := range e.Providers {
		if c, ok := p.(checker); ok {
			ps = append(ps, c.Check(public)...)
		}
	}
	return append(ps, loginProblems(e.Providers)...)
}

// loginProblems 同意畫面實際會有哪些登入方式(沒給 provider = 不檢查):一種都沒有、或只剩備援的配對碼要警告。
// 一種都沒有不算致命(伺服器照常啟動)
func loginProblems(providers []IdentityProvider) []Problem {
	if len(providers) == 0 {
		return nil
	}
	var names []string
	onlyPair := true
	for _, p := range providers {
		if !providerEnabled(p) {
			continue
		}
		names = append(names, p.Label())
		if _, pair := p.(*PairProvider); !pair {
			onlyPair = false
		}
	}
	const more = "evoleap、GitLab、LDAP 至少開一種"
	switch {
	case len(names) == 0:
		return []Problem{{Level: Warn, Msg: "MCP 授權頁目前沒有任何登入方式", Fix: more}}
	case onlyPair:
		return []Problem{{Level: Warn, Msg: "同意畫面只剩配對碼", Fix: "要用帳號登入就" + more}}
	}
	return []Problem{{Level: Info, Msg: "同意畫面的登入方式:" + strings.Join(names, "、")}}
}

// publicProblems 對外網址:https(本機位址除外)、不含路徑。只警告(沿用既有部署:http 對外網址一直能啟動)
func publicProblems(e Env, public string) []Problem {
	if public == "" {
		return []Problem{{Level: Fatal, Msg: "OMIXOR_PUBLIC_URL 是空的", Fix: "設成對外的 https 網址"}}
	}
	if is := config.PublicURLProblem(e.Cfg); is != "" {
		return []Problem{{Level: Warn, Msg: is}}
	}
	return []Problem{{Level: Info, Msg: "對外網址 " + public}}
}

// proxyProblems 對外網址是公開的 https 主機、卻沒有信任任何代理層:多半在反向代理後面,每 IP 的頻率限制會把所有人當成代理的位址
func proxyProblems(e Env, public string) []Problem {
	u, err := url.Parse(public)
	if err != nil || u.Scheme != "https" || config.IsLoopbackHost(u.Hostname()) || e.Cfg.ProxyHops() != 0 {
		return nil
	}
	return []Problem{{Level: Warn, Msg: "OMIXOR_TRUSTED_PROXY_HOPS 是 0,但對外網址是公開的 https 主機(多半在反向代理後面):每個 IP 的頻率限制會把所有人當成同一個來源",
		Fix: "直接面對網路就忽略;有代理就設成代理層數(例如 1)"}}
}

// Summary 摘要(多行,第一行是標題)
func Summary(ps []Problem) string {
	lines := []string{"OAuth 啟動檢查:"}
	for _, p := range ps {
		lines = append(lines, "  "+p.String())
	}
	return strings.Join(lines, "\n")
}

// FatalError 把致命項目合成一個錯誤(沒有致命項目回 nil);宿主用它讓啟動失敗
func FatalError(ps []Problem) error {
	var msgs []string
	for _, p := range ps {
		if p.Level == Fatal {
			m := p.Msg
			if p.Fix != "" {
				m += "(" + p.Fix + ")"
			}
			msgs = append(msgs, m)
		}
	}
	if len(msgs) == 0 {
		return nil
	}
	return errors.New("OAuth 設定有問題,不能啟動:" + strings.Join(msgs, ";"))
}

// Startup 檢查、把摘要交給 logf、回傳致命問題(nil = 可以啟動)
func Startup(e Env, logf func(format string, args ...any)) error {
	ps := Diagnose(e)
	logf("%s", Summary(ps))
	return FatalError(ps)
}
