// Package app 是 omixor-runner 的指令列:login、run、stop、status、log、config。
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"omixor-core/cli"

	"omixor-runner/internal/host"
	"omixor-runner/internal/runner"
	"omixor-runner/internal/store"
)

// syncEvery 回報狀態、收網頁指令的間隔(server 一分鐘沒收到就當離線)
const syncEvery = 10 * time.Second

const usage = `omixor-runner:在這台電腦上替虛擬角色自動執行任務(用 Claude Code,不是跑在伺服器上)

  omixor-runner login [--server URL] [--gitlab|--ldap]  登入 omixor server(和 omixor CLI 同一套登入資料,已用 omixor login 登入就不用再做)
  omixor-runner config                    看 runner 設定與各角色的自動執行設定
  omixor-runner config org <組織>         要照看哪個組織(也可以 run --org 暫時指定)
  omixor-runner config server <網址>      要連哪台 server(預設用登入的那台);config endpoint <網址> 改角色端點
  omixor-runner config remote on|off      允許網頁讓這台開始執行、修改角色的自動執行/模型/推論強度/逾時(預設關;網頁的暫停、停止不受限)
  omixor-runner config logs on|off        執行紀錄要不要附日誌送給 server(預設 on;off 時日誌文字完全不離開這台,只送摘要;網頁改不了)
  omixor-runner config agent <角色> [--auto on|off] [--model M] [--effort E] [--workdir DIR] [--allow-bash on|off] [--timeout 分鐘]
  omixor-runner run [--org 組織] [--server URL] [--interval 15s]   前景執行,Ctrl+C 結束
  omixor-runner approve <角色> [--yes]    核可角色目前的定義(有工作資料夾或 Bash 的角色要核可過才自動執行;定義改過要重做)
  omixor-runner start <任務> [--yes]      開始一個「等擁有者開始」的任務(只這一次;看過內容後同意)
  omixor-runner stop                      通知正在執行的 runner 結束
  omixor-runner status                    runner 是否在跑、目前這筆、claude 狀態、角色設定與最近紀錄
  omixor-runner log [--task T-1 | --run <runId>] [--json]   最近的執行紀錄,或一筆的完整日誌

資料夾:OMIXOR_RUNNER_DIR(預設在使用者設定資料夾的 omixor-runner)。設定存在這台電腦;角色設定(擁有者與組織管理員看得到)與執行紀錄的尾段(已遮蔽機密;config logs off 可關)會回報給 server。`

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
	case "approve":
		return e.approve(rest)
	case "start":
		return e.start(rest)
	}
	return fmt.Errorf("不認識的指令 %q(omixor-runner help)", cmd)
}

type env struct {
	dir       store.Dir
	out, errw io.Writer
	deps      runner.Deps // 測試換掉 claude 與間隔;零值用預設
	in        io.Reader   // 確認問題的輸入;nil = 標準輸入
}

func (e *env) input() io.Reader {
	if e.in != nil {
		return e.in
	}
	return os.Stdin
}

// common 各指令共用的 --org、--server
type common struct{ org, server string }

func (c *common) flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.StringVar(&c.org, "org", "", "組織 id")
	fs.StringVar(&c.server, "server", "", "omixor server 網址")
	return fs
}

// host 建立宿主:online 時要有登入;離線(config、log)沒登入也能用
func (e *env) host(c common, online bool) (*host.Server, store.Settings, error) {
	s, err := e.dir.LoadSettings()
	if err != nil {
		return nil, s, err
	}
	h := &host.Server{Dir: e.dir, Org: firstNonEmpty(c.org, s.Org), Endpoint: s.Endpoint, URL: firstNonEmpty(c.server, s.Server),
		Logf: func(format string, args ...any) { fmt.Fprintf(e.errw, "角色自動執行:"+format+"\n", args...) }}
	cl, url, err := cli.Authed(h.URL)
	if err == nil {
		h.Client, h.URL = cl, url
	} else if online {
		return nil, s, err
	}
	return h, s, nil
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

func needOrg(h *host.Server) error {
	if h.Org == "" {
		return errors.New("還沒指定組織:omixor-runner config org <組織>,或加 --org")
	}
	return nil
}

// ---- run / stop ----

func (e *env) run(ctx context.Context, args []string) error {
	var c common
	fs := c.flags("run")
	interval := fs.Duration("interval", 15*time.Second, "檢查待領取任務的間隔")
	if err := fs.Parse(args); err != nil {
		return err
	}
	h, _, err := e.host(c, true)
	if err != nil {
		return err
	}
	if err := needOrg(h); err != nil {
		return err
	}
	if st, ok := e.liveState(); ok {
		return fmt.Errorf("已有 runner 在執行(pid %d),要先結束:omixor-runner stop", st.PID)
	}
	deps := e.deps
	if deps.Interval == 0 {
		deps.Interval = *interval
	}
	r := runner.New(h, deps)
	started := time.Now()
	write := func() { e.writeState(r, h, started) }
	write()
	defer os.Remove(e.dir.Path(stateFile))
	fmt.Fprintf(e.out, "omixor-runner 開始(組織 %s,%s;Ctrl+C 結束)\n", h.Org, h.URL)
	r.Start(ctx)
	synced := make(chan struct{})
	go func() {
		defer close(synced)
		r.RunSync(ctx, h.Org, syncEvery)
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			r.Shutdown()
			<-synced
			r.Wait()
			if err := r.Flush(h.Org); err != nil {
				fmt.Fprintln(e.errw, "最後的紀錄沒送到 server:", err)
			}
			fmt.Fprintln(e.out, "已結束")
			return nil
		case <-tick.C:
			if h.TakeDirty() || time.Since(last) > 30*time.Second {
				write()
				last = time.Now()
			}
		}
	}
}

