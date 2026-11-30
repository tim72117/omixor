package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"omixor-voice-agent/internal/pipeline"
)

func TestSettingsPermsAtomicAndEnvRoot(t *testing.T) {
	t.Setenv("OMIXOR_VOICE_AGENT_DIR", filepath.Join(t.TempDir(), "env", "x"))
	d, err := Open()
	if err != nil || filepath.Base(d.Root) != "x" {
		t.Fatalf("環境變數要覆寫:%v %v", d, err)
	}
	if s, err := d.LoadSettings(); err != nil || s != (Settings{}) {
		t.Fatalf("沒檔案是空的:%v %v", s, err)
	}
	want := Settings{Org: "acme", Server: "https://x.example", ShuttlePath: "/p", BatchTimeoutMinutes: 5}
	if err := d.SaveSettings(want); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.LoadSettings(); got != want {
		t.Fatalf("%v", got)
	}
	st, err := os.Stat(d.Path("settings.json"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("檔案要 0600:%v %v", st, err)
	}
	if st, _ := os.Stat(d.Root); st.Mode().Perm() != 0o700 {
		t.Fatalf("資料夾要 0700:%o", st.Mode().Perm())
	}
	if ents, _ := os.ReadDir(d.Root); len(ents) != 1 {
		t.Fatalf("不能留暫存檔:%v", ents)
	}
	var v map[string]any
	if err := ReadJSON(d.Path("nope.json"), &v); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%v", err)
	}
	if c := want.PipelineConfig([]string{"/x"}); c.Shuttle != "/p" || c.BatchTimeout != 5*time.Minute || c.Protected[0] != "/x" {
		t.Fatalf("%+v", c)
	}
}

func TestPipelineConfigCollectWaits(t *testing.T) {
	if c := (Settings{}).PipelineConfig(nil); c.CollectRetry != 0 || c.CollectMaxWait != 0 {
		t.Fatalf("沒設要留 0(用預設):%+v", c)
	}
	c := Settings{CollectRetrySeconds: 90, CollectMaxWaitSeconds: 7200}.PipelineConfig(nil)
	if c.CollectRetry != 90*time.Second || c.CollectMaxWait != 2*time.Hour {
		t.Fatalf("%+v", c)
	}
	if c := (Settings{CollectRetrySeconds: 1}).PipelineConfig(nil); c.CollectRetry != pipeline.MinCollectRetry {
		t.Fatalf("手改設定檔也要守住下限:%s", c.CollectRetry)
	}
}

func TestJobsRingKeepsLast50NewestFirst(t *testing.T) {
	d := Dir{Root: t.TempDir()}
	for i := 0; i < JobsKept+7; i++ {
		if err := d.AppendJob(pipeline.Record{ID: string(rune('a' + i%26)), DurationSeconds: i}); err != nil {
			t.Fatal(err)
		}
	}
	l := d.LoadJobs()
	if len(l) != JobsKept || l[0].DurationSeconds != JobsKept+6 || l[JobsKept-1].DurationSeconds != 7 {
		t.Fatalf("%d 筆,首 %d 尾 %d", len(l), l[0].DurationSeconds, l[len(l)-1].DurationSeconds)
	}
	if st, _ := os.Stat(d.Path("jobs.log")); st.Mode().Perm() != 0o600 {
		t.Fatalf("%o", st.Mode().Perm())
	}
}
