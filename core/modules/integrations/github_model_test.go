package integrations

import (
	"encoding/json"
	"testing"
	"time"

	"omixor-core/model"
)

func ghObj(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func ghStrp(s string) *string { return &s }

func TestGHParseRepoPullChecksRun(t *testing.T) {
	repo := GHParseRepo(ghObj(t, `{"full_name":"a/b","description":null,"default_branch":"main","private":true,"open_issues_count":4,"stargazers_count":9,"pushed_at":"2026-11-10T17:16:49.123Z","html_url":"https://github.com/a/b"}`))
	if repo.ID != "a/b" || repo.Description != "" || !repo.IsPrivate || repo.OpenIssues != 4 || repo.Stars != 9 || repo.PushedAt == nil || repo.PushedAt.Hour() != 17 {
		t.Fatalf("%+v", repo)
	}
	pull := GHParsePull(ghObj(t, `{"number":3,"title":"t","draft":true,"user":{"login":"u"},"head":{"ref":"f","sha":"s1"},"base":{"ref":"main"},
		"labels":[{"name":"x"},{"name":"y"}],"requested_reviewers":[{"login":"r"}],"created_at":"bad-date","updated_at":"2026-11-10T10:00:00Z"}`), "a/b")
	if pull.Number != 3 || !pull.Draft || pull.Author != "u" || pull.Branch != "f" || pull.Base != "main" || pull.HeadSHA != "s1" ||
		len(pull.Labels) != 2 || pull.Reviewers[0] != "r" || pull.CreatedAt != nil || pull.UpdatedAt == nil || pull.Repo != "a/b" {
		t.Fatalf("%+v", pull)
	}
	// 空物件不 panic,切片欄位是空陣列(JSON 不是 null)
	if p := GHParsePull(map[string]any{}, "a/b"); p.Labels == nil || p.Reviewers == nil || p.Number != 0 {
		t.Fatalf("%+v", p)
	}
	c := GHParseChecks(ghObj(t, `{"check_runs":[{"status":"completed","conclusion":"success"},{"status":"completed","conclusion":"neutral"},
		{"status":"completed","conclusion":"skipped"},{"status":"completed","conclusion":"timed_out"},{"status":"queued"}]}`))
	if c != (GHChecks{Total: 5, Success: 2, Skipped: 1, Failure: 1, Pending: 1}) || c.State() != "failure" {
		t.Fatalf("%+v", c)
	}
	for in, want := range map[string]string{`{"check_runs":[]}`: "none", `{"check_runs":[{"status":"queued"}]}`: "pending", `{"check_runs":[{"status":"completed","conclusion":"success"}]}`: "success"} {
		if got := GHParseChecks(ghObj(t, in)).State(); got != want {
			t.Errorf("%s → %s", in, got)
		}
	}
	run := GHParseRun(ghObj(t, `{"id":5,"name":"CI","display_title":"","head_commit":{"message":"fix"},"head_branch":"m","event":"push","status":"completed","conclusion":"failure",
		"run_attempt":0,"created_at":"2026-11-10T16:00:00Z","run_started_at":"2026-11-10T16:00:10Z","updated_at":"2026-11-10T16:01:10Z"}`), "a/b")
	if run.Title != "fix" || run.Attempt != 1 || run.Workflow != "CI" || !run.IsFailure() || run.IsRunning() {
		t.Fatalf("%+v", run)
	}
	if d, ok := run.Duration(); !ok || d != 60 {
		t.Fatalf("%v %v", d, ok)
	}
	job := GHParseJob(ghObj(t, `{"id":9,"name":"j","status":"completed","conclusion":"failure","steps":[{"number":1,"name":"s","status":"completed","conclusion":null}]}`))
	if job.ID != 9 || len(job.Steps) != 1 || job.Steps[0].Conclusion != nil || job.Steps[0].Name != "s" {
		t.Fatalf("%+v", job)
	}
	if f := GHParseFile(ghObj(t, `{"filename":"x.go","status":"added","additions":3,"deletions":1}`)); f != (GHFile{Filename: "x.go", Status: "added", Additions: 3, Deletions: 1}) {
		t.Fatalf("%+v", f)
	}
}

func TestGHRunStateAndDerived(t *testing.T) {
	at := func(s string) *model.Time { x, _ := time.Parse(time.RFC3339, s); return &model.Time{Time: x} }
	cases := []struct {
		r    GHRun
		want string
	}{
		{GHRun{Status: "queued"}, "queued"},
		{GHRun{Status: "waiting"}, "queued"},
		{GHRun{Status: "in_progress"}, "running"},
		{GHRun{Status: "completed", Conclusion: ghStrp("success")}, "success"},
		{GHRun{Status: "completed", Conclusion: ghStrp("timed_out")}, "timed_out"},
		{GHRun{Status: "completed"}, "completed"},
	}
	for _, c := range cases {
		if got := c.r.StateName(); got != c.want {
			t.Errorf("%+v → %s,要 %s", c.r, got, c.want)
		}
	}
	for _, c := range []string{"failure", "timed_out", "startup_failure"} {
		if !(GHRun{Status: "completed", Conclusion: ghStrp(c)}).IsFailure() {
			t.Errorf("%s 是失敗", c)
		}
	}
	if (GHRun{Status: "completed", Conclusion: ghStrp("cancelled")}).IsFailure() {
		t.Error("cancelled 不是失敗")
	}
	r := ghWithDerived(GHRun{Status: "completed", Conclusion: ghStrp("success"), CreatedAt: at("2026-01-01T00:00:00Z"), UpdatedAt: at("2026-01-01T00:02:00Z")})
	if r.State != "success" || r.DurationSeconds == nil || *r.DurationSeconds != 120 {
		t.Fatalf("%+v", r)
	}
	if r := ghWithDerived(GHRun{Status: "in_progress"}); r.DurationSeconds != nil || r.State != "running" {
		t.Fatalf("%+v", r)
	}
}

func TestGHFailedSteps(t *testing.T) {
	jobs := []GHJob{
		{Name: "ok", Status: "completed", Conclusion: ghStrp("success"), Steps: []GHStep{{Name: "a", Status: "completed", Conclusion: ghStrp("success")}}},
		{Name: "bad", Status: "completed", Conclusion: ghStrp("failure"), Steps: []GHStep{
			{Name: "a", Status: "completed", Conclusion: ghStrp("success")}, {Name: "b", Status: "completed", Conclusion: ghStrp("failure")},
			{Name: "c", Status: "completed", Conclusion: ghStrp("skipped")}}},
		{Name: "running", Status: "in_progress"},
	}
	got := ghFailedSteps(jobs)
	if len(got) != 1 || got[0] != "bad › b" {
		t.Fatalf("%v", got)
	}
}

func TestGHRepoArg(t *testing.T) {
	tracked := []string{"tim72117/evoleap", "a/b"}
	for in, want := range map[string]string{"tim72117/evoleap": "tim72117/evoleap", " https://github.com/TIM72117/evoleap.git ": "tim72117/evoleap",
		"git@github.com:A/B.git": "a/b"} {
		got, err := ghRepoArg(tracked, in)
		if err != nil || got != want {
			t.Errorf("%q → %q %v", in, got, err)
		}
	}
	for in, want := range map[string]int{"evoleap": 400, "a/b/c": 400, "a/b?x=1": 400, "": 400, "x/y": 403} {
		if _, err := ghRepoArg(tracked, in); ghCode(err) != want {
			t.Errorf("%q → %v,要 %d", in, err, want)
		}
	}
}

func TestGHLogTail(t *testing.T) {
	if got := ghLogTail("a\nb\nc\n", 2, ""); got != "b\nc" {
		t.Fatalf("%q", got)
	}
	if got := ghLogTail("only", 5, ""); got != "only" {
		t.Fatalf("%q", got)
	}
	if got := ghLogTail("x secret-value-123 y", 5, "secret-value-123"); got != "x [masked] y" {
		t.Fatalf("%q", got)
	}
}
