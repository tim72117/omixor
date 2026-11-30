package voice_test

import (
	"testing"

	"omixor-core/service"
)

// 功能關掉時 REST 也不能建立或重跑工作、代理領不到;查看與取消照常(和 MCP 的門檻一致)
func TestRESTFeatureGate(t *testing.T) {
	e, boss, _ := newEnv(t)
	queued := e.enqueue(boss, "batch", script1)
	failed := e.enqueue(boss, "batch", script2)
	if _, err := e.st.ModuleDB().Exec(t.Context(), `update omixor_voice_jobs set state = 'failed' where id = $1`, failed); err != nil {
		t.Fatal(err)
	}
	if _, err := boss.SaveSystemSettings("o1", service.SystemSettingsInput{Features: map[string]bool{"pipelines.voice": false}}); err != nil {
		t.Fatal(err)
	}
	code, out := e.as(boss, "POST", o1+"jobs", `{"kind":"batch","script":"`+script1+`"}`)
	e.want(403, code, out, "關掉後送出")
	code, out = e.as(boss, "POST", o1+"jobs/"+failed+"/retry", "")
	e.want(403, code, out, "關掉後重試")
	if j := e.next(boss, "a1"); j != nil {
		t.Fatalf("關掉後代理不該領到工作:%v", j)
	}
	code, out = e.as(boss, "GET", o1+"jobs", "")
	e.want(200, code, out, "關掉後看清單")
	if n := len(resultList(t, out)); n != 2 {
		t.Fatalf("不該多出工作:%s", out)
	}
	code, out = e.as(boss, "POST", o1+"jobs/"+queued+"/cancel", "")
	e.want(200, code, out, "關掉後取消")
}

// 功能關掉時,待審核的工作不能發佈(不寫網站);打開後照常
func TestPublishFeatureGate(t *testing.T) {
	e, boss, _ := newEnv(t)
	e.setup(boss)
	id := e.doneJob(boss, script1, voiceFile(script1, 1, ""))
	toggle := func(on bool) {
		t.Helper()
		if _, err := boss.SaveSystemSettings("o1", service.SystemSettingsInput{Features: map[string]bool{"pipelines.voice": on}}); err != nil {
			t.Fatal(err)
		}
	}
	toggle(false)
	web := e.web(boss)
	code, out := e.browser(web, "POST", e.publishPath(id), `{"confirm":true}`)
	e.want(403, code, out, "關掉後發佈")
	if e.site.putCount() != 0 {
		t.Fatal("功能關掉不該寫網站")
	}
	toggle(true)
	code, out = e.browser(web, "POST", e.publishPath(id), `{"confirm":true}`)
	e.want(200, code, out, "打開後發佈")
}
