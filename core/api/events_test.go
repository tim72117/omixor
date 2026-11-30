package api_test

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"omixor-core/api"
	"omixor-core/evoleap/evoleaptest"
	"omixor-core/model"
	"omixor-core/service"
	"omixor-core/storetest"
)

// 即時更新:成員收得到「有變更」(不帶內容);不是成員連不上;身分失效時連線關掉。
func TestEventsStream(t *testing.T) {
	st := storetest.New(t)
	svc := &service.Service{Store: st, Evoleap: evoleaptest.Me(t).URL, Bootstrap: "boss@example.com", TTL: time.Hour, LoginPerIP: 1000, LoginTotal: 1000}
	a := api.New(svc)
	a.EventTiming = api.EventTiming{Interval: 20 * time.Millisecond, Heartbeat: time.Hour, Lifetime: 5 * time.Second}
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close)
	e := &env{t: t, srv: srv, st: st, svc: svc}

	boss := e.login("evo-boss")
	if _, err := boss.CreateOrg("o1", "組織一"); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	open := func(org, token string) *http.Response {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/orgs/"+org+"/events", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Body.Close() })
		return r
	}
	if r := open("o1", "omx_wrong"); r.StatusCode != 401 {
		t.Fatal("沒登入 401", r.StatusCode)
	}

	r := open("o1", boss.Token())
	if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatal(r.StatusCode, r.Header)
	}
	lines := bufio.NewScanner(r.Body)
	next := func(want string) {
		t.Helper()
		for lines.Scan() {
			if id, ok := strings.CutPrefix(lines.Text(), "id: "); ok && (len(id) != 24 || strings.Contains(id, ".")) {
				t.Fatal("事件 id 要是不透明的值(不能帶出流水號與訊息時間):", id)
			}
			if l := lines.Text(); strings.HasPrefix(l, "data:") && l != "data: {}" {
				t.Fatal("事件不能帶內容:", l)
			} else if l == "event: "+want {
				return
			}
		}
		t.Fatal("沒有收到", want, lines.Err())
	}
	next("ready")
	if _, err := boss.PostActivity("o1", activityInput("變更")); err != nil {
		t.Fatal(err)
	}
	next("change")
	if err := boss.Logout(); err != nil {
		t.Fatal(err)
	}
	next("end")
}

func activityInput(text string) model.ActivityInput { return model.ActivityInput{Text: text} }
