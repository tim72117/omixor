// Package app 是 omixor-voice-agent 的指令列:login、config、run、stop、status、log。
package app

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"omixor-core/cli"

	"omixor-voice-agent/internal/host"
	"omixor-voice-agent/internal/pipeline"
	"omixor-voice-agent/internal/store"
)

const usage = `omixor-voice-agent:在放著 shuttle 專案的這台電腦上生成旁白(雲端旁白外掛負責審閱與發佈,這裡只生成並上傳結果)

  omixor-voice-agent login [--server URL] [--gitlab|--ldap]   登入 omixor server(和 omixor CLI 同一套登入資料,已用 omixor login 登入就不用再做)
  omixor-voice-agent config                 看設定
  omixor-voice-agent config org <組織>      要照看哪個組織
  omixor-voice-agent config server <網址>   要連哪台 server(預設用登入的那台)
  omixor-voice-agent config agent-name <名稱>   代理名稱(≤60 字,預設 voice-<主機名>)
  omixor-voice-agent config shuttle <路徑>  shuttle 專案的絕對路徑(要有 package.json 與 web/src/content/live)
  omixor-voice-agent config command <npm>   npm 指令或完整路徑(預設 npm,在登入 shell 的 PATH 找);空白 = 預設
  omixor-voice-agent config bucket <名稱>   選填:試聽音檔的 GCS bucket
  omixor-voice-agent config batch-timeout|collect-timeout <分鐘>   子行程逾時(預設 30、10)
  omixor-voice-agent config collect-retry <時間>      還沒生成好時,隔多久重收(預設 5m,最少 30s)
  omixor-voice-agent config collect-max-wait <時間>   等生成結果的總上限,超過回報失敗(預設 12h)
                                            時間可寫 90s、5m、12h,只寫數字是分鐘
  omixor-voice-agent run [--org 組織] [--server URL] [--interval 10s]   前景執行,Ctrl+C 結束
  omixor-voice-agent stop                   通知正在執行的代理結束(進行中的工作回報 failed「agent stopped」)
  omixor-voice-agent status                 代理是否在跑、目前這筆、設定檢查與最近紀錄
  omixor-voice-agent log [--job ID] [--json]   最近的工作紀錄,或一筆的完整日誌

資料夾:OMIXOR_VOICE_AGENT_DIR(預設在使用者設定資料夾的 omixor-voice-agent)。設定與日誌只存在這台電腦。
Gemini、GCS 的金鑰留在 shuttle 專案自己的環境,代理不讀、不上傳。`

// Run 執行一個指令
func Run(args []string, out, errw io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(out, usage)
		return nil
	}
	cmd, rest := args[0], args[1:]
	if cmd == "login" {
		return cli.Run(append([]string{"login"}, rest...), out)
	}
	dir, err := store.Open()
	if err != nil {
		return err
	}
	e := &env{dir: dir, out: out, errw: errw}
	switch cmd {
	case "run":
		ctx, stop := signal.NotifyContext(context.Background(), stopSignals...)
		defer stop()
		return e.run(ctx, rest)
	case "stop":
		return e.stop()
	case "status":
		return e.status(rest)
	case "log":
		return e.log(rest)
	case "config":
		return e.config(rest)
	}
	return fmt.Errorf("不認識的指令 %q(omixor-voice-agent help)", cmd)
}

// Deps 測試可以換掉的東西;零值用預設
type Deps struct {
	Cmd        pipeline.Cmd
	Environ    func() []string
	PathFn     func() string
	Idle, Busy time.Duration
	Heartbeat  time.Duration
	RetryWait  time.Duration
	Offline    bool // 不連 server(測試 config、log)
}

type env struct {
	dir       store.Dir
	out, errw io.Writer
	deps      Deps
}

func (e *env) protected() []string { return pipeline.DefaultProtectedDirs(e.dir.Root) }

type common struct{ org, server string }

func (c *common) flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.StringVar(&c.org, "org", "", "組織 id")
	fs.StringVar(&c.server, "server", "", "omixor server 網址")
	return fs
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

// host 建立宿主:online 時要有登入;離線(config、log)沒登入也能用
func (e *env) host(c common, online bool) (*host.Server, store.Settings, error) {
	s, err := e.dir.LoadSettings()
	if err != nil {
		return nil, s, err
	}
	h := &host.Server{Org: firstNonEmpty(c.org, s.Org), URL: firstNonEmpty(c.server, s.Server)}
	cl, u, err := cli.Authed(h.URL)
	if err == nil {
		h.Client, h.URL = cl, u
		if cl.HTTP != nil { // 回報最多 2 MiB,慢網路下 15 秒不夠
			hc := *cl.HTTP
			hc.Timeout = 60 * time.Second
			cl.HTTP = &hc
		} else {
			cl.HTTP = &http.Client{Timeout: 60 * time.Second}
		}
	} else if online {
		return nil, s, err
	}
	return h, s, nil
}

