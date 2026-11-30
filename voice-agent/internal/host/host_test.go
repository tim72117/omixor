package host_test

import (
	"errors"
	"strings"
	"testing"

	"omixor-core/client"

	"omixor-voice-agent/internal/host"
	"omixor-voice-agent/internal/host/hosttest"
	"omixor-voice-agent/internal/pipeline"
)

func newHost(t *testing.T, token string) (*host.Server, *hosttest.Server) {
	fake, srv := hosttest.New(t)
	cl := client.New(srv.URL)
	cl.Token = func() string { return token }
	return &host.Server{Client: cl, URL: srv.URL, Org: "o1"}, fake
}

func TestNextAndReport(t *testing.T) {
	h, fake := newHost(t, "tok-123")
	if j, err := h.Next("a", []string{"batch"}); err != nil || j != nil {
		t.Fatalf("沒工作要是 nil:%v %v", j, err)
	}
	fake.Add(`{"id":"j1","kind":"collect","script":"web/src/content/live/a.voice.json","options":{"all":true},"lease":90}`)
	j, err := h.Next("a", []string{"batch"})
	if err != nil || j == nil || j.ID != "j1" || j.Kind != "collect" || j.Lease != 90 || string(j.Options) != `{"all":true}` {
		t.Fatalf("%+v %v", j, err)
	}
	if err := h.Report("j1", pipeline.Report{State: "running"}); err != nil {
		t.Fatal(err)
	}
	if who, err := h.Whoami(); err != nil || who != "me@example.com" {
		t.Fatalf("%q %v", who, err)
	}
	if !strings.Contains(fake.CallLog(), "POST /api/orgs/o1/integrations/voice/agent/jobs/j1/report") {
		t.Fatal(fake.CallLog())
	}
}

func TestReport409IsLeaseLost(t *testing.T) {
	h, fake := newHost(t, "tok-123")
	fake.Lost["j1"] = true
	if err := h.Report("j1", pipeline.Report{State: "running"}); !errors.Is(err, pipeline.ErrLeaseLost) {
		t.Fatalf("%v", err)
	}
	fake.Fail500 = 1
	if err := h.Report("j2", pipeline.Report{State: "running"}); err == nil || errors.Is(err, pipeline.ErrLeaseLost) {
		t.Fatalf("500 不是租約丟失:%v", err)
	}
}

func TestAuthAndGuards(t *testing.T) {
	h, _ := newHost(t, "wrong")
	if _, err := h.Next("a", nil); client.Status(err) != 401 {
		t.Fatalf("%v", err)
	}
	h, _ = newHost(t, "tok-123")
	if err := h.Report("../x", pipeline.Report{State: "running"}); err == nil {
		t.Fatal("不合法的 id 要拒絕")
	}
	big := pipeline.Report{State: "done", Result: &pipeline.Result{Files: []pipeline.File{{Path: "p", After: strings.Repeat("x", pipeline.MaxFileBytes+1)}}}}
	if err := h.Report("j1", big); err == nil || !strings.Contains(err.Error(), "單檔上限") {
		t.Fatalf("%v", err)
	}
	huge := pipeline.Report{State: "done", Result: &pipeline.Result{Log: strings.Repeat("x", pipeline.MaxBodyBytes+1)}}
	if err := h.Report("j1", huge); err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("%v", err)
	}
	var files []pipeline.File
	for i := 0; i <= pipeline.MaxFiles; i++ {
		files = append(files, pipeline.File{Path: "p"})
	}
	if err := h.Report("j1", pipeline.Report{State: "done", Result: &pipeline.Result{Files: files}}); err == nil {
		t.Fatal("超過檔案數要拒絕")
	}
	off := &host.Server{Org: "o1"}
	if _, err := off.Next("a", nil); err == nil || !strings.Contains(err.Error(), "login") {
		t.Fatalf("%v", err)
	}
	noOrg := &host.Server{Client: h.Client}
	if _, err := noOrg.Next("a", nil); err == nil {
		t.Fatal("沒組織要錯誤")
	}
}
