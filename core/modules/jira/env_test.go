package jira_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"omixor-core/api"
	"omixor-core/client"
	"omixor-core/evoleap/evoleaptest"
	"omixor-core/model"
	"omixor-core/modules/jira"
	"omixor-core/secretbox"
	"omixor-core/service"
	"omixor-core/store"
	"omixor-core/storetest"
)

// 端對端環境:真的 core/api 路由 + PG(storetest)+ 真的模組接線,只有「對外連線」換成假的 transport(jira.UseTestConfig)。
// 組織 o1:boss 是管理員、alice 是成員;carol 只在 o2(不是 o1 的成員)。有加密金鑰。

const (
	o1       = "/api/orgs/o1/integrations/jira"
	credPath = "/api/orgs/o1/integrations/credentials/jira"
)

type env struct {
	t                  *testing.T
	srv                *httptest.Server
	st                 store.Store
	svc                *service.Service
	boss, alice, carol *client.Client
	agentAuth          string
	oauthTok           string
	now                time.Time
}

func newEnv(t *testing.T, n http.RoundTripper) *env {
	t.Helper()
	jira.UseTestConfig(t, jira.Config{}, n)
	st := storetest.New(t)
	box, err := secretbox.NewAES(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	svc := &service.Service{Store: st, Evoleap: evoleaptest.Me(t).URL, Bootstrap: "boss@example.com", TTL: 90 * 24 * time.Hour, LoginPerIP: 1000, LoginTotal: 1000, Secrets: box}
	srv := httptest.NewServer(api.New(svc).Handler())
	t.Cleanup(srv.Close)
	e := &env{t: t, srv: srv, st: st, svc: svc, now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), oauthTok: model.OAuthTokenPrefix + "0123456789abcdef"}
	jira.SetGateClock(t, func() time.Time { return e.now })
	e.boss = e.login("evo-boss")
	must(t, func() error { _, err := e.boss.CreateOrg("o1", "組織一"); return err })
	must(t, func() error { _, err := e.boss.SaveMember("o1", "alice@example.com", "member"); return err })
	must(t, func() error { _, err := e.boss.CreateOrg("o2", "組織二"); return err })
	must(t, func() error { _, err := e.boss.SaveMember("o2", "carol@example.com", "member"); return err })
	e.alice, e.carol = e.login("evo-alice"), e.login("evo-carol")
	e.agentAuth = e.claimAgent()
	return e
}

func must(t *testing.T, f func() error) {
	t.Helper()
	if err := f(); err != nil {
		t.Fatal(err)
	}
}

func (e *env) login(evo string) *client.Client {
	e.t.Helper()
	c := client.New(e.srv.URL)
	r, err := c.LoginWithEvoleap(evo, "test")
	if err != nil {
		e.t.Fatalf("%s 登入:%v", evo, err)
	}
	tok := r.Token
	c.Token = func() string { return tok }
	return c
}

func (e *env) claimAgent() string {
	e.t.Helper()
	must(e.t, func() error {
		_, err := e.boss.SaveAgent("o1", model.Agent{ID: "cto", Name: "cto", Active: true})
		return err
	})
	must(e.t, func() error {
		_, err := e.boss.AssignTask("o1", service.TaskInput{AgentID: "cto", Title: "t"})
		return err
	})
	cl, err := e.boss.ClaimTask("o1", service.ClaimInput{AgentID: "cto"})
	if err != nil || cl.Credential == nil {
		e.t.Fatal(cl, err)
	}
	return "cto:" + cl.Credential.Secret
}

// as 用指定的 Authorization(空 = 不帶)送請求
func (e *env) as(auth, method, path, body string) (int, string) {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (e *env) do(c *client.Client, method, path, body string) (int, string) {
	e.t.Helper()
	return e.as(c.Token(), method, path, body)
}

// result 回應 {"result": …} 裡的內容
func result(t *testing.T, out string) map[string]any {
	t.Helper()
	var m struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("不是 JSON:%s", out)
	}
	return m.Result
}

func num(m map[string]any, k string) int { f, _ := m[k].(float64); return int(f) }

// noSecrets 回應不可以含這些字串(憑證本身與它的 Authorization 形式)
func noSecrets(t *testing.T, what, out string) {
	t.Helper()
	for _, s := range []string{cloudToken, dcToken, "MEDIASECRET", strings.TrimPrefix(cloudBasic, "Basic ")} {
		if strings.Contains(out, s) {
			t.Fatalf("%s:回應含有機密 %q:%s", what, s, out)
		}
	}
}

// setup 管理員存好網址與憑證(經過驗證)
func (e *env) setup(base, method, token string) {
	e.t.Helper()
	code, out := e.do(e.boss, "POST", o1+"/settings", `{"baseUrl":"`+base+`","email":"`+cloudEmail+`"}`)
	if code != 200 {
		e.t.Fatalf("設定網址:%d %s", code, out)
	}
	code, out = e.do(e.boss, "POST", credPath, `{"method":"`+method+`","token":"`+token+`"}`)
	if code != 200 {
		e.t.Fatalf("存憑證:%d %s", code, out)
	}
	noSecrets(e.t, "存憑證", out)
}

func (e *env) advance(d time.Duration) { e.now = e.now.Add(d) }

func (e *env) issuesByLink() map[string]model.Issue {
	e.t.Helper()
	list, err := e.boss.ListIssues("o1")
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]model.Issue{}
	for _, i := range list {
		out[i.Link] = i
	}
	return out
}