func defaultAgentName() string {
	h, _ := os.Hostname()
	return cleanName("voice-" + h)
}

func cleanName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._- ", r) {
			b.WriteRune(r)
		}
	}
	n := strings.TrimSpace(b.String())
	if len(n) > pipeline.MaxAgentName {
		n = n[:pipeline.MaxAgentName]
	}
	if n == "" {
		n = "voice-agent"
	}
	return n
}

// ---- run / stop ----

func (e *env) run(ctx context.Context, args []string) error {
	var c common
	fs := c.flags("run")
	interval := fs.Duration("interval", pipeline.DefaultIdle, "沒有工作時查詢的間隔")
	if err := fs.Parse(args); err != nil {
		return err
	}
	h, s, err := e.host(c, true)
	if err != nil {
		return err
	}
	if h.Org == "" {
		return errors.New("還沒指定組織:omixor-voice-agent config org <組織>,或加 --org")
	}
	cfg := s.PipelineConfig(e.protected())
	if _, err := pipeline.ValidateShuttle(cfg.Shuttle, cfg.Protected); err != nil {
		return err
	}
	if st, ok := e.liveState(); ok {
		return fmt.Errorf("已有代理在執行(pid %d),要先結束:omixor-voice-agent stop", st.PID)
	}
	who, err := h.Whoami()
	if err != nil {
		return fmt.Errorf("確認登入失敗:%w", err)
	}
	name := cleanName(firstNonEmpty(s.AgentName, defaultAgentName())) // 手改設定檔也要符合協定:領工作與回報的名稱必須相同
	lv := &live{}
	ex := &pipeline.Executor{Cfg: cfg, Cmd: e.deps.Cmd, Environ: e.deps.Environ, PathFn: e.deps.PathFn,
		Logf: func(f string, a ...any) { fmt.Fprintf(e.errw, "旁白代理:"+f+"\n", a...) }}
	idle := *interval
	if e.deps.Idle > 0 {
		idle = e.deps.Idle
	}
	ag := &pipeline.Agent{Host: h, Run: ex, Name: name, Caps: []string{pipeline.KindBatch, pipeline.KindCollect},
		Idle: idle, Busy: e.deps.Busy, Heartbeat: e.deps.Heartbeat, RetryWait: e.deps.RetryWait,
		Logf:  func(f string, a ...any) { fmt.Fprintf(e.errw, "旁白代理:"+f+"\n", a...) },
		OnCur: lv.setCur, OnError: lv.setErr,
		OnRecord: func(r pipeline.Record) {
			if err := e.dir.AppendJob(r); err != nil {
				fmt.Fprintln(e.errw, "寫工作紀錄失敗:", err)
			}
		}}
	started := time.Now().UTC()
	write := func() {
		cur, lastErr := lv.snapshot()
		e.writeState(state{Current: cur, LastError: lastErr, Org: h.Org, Server: h.URL, Agent: name, StartedAt: started})
	}
	write()
	defer func() {
		var st state
		if store.ReadJSON(e.dir.Path(stateFile), &st) == nil && st.PID == os.Getpid() {
			os.Remove(e.dir.Path(stateFile))
		}
	}()
	fmt.Fprintf(e.out, "omixor-voice-agent 開始(%s,組織 %s,%s,旁白專案 %s;Ctrl+C 結束)\n", who, h.Org, h.URL, cfg.Shuttle)
	done := make(chan struct{})
	go func() { defer close(done); ag.Loop(ctx) }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	last := time.Now()
	for {
		select {
		case <-done: // 迴圈只會在 ctx 取消後結束,此時進行中的工作已經回報 agent stopped
			fmt.Fprintln(e.out, "已結束")
			return nil
		case <-tick.C:
			if lv.takeDirty() || time.Since(last) > 30*time.Second {
				write()
				last = time.Now()
			}
		}
	}
}