func (e *env) stop() error {
	st, ok := e.liveState()
	if !ok {
		fmt.Fprintln(e.out, "沒有在執行的 runner")
		return nil
	}
	if err := terminate(st.PID); err != nil {
		return err
	}
	for i := 0; i < 100; i++ {
		if !pidAlive(st.PID) {
			fmt.Fprintln(e.out, "已結束")
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("已通知 pid %d 結束,但 10 秒內還沒結束(進行中的任務會先收尾)", st.PID)
}

// ---- status / log ----

func (e *env) status(args []string) error {
	var c common
	fs := c.flags("status")
	if err := fs.Parse(args); err != nil {
		return err
	}
	h, _, err := e.host(c, false)
	if err != nil {
		return err
	}
	w := e.out
	if st, ok := e.liveState(); ok {
		fmt.Fprintf(w, "runner:執行中(pid %d,組織 %s,%s 起)\n", st.PID, st.Org, st.StartedAt.Local().Format("01-02 15:04"))
		if st.Current != nil {
			fmt.Fprintf(w, "  目前這筆:%s「%s」(角色 %s,%s 開始)\n", st.Current.TaskID, st.Current.Title, st.Current.AgentName, st.Current.StartedAt.Local().Format("15:04"))
		}
		if st.Paused {
			fmt.Fprintln(w, "  已從網頁暫停,不自動領取(重新執行 omixor-runner run 即解除)")
		}
		if st.LastError != "" {
			fmt.Fprintf(w, "  最近的錯誤:%s\n", st.LastError)
		}
	} else {
		fmt.Fprintln(w, "runner:沒有在執行(omixor-runner run)")
	}
	r := runner.New(h, e.deps)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	bin, ok, hint := r.LoginStatus(ctx)
	switch {
	case bin == "":
		fmt.Fprintln(w, "claude:"+hint)
	case ok:
		fmt.Fprintln(w, "claude:已登入("+bin+")")
	default:
		fmt.Fprintln(w, "claude:"+hint)
	}
	if h.Client == nil {
		fmt.Fprintln(w, "omixor server:還沒登入(omixor-runner login)")
	} else {
		fmt.Fprintf(w, "omixor server:%s(組織 %s)\n", h.URL, firstNonEmpty(h.Org, "未指定"))
	}
	if h.Org == "" {
		return nil
	}
	if h.Client != nil && !h.FeatureEnabled(h.Org) {
		fmt.Fprintln(w, "注意:這個組織的系統設定關閉了「自動執行」(或讀不到設定),runner 不會領新任務")
	}
	cfg, err := r.LoadConfig(h.Org)
	if err != nil {
		return err
	}
	fmt.Fprintln(w, "角色設定:")
	for _, g := range h.Agents(h.Org) {
		fmt.Fprintf(w, "  %s(%s)%s\n", g.Name, g.ID, describe(cfg.Agents[g.ID], !g.Active))
		delete(cfg.Agents, g.ID)
	}
	for id, c := range cfg.Agents { // 伺服器沒列(離線或角色已刪)的也列出來
		fmt.Fprintf(w, "  %s%s\n", id, describe(c, false))
	}
	if h.Client != nil {
		e.printHeld(ctx, r, h.Org)
	}
	printRuns(w, r.History(h.Org), 5)
	return nil
}

func describe(c runner.Config, inactive bool) string {
	s := "  手動"
	if c.AutoRun {
		s = "  自動"
	}
	if c.Model != "" {
		s += " · " + c.Model
	}
	if c.Workdir != "" {
		s += " · " + c.Workdir
	}
	if inactive {
		s += " · 停用"
	}
	return s
}

func printRuns(w io.Writer, rs []runner.Record, n int) {
	if len(rs) == 0 {
		fmt.Fprintln(w, "還沒有執行紀錄")
		return
	}
	fmt.Fprintln(w, "最近的執行:")
	for i, r := range rs {
		if i >= n {
			break
		}
		extra := ""
		if r.Error != "" {
			extra = " " + r.Error
		}
		fmt.Fprintf(w, "  %s  %s「%s」 %s %ds $%.2f  run=%s%s\n", r.StartedAt.Local().Format("01-02 15:04"), r.TaskID, r.Title, r.Outcome, r.DurationSeconds, r.CostUSD, r.RunID, extra)
	}
}

func (e *env) log(args []string) error {
	var c common
	fs := c.flags("log")
	task := fs.String("task", "", "任務 id(取最近一筆)")
	run := fs.String("run", "", "執行 id(runId)")
	asJSON := fs.Bool("json", false, "輸出 JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	h, _, err := e.host(c, false)
	if err != nil {
		return err
	}
	if err := needOrg(h); err != nil {
		return err
	}
	r := runner.New(h, e.deps)
	if *task == "" && *run == "" {
		rs := r.History(h.Org)
		if *asJSON {
			return writeJSON(e.out, rs)
		}
		printRuns(e.out, rs, 20)
		return nil
	}
	l, err := r.Log(h.Org, *task, *run)
	if err != nil {
		return err
	}
	if l == nil {
		return errors.New("找不到這筆執行日誌")
	}
	if *asJSON {
		return writeJSON(e.out, l)
	}
	fmt.Fprintf(e.out, "%s %s「%s」 角色 %s 結果 %s(回報者 %s,工具呼叫 %d、伺服器確認 %d,MCP %s)\n", l.RunID, l.TaskID, l.Title, l.AgentName, l.Outcome, l.ReportedBy, l.ToolCalls, l.ServerCalls, l.MCPStatus)
	if l.Error != "" {
		fmt.Fprintln(e.out, "錯誤:", l.Error)
	}
	for _, en := range l.Entries {
		fmt.Fprintf(e.out, "%s  %-12s %s %s %s %s\n", en.At.Local().Format("15:04:05"), en.Kind, en.Tool, en.Status, en.Args, strings.ReplaceAll(en.Text, "\n", " "))
	}
	if l.Truncated {
		fmt.Fprintln(e.out, "(項目超過上限,後面的被丟掉)")
	}
	return nil
}

// ---- config ----

func (e *env) config(args []string) error {
	var c common
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fs := c.flags("config")
		if err := fs.Parse(args); err != nil {
			return err
		}
		return e.showConfig(c)
	}
	s, err := e.dir.LoadSettings()
	if err != nil {
		return err
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "org", "server", "endpoint":
		v := ""
		if len(rest) > 0 {
			v = strings.TrimSpace(rest[0])
		} else if sub != "endpoint" {
			return fmt.Errorf("config %s 要給值", sub)
		}
		switch sub {
		case "org":
			s.Org = v
		case "server":
			s.Server = strings.TrimRight(v, "/")
		default:
			s.Endpoint = v
		}
		if err := e.dir.SaveSettings(s); err != nil {
			return err
		}
		fmt.Fprintf(e.out, "已設定 %s = %s\n", sub, firstNonEmpty(v, "(預設)"))
		return nil
	case "remote":
		if s.RemoteStart, err = parseOnOff("config remote", rest); err != nil {
			return err
		}
		if err := e.dir.SaveSettings(s); err != nil {
			return err
		}
		fmt.Fprintf(e.out, "已設定允許遠端啟動 = %s\n", rest[0])
		if s.RemoteStart {
			fmt.Fprintln(e.out, "擁有者可以從網頁讓這台開始執行,也可以改角色的自動執行、模型、推論強度、逾時(工作資料夾與 Bash 只能在本機改)")
		}
		return nil
	case "logs":
		on, err := parseOnOff("config logs", rest)
		if err != nil {
			return err
		}
		s.LogUploadOff = !on
		if err := e.dir.SaveSettings(s); err != nil {
			return err
		}
		fmt.Fprintf(e.out, "已設定上傳執行日誌 = %s\n", rest[0])
		if !on {
			fmt.Fprintln(e.out, "之後的回報只送摘要,日誌文字不離開這台(任務本身的結果與備註照常回報;之前已經送出的紀錄不會刪)")
		}
		return nil
	case "agent":
		return e.configAgent(s, rest)
	}
	return fmt.Errorf("不認識的 config 子指令 %q", sub)
}

// parseOnOff 開關類子指令的值:剛好一個 on 或 off
func parseOnOff(name string, args []string) (bool, error) {
	if len(args) != 1 || (args[0] != "on" && args[0] != "off") {
		return false, fmt.Errorf("%s 要是 on 或 off", name)
	}
	return args[0] == "on", nil
}

func onOffText(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

func (e *env) showConfig(c common) error {
	h, s, err := e.host(c, false)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.out, "資料夾:%s\nserver:%s\n組織:%s\n角色端點:%s\n", e.dir.Root, firstNonEmpty(s.Server, "(用登入的那台)"), firstNonEmpty(h.Org, "(未指定)"), firstNonEmpty(s.Endpoint, "(server 網址 + /mcp/agent)"))
	fmt.Fprintf(e.out, "允許遠端啟動:%s\n上傳執行日誌:%s\n", onOffText(s.RemoteStart), onOffText(!s.LogUploadOff))
	if h.Org == "" {
		return nil
	}
	cfg, err := runner.New(h, e.deps).LoadConfig(h.Org)
	if err != nil {
		return err
	}
	for id, c := range cfg.Agents {
		fmt.Fprintf(e.out, "角色 %s:自動=%v 模型=%q 推論=%q 資料夾=%q 允許Bash=%v 逾時=%d分\n", id, c.AutoRun, c.Model, c.Effort, c.Workdir, c.AllowBash, c.TimeoutMinutes)
		if c.Workdir != "" && c.ApprovedRole == "" {
			fmt.Fprintf(e.out, "  角色定義還沒核可,不會自動執行(omixor-runner approve %s)\n", id)
		}
	}
	return nil
}

func (e *env) configAgent(s store.Settings, args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New("config agent 要先給角色 id")
	}
	id := args[0]
	var c common
	fs := c.flags("config agent")
	auto := fs.String("auto", "", "on|off")
	model := fs.String("model", "", "模型(空字串 = CLI 預設)")
	effort := fs.String("effort", "", "推論強度 "+strings.Join(runner.Efforts, "|"))
	workdir := fs.String("workdir", "", "工作資料夾(絕對路徑;空字串 = 不給檔案工具)")
	bash := fs.String("allow-bash", "", "on|off(要有工作資料夾)")
	timeout := fs.Int("timeout", 0, "逾時(分鐘)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	h, _, err := e.host(c, false)
	if err != nil {
		return err
	}
	if err := needOrg(h); err != nil {
		return err
	}
	r := runner.New(h, e.deps)
	cfg, err := r.LoadConfig(h.Org)
	if err != nil {
		return err
	}
	cur := cfg.Agents[id]
	var bad error
	onOff := func(name, v string, dst *bool) {
		switch v {
		case "on":
			*dst = true
		case "off":
			*dst = false
		default:
			bad = fmt.Errorf("--%s 要是 on 或 off", name)
		}
	}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "auto":
			onOff("auto", *auto, &cur.AutoRun)
		case "allow-bash":
			onOff("allow-bash", *bash, &cur.AllowBash)
		case "model":
			cur.Model = *model
		case "effort":
			cur.Effort = *effort
		case "workdir":
			cur.Workdir = *workdir
		case "timeout":
			cur.TimeoutMinutes = *timeout
		}
	})
	if bad != nil {
		return bad
	}
	// 沒有工作資料夾時 SaveConfig 會關掉 Bash:明講,不能默默丟掉
	noWorkdir := strings.TrimSpace(cur.Workdir) == ""
	if noWorkdir && *bash == "on" {
		return errors.New("--allow-bash on 要有工作資料夾,沒有儲存任何變更;請一起給 --workdir <絕對路徑>")
	}
	hadBash := cur.AllowBash
	saved, err := r.SaveConfig(h.Org, id, cur)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.out, "已存角色 %s:%s\n", id, strings.TrimSpace(describe(saved, false)))
	if noWorkdir && hadBash && *bash != "off" {
		fmt.Fprintln(e.out, "注意:沒有工作資料夾,已一併關閉允許 Bash")
	}
	if saved.Workdir != "" {
		fmt.Fprintf(e.out, "這個角色能碰檔案:只自動執行出自你的任務,而且角色定義要核可過(omixor-runner approve %s)\n", id)
	}
	return nil
}
