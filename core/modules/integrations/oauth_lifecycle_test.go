package integrations_test

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"omixor-core/secretbox"
)

// 授權的收尾:兩個組織共用同一個授權時不撤銷、刪組織要撤銷、換新後重查唯讀、存不進去的權杖要撤銷

func oaRevokeCall(kind string) string {
	if kind == "github" {
		return "DELETE api.github.com/applications/" + oaClientIDs[kind] + "/grant"
	}
	return "POST oauth2.googleapis.com/revoke"
}

// connectOrg 在指定組織走完一次授權(同一個應用程式、同一個平台帳號)
func (e *oaEnv) connectOrg(org, kind string) {
	e.t.Helper()
	base := "/api/orgs/" + org + "/integrations/"
	code, out, _ := e.web(e.boss, "POST", base+"credentials/"+kind+"_app", appBody(kind, ""), nil)
	e.must(200, code, out, "存應用程式")
	code, out, cookies := e.web(e.boss, "POST", base+"connect/"+kind, "", nil)
	e.must(200, code, out, "開始")
	var r struct{ Result struct{ URL string } }
	if err := json.Unmarshal([]byte(out), &r); err != nil || len(cookies) != 1 {
		e.t.Fatal(out, err, cookies)
	}
	u, err := url.Parse(r.Result.URL)
	if err != nil {
		e.t.Fatal(err)
	}
	e.idp.set(func() { e.idp.challenge = u.Query().Get("code_challenge") })
	if got := e.callback(kind, url.Values{"state": {u.Query().Get("state")}, "code": {oaCode}}, cookies[0]); got != "ok" {
		e.t.Fatalf("回呼:%s", got)
	}
	code, out, _ = e.web(e.boss, "POST", base+"connect/"+kind+"/finish", "", cookies[0])
	e.must(200, code, out, "完成")
}

func (e *oaEnv) twoOrgs(kind string) {
	e.t.Helper()
	if _, err := e.boss.CreateOrg("o2", "組織二"); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.boss.SaveMember("o2", "boss@example.com", "admin"); err != nil {
		e.t.Fatal(err)
	}
	e.connectOrg("o1", kind)
	e.connectOrg("o2", kind)
}

func TestRevokeWaitsForLastOrganizationSharingGrant(t *testing.T) {
	for _, kind := range []string{"github", "gcp"} {
		for how, remove := range map[string]func(*oaEnv, string){
			"disconnect": func(e *oaEnv, org string) {
				code, out := e.call(e.boss, "POST", "/api/orgs/"+org+"/integrations/credentials/"+kind+"/delete", "")
				e.must(200, code, out, "中斷連線")
			},
			"delete organization": func(e *oaEnv, org string) {
				if err := e.boss.DeleteOrg(org); err != nil {
					e.t.Fatal(err)
				}
			},
		} {
			t.Run(kind+"/"+how, func(t *testing.T) {
				e := newOAEnv(t)
				e.twoOrgs(kind)
				remove(e, "o1")
				if n := e.idp.count(oaRevokeCall(kind)); n != 0 {
					t.Fatalf("另一個組織還在用,不能撤銷:%v", e.idp.calls)
				}
				remove(e, "o2")
				if n := e.idp.count(oaRevokeCall(kind)); n != 1 {
					t.Fatalf("最後一個要撤銷一次(%d):%v", n, e.idp.calls)
				}
			})
		}
	}
}

func TestGitHubRefreshRechecksReadOnly(t *testing.T) {
	e := newOAEnv(t)
	e.connect("github")
	e.setupRead("github")

	// 換新後查不到權限:先不能用,查得到之後恢復(不用再換新)
	e.clock.Add(int64(3 * time.Hour))
	e.idp.set(func() { e.idp.apiDown = true })
	code, out := e.read("github")
	e.must(502, code, out, "查不到權限")
	if v := e.state("github"); v.NeedsReauth {
		t.Fatalf("%+v", v)
	}
	e.idp.set(func() { e.idp.apiDown = false })
	if code, out = e.read("github"); code == 409 || code == 502 {
		t.Fatalf("恢復:%d %s", code, out)
	}
	if n := e.idp.refreshed.Load(); n != 1 {
		t.Fatalf("只換新一次:%d", n)
	}

	// 權限被改大:換新後要重新授權,新的 access token 不拿去讀資料
	e.clock.Add(int64(3 * time.Hour))
	var before int
	e.idp.set(func() { e.idp.perm = "write"; before = len(e.idp.calls) })
	code, out = e.read("github")
	e.must(409, code, out, "超過唯讀")
	if v := e.state("github"); !v.NeedsReauth {
		t.Fatalf("%+v", v)
	}
	e.read("github")
	e.idp.set(func() {
		for _, c := range e.idp.calls[before:] {
			if strings.HasPrefix(c, "GET api.github.com/") && !strings.HasPrefix(c, "GET api.github.com/user") {
				t.Errorf("不能再用這個權杖讀資料:%s", c)
			}
		}
	})
}

// failingBox 開了 fail 之後加密失敗(模擬憑證存不進去)
type failingBox struct {
	secretbox.Box
	fail *atomic.Bool
}

func (b failingBox) SealWith(plain []byte, context string) (string, error) {
	if b.fail.Load() {
		return "", errors.New("boom")
	}
	return b.Box.SealWith(plain, context)
}

func TestUnsavedAuthorizationIsRevoked(t *testing.T) {
	for kind, c := range map[string]struct {
		revoke    string
		connected bool // 這個組織已經存著同一個授權
		want      int
	}{
		"github":        {"DELETE api.github.com/applications/" + oaClientIDs["github"] + "/token", false, 1},
		"gcp":           {oaRevokeCall("gcp"), false, 1},
		"gcp/connected": {oaRevokeCall("gcp"), true, 0},
	} {
		t.Run(kind, func(t *testing.T) {
			e := newOAEnv(t)
			name, _, _ := strings.Cut(kind, "/")
			fail := &atomic.Bool{}
			e.svc.Secrets = failingBox{e.svc.Secrets, fail}
			e.saveApp(name)
			if c.connected {
				code, out := e.finishFlow(name)
				e.must(200, code, out, "先連一次")
			}
			fail.Store(true)
			code, out := e.finishFlow(name)
			e.must(500, code, out, "存不進去")
			if n := e.idp.count(c.revoke); n != c.want {
				t.Fatalf("撤銷次數 %d,要 %d:%v", n, c.want, e.idp.calls)
			}
		})
	}
}