func (e *env) stop() error {
	st, ok := e.liveState()
	if !ok {
		fmt.Fprintln(e.out, "沒有在執行的代理")
		return nil
	}
	if err := terminate(st.PID); err != nil {
		return err
	}
	for i := 0; i < 200; i++ {
		if !pidAlive(st.PID) {
			fmt.Fprintln(e.out, "已結束")
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("已通知 pid %d 結束,但 20 秒內還沒結束(進行中的工作會先終止子行程並回報)", st.PID)
}

// ---- status / log ----

func (e *env) status(args []string) error {
	var c common
	fs := c.flags("status")
	if err := fs.Parse(args); err != nil {
		return err
	}
	h, s, err := e.host(c, false)
	if err != nil {
		return err
	}
	w := e.out
	if st, ok := e.liveState(); ok {
		fmt.Fprintf(w, "代理:執行中(pid %d,「%s」,組織 %s,%s 起)\n", st.PID, st.Agent, st.Org, st.StartedAt.Local().Format("01-02 15:04"))
		if st.Current != nil {
			fmt.Fprintf(w, "  目前這筆:%s %s %s(%s 開始)\n", st.Current.ID, st.Current.Kind, st.Current.Script, st.Current.StartedAt.Local().Format("15:04"))
		}
		if st.LastError != "" {
			fmt.Fprintf(w, "  最近的錯誤:%s\n", st.LastError)
		}
	} else {
		fmt.Fprintln(w, "代理:沒有在執行(omixor-voice-agent run)")
	}
	cfg := s.PipelineConfig(e.protected())
	if sh, err := pipeline.ValidateShuttle(cfg.Shuttle, cfg.Protected); err != nil {
		fmt.Fprintln(w, "旁白專案:", err)
	} else {
		fmt.Fprintf(w, "旁白專案:%s(npm 在 %s 執行)\n", sh.Root, sh.WorkDir)
	}
	switch {
	case h.Client == nil:
		fmt.Fprintln(w, "omixor server:還沒登入(omixor-voice-agent login)")
	case e.deps.Offline:
	default:
		if who, err := h.Whoami(); err != nil {
			fmt.Fprintf(w, "omixor server:%s,登入檢查失敗:%v\n", h.URL, err)
		} else {
			fmt.Fprintf(w, "omixor server:%s(%s,組織 %s)\n", h.URL, who, firstNonEmpty(h.Org, "未指定"))
		}
	}
	printJobs(w, e.dir.LoadJobs(), 5)
	return nil
}

func printJobs(w io.Writer, rs []pipeline.Record, n int) {
	if len(rs) == 0 {
		fmt.Fprintln(w, "還沒有工作紀錄")
		return
	}
	fmt.Fprintln(w, "最近的工作:")
	for i, r := range rs {
		if i >= n {
			break
		}
		fmt.Fprintf(w, "  %s  %s %s %s %ds 檔案 %d 音檔 %d  id=%s  %s\n", r.StartedAt.Local().Format("01-02 15:04"), r.Kind, r.Script, r.Outcome, r.DurationSeconds, r.Files, r.Audio, r.ID, oneLine(r.Message, 120))
	}
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func (e *env) log(args []string) error {
	fs := flag.NewFlagSet("log", flag.ContinueOnError)
	job := fs.String("job", "", "工作 id")
	asJSON := fs.Bool("json", false, "輸出 JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rs := e.dir.LoadJobs()
	if *job == "" {
		if *asJSON {
			return writeJSON(e.out, rs)
		}
		printJobs(e.out, rs, store.JobsKept)
		return nil
	}
	for _, r := range rs {
		if r.ID == *job {
			if *asJSON {
				return writeJSON(e.out, r)
			}
			fmt.Fprintf(e.out, "%s %s %s 結果 %s(%ds,檔案 %d、音檔 %d)\n%s\n\n%s\n", r.ID, r.Kind, r.Script, r.Outcome, r.DurationSeconds, r.Files, r.Audio, r.Message, r.Log)
			return nil
		}
	}
	return errors.New("找不到這筆工作紀錄(只留最近 50 筆)")
}

// ---- config ----

var orgRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
var cmdRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)

func (e *env) config(args []string) error {
	if len(args) == 0 {
		return e.showConfig()
	}
	s, err := e.dir.LoadSettings()
	if err != nil {
		return err
	}
	sub, rest := args[0], args[1:]
	val := ""
	if len(rest) > 0 {
		val = strings.TrimSpace(strings.Join(rest, " "))
	}
	if val == "" && sub != "command" && sub != "bucket" && sub != "server" {
		return fmt.Errorf("config %s 要給值", sub)
	}
	switch sub {
	case "org":
		if !orgRe.MatchString(val) {
			return fmt.Errorf("組織 id 不合法:%q", val)
		}
		s.Org = val
	case "server":
		if val != "" {
			u, err := url.Parse(val)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return fmt.Errorf("server 網址不合法:%q", val)
			}
		}
		s.Server = strings.TrimRight(val, "/")
	case "agent-name":
		if len(val) > pipeline.MaxAgentName || cleanName(val) != val {
			return fmt.Errorf("代理名稱只能用字母、數字、空白與 ._-,最多 %d 字", pipeline.MaxAgentName)
		}
		s.AgentName = val
	case "shuttle":
		if !filepath.IsAbs(val) {
			return fmt.Errorf("旁白專案路徑要是絕對路徑:%q", val)
		}
		if _, err := pipeline.ValidateShuttle(val, e.protected()); err != nil {
			return err
		}
		s.ShuttlePath = filepath.Clean(val)
	case "command":
		if err := checkCommand(val); err != nil {
			return err
		}
		s.NPMCommand = val
	case "bucket":
		if val != "" && !pipeline.ValidBucket(val) {
			return fmt.Errorf("bucket 名稱不合法:%q", val)
		}
		s.Bucket = val
	case "batch-timeout", "collect-timeout":
		n, err := strconv.Atoi(val)
		if err != nil || n < 1 || n > 480 {
			return errors.New("逾時要是 1 到 480 分鐘")
		}
		if sub == "batch-timeout" {
			s.BatchTimeoutMinutes = n
		} else {
			s.CollectTimeoutMinutes = n
		}
	case "collect-retry":
		n, err := parseWait(val, pipeline.MinCollectRetry, 24*time.Hour)
		if err != nil {
			return err
		}
		s.CollectRetrySeconds = n
	case "collect-max-wait":
		n, err := parseWait(val, time.Minute, 7*24*time.Hour)
		if err != nil {
			return err
		}
		s.CollectMaxWaitSeconds = n
	default:
		return fmt.Errorf("不認識的 config 子指令 %q", sub)
	}
	if err := e.dir.SaveSettings(s); err != nil {
		return err
	}
	fmt.Fprintf(e.out, "已設定 %s = %s\n", sub, firstNonEmpty(val, "(預設)"))
	return nil
}

// parseWait 解析等待時間(90s、5m、12h;只有數字是分鐘),回傳秒數;超出範圍拒絕
func parseWait(v string, lo, hi time.Duration) (int, error) {
	if _, err := strconv.Atoi(v); err == nil {
		v += "m"
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < lo || d > hi {
		return 0, fmt.Errorf("時間要在 %s 到 %s 之間(例如 90s、5m、12h)", lo, hi)
	}
	return int(d / time.Second), nil
}

// checkCommand npm 指令:只給名稱(在 PATH 找),或指向存在檔案的絕對路徑;不接受帶參數或相對路徑
func checkCommand(v string) error {
	if v == "" {
		return nil
	}
	if filepath.IsAbs(v) {
		if st, err := os.Stat(v); err != nil || st.IsDir() {
			return fmt.Errorf("找不到指令檔 %q", v)
		}
		return nil
	}
	if !cmdRe.MatchString(v) {
		return fmt.Errorf("指令只能是名稱(例如 npm)或完整路徑,不接受參數或相對路徑:%q", v)
	}
	return nil
}

func (e *env) showConfig() error {
	s, err := e.dir.LoadSettings()
	if err != nil {
		return err
	}
	cfg := s.PipelineConfig(nil)
	fmt.Fprintf(e.out, "資料夾:%s\nserver:%s\n組織:%s\n代理名稱:%s\n旁白專案:%s\nnpm 指令:%s\nbucket:%s\n逾時:送出批次 %d 分、收結果 %d 分\n等生成結果:每 %s 重收,最多等 %s\n",
		e.dir.Root, firstNonEmpty(s.Server, "(用登入的那台)"), firstNonEmpty(s.Org, "(未指定)"), firstNonEmpty(s.AgentName, defaultAgentName()+"(預設)"),
		firstNonEmpty(s.ShuttlePath, "(未設定)"), firstNonEmpty(s.NPMCommand, "npm"), firstNonEmpty(s.Bucket, "(未設定)"),
		int(orMin(s.BatchTimeoutMinutes, pipeline.DefaultBatchTimeout)), int(orMin(s.CollectTimeoutMinutes, pipeline.DefaultCollectTimeout)),
		cmp.Or(cfg.CollectRetry, pipeline.DefaultCollectRetry), cmp.Or(cfg.CollectMaxWait, pipeline.DefaultCollectMaxWait))
	return nil
}

func orMin(n int, def time.Duration) float64 {
	if n > 0 {
		return float64(n)
	}
	return def.Minutes()
}
