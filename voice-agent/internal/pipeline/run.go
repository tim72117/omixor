package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// 預設逾時:送出批次 30 分鐘(同舊版)、收結果 10 分鐘
const (
	DefaultBatchTimeout   = 30 * time.Minute
	DefaultCollectTimeout = 10 * time.Minute
	DefaultCollectRetry   = 5 * time.Minute
	DefaultCollectMaxWait = 12 * time.Hour
	MinCollectRetry       = 30 * time.Second // config 的下限(Executor 本身不限,測試用得到短的)
)

// Config 執行工作用的設定(來自 settings.json)
type Config struct {
	Shuttle        string        // 旁白專案路徑
	NPM            string        // npm 指令(空白 = npm,在 PATH 找)
	Bucket         string        // 選填:試聽音檔的 GCS bucket(輸出沒有網址時用它組網址)
	BatchTimeout   time.Duration // 0 = 預設
	CollectTimeout time.Duration
	CollectRetry   time.Duration // 還沒好時,隔多久重跑 collect;0 = 預設 5 分鐘
	CollectMaxWait time.Duration // 等結果的總上限;0 = 預設 12 小時
	Protected      []string      // 旁白專案路徑不能包住或位在這些資料夾
}

// Executor 把一個工作在本機做完,回傳要送出的最終回報(done 或 failed)
type Executor struct {
	Cfg     Config
	Cmd     Cmd             // nil = ExecCmd
	Environ func() []string // nil = os.Environ
	PathFn  func() string   // nil = LoginPATH
	Logf    func(format string, args ...any)
}

func (x *Executor) logf(format string, args ...any) {
	if x.Logf != nil {
		x.Logf(format, args...)
	}
}

// jobOptions 工作選項:all(全部腳本)、limit(最多送幾段)。其他欄位忽略
type jobOptions struct {
	All   bool `json:"all"`
	Limit int  `json:"limit"`
}

func parseOptions(raw json.RawMessage) (jobOptions, error) {
	var o jobOptions
	if len(raw) == 0 || string(raw) == "null" {
		return o, nil
	}
	if err := json.Unmarshal(raw, &o); err != nil {
		return o, fmt.Errorf("options 格式不對:%v", err)
	}
	if o.Limit < 0 || o.Limit > 100000 {
		return o, errors.New("options.limit 不合理")
	}
	return o, nil
}

func fail(format string, args ...any) Report {
	return Report{State: StateFailed, Message: clipMessage(fmt.Sprintf(format, args...))}
}

func clipMessage(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= MaxMessageRunes {
		return s
	}
	r := []rune(s)
	return "…" + string(r[len(r)-MaxMessageRunes+1:])
}

// tailString 保留尾端 n 位元組(不切斷 UTF-8 字元),被截掉時前面加提示
func tailString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	t := s[len(s)-n:]
	for len(t) > 0 && !utf8.RuneStart(t[0]) {
		t = t[1:]
	}
	return "…(前面省略)\n" + t
}

func (x *Executor) timeout(kind string) time.Duration {
	d := x.Cfg.BatchTimeout
	def := DefaultBatchTimeout
	if kind == KindCollect {
		d, def = x.Cfg.CollectTimeout, DefaultCollectTimeout
	}
	if d <= 0 {
		return def
	}
	return d
}

var (
	stillRe   = regexp.MustCompile(`還在處理\(([^)]*)\)`)
	jobIDRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	nothingRe = "沒有缺的旁白"
)

// Execute 執行工作。ctx 取消(逾時以外:租約丟失、代理結束)時終止子行程並回傳 failed 的回報,由呼叫端決定要不要送。
// 絕不 panic、不洩漏機密(輸出經 redactor)。
func (x *Executor) Execute(ctx context.Context, job Job) Report {
	if job.Kind != KindBatch && job.Kind != KindCollect {
		return fail("不支援的工作種類:%q", job.Kind)
	}
	opts, err := parseOptions(job.Options)
	if err != nil {
		return fail("%v", err)
	}
	var targets []string
	// script 一定要合法;只有「收結果」與「全部腳本的批次」可以不給
	if job.Script != "" || (job.Kind == KindBatch && !opts.All) {
		if err := ValidateScriptPath(job.Script); err != nil {
			return fail("%v", err)
		}
	}
	sh, err := ValidateShuttle(x.Cfg.Shuttle, x.Cfg.Protected)
	if err != nil {
		return fail("%v", err)
	}
	root, err := os.OpenRoot(sh.Root)
	if err != nil {
		return fail("開不起旁白專案:%v", err)
	}
	defer root.Close()
	if job.Script != "" {
		if err := checkScriptFiles(root, job.Script); err != nil {
			return fail("%v", err)
		}
		targets = []string{scriptTarget(job.Script)}
	}

	args := []string{"run", "--silent", "voice", "--"}
	if job.Kind == KindBatch {
		if opts.All {
			args = append(args, "--all")
		} else {
			args = append(args, targets...)
		}
		if opts.Limit > 0 {
			args = append(args, "--limit", strconv.Itoa(opts.Limit))
		}
		args = append(args, "--batch")
	} else {
		args = append(args, "--collect")
	}

	pathFn := x.PathFn
	if pathFn == nil {
		pathFn = LoginPATH
	}
	environ := os.Environ
	if x.Environ != nil {
		environ = x.Environ
	}
	pathVar := pathFn()
	env := BuildEnv(environ(), pathVar)
	name := x.Cfg.NPM
	if name == "" {
		name = "npm"
	}
	bin, err := lookPath(name, pathVar)
	if err != nil {
		return fail("%v", err)
	}
	red := newRedactor(env)

	before, warns, err := takeSnapshot(root)
	if err != nil {
		return fail("讀不到 %s:%v", LiveRel, err)
	}

	spec := Spec{Name: bin, Args: args, Dir: sh.WorkDir, Env: env, MaxOutput: 4 << 20}
	out, logText, final := x.runUntilReady(ctx, job, spec, red)
	if final != nil {
		return *final
	}
	return x.finish(job, root, before, warns, out, red, logText)
}

// runUntilReady 跑 npm;收結果遇到「還在處理」就在本機等 CollectRetry 後重收(工作維持 running,Agent 持續心跳),
// 直到有結果,或超過 CollectMaxWait。final 非 nil 表示工作到此結束(失敗、逾時、中止)。
// 前後比對的 before 由呼叫端在第一次執行前取一次(同舊版:和送出時的基準比)
func (x *Executor) runUntilReady(ctx context.Context, job Job, spec Spec, red redactor) (out Output, logText string, final *Report) {
	retry := orDur(x.Cfg.CollectRetry, DefaultCollectRetry)
	maxWait := orDur(x.Cfg.CollectMaxWait, DefaultCollectMaxWait)
	deadline := time.Now().Add(maxWait)
	for {
		out, logText, final = x.attempt(ctx, job, spec, red)
		if final != nil || job.Kind != KindCollect {
			return out, logText, final
		}
		m := stillRe.FindStringSubmatch(red.apply(out.Combined))
		if m == nil {
			return out, logText, nil
		}
		left := time.Until(deadline)
		if left <= 0 {
			r := failWithLog(logText, "timed out waiting for generation(等了 %s,批次狀態 %s)", maxWait, m[1])
			return out, logText, &r
		}
		wait := min(retry, left) // 最後一段不足一個間隔:等到上限再收最後一次
		setStatus(ctx, fmt.Sprintf("still processing, will retry(批次狀態 %s,%s 後重收)", m[1], wait.Round(time.Second)))
		sleep(ctx, wait)
		if ctx.Err() != nil {
			r := aborted(logText)
			return out, logText, &r
		}
	}
}

// attempt 執行一次(有硬性逾時);final 非 nil 表示這次沒有成功
func (x *Executor) attempt(ctx context.Context, job Job, spec Spec, red redactor) (out Output, logText string, final *Report) {
	cmd := x.Cmd
	if cmd == nil {
		cmd = ExecCmd{}
	}
	limit := x.timeout(job.Kind)
	rctx, cancel := context.WithTimeout(ctx, limit)
	x.logf("工作 %s(%s):%s %s", job.ID, job.Kind, spec.Name, strings.Join(spec.Args, " "))
	out = cmd.Run(rctx, spec)
	timedOut := rctx.Err() != nil
	cancel()

	logText = tailString(red.apply(out.Combined), MaxLogBytes)
	var r Report
	switch {
	case ctx.Err() != nil:
		r = aborted(logText)
	case timedOut:
		r = failWithLog(logText, "逾時(%s)已終止:npm run voice 沒有在時限內結束", limit)
	case out.StartErr != nil:
		r = fail("無法執行 %s:%v", spec.Name, out.StartErr)
	case out.Code != 0:
		r = failWithLog(logText, "%s", lastLines(red.apply(firstNonEmpty(out.Stderr, out.Combined)), 400))
	default:
		return out, logText, nil
	}
	return out, logText, &r
}

// aborted 工作被中止(租約丟失或代理結束)時的回報
func aborted(logText string) Report {
	return failWithLog(logText, "工作被中止(租約丟失或代理結束)")
}

type statusKey struct{}

// WithStatus 讓 Executor 回報目前進度文字(Agent 把它放進心跳的 message)
func WithStatus(ctx context.Context, set func(string)) context.Context {
	return context.WithValue(ctx, statusKey{}, set)
}

func setStatus(ctx context.Context, s string) {
	if f, ok := ctx.Value(statusKey{}).(func(string)); ok {
		f(s)
	}
}

func failWithLog(log, format string, args ...any) Report {
	r := fail(format, args...)
	r.Result = &Result{Files: []File{}, Audio: []Audio{}, Log: log}
	return r
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func lastLines(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxRunes {
		r := []rune(s)
		s = string(r[len(r)-maxRunes:])
	}
	return s
}

// finish 指令成功(結束碼 0)之後:判斷輸出、前後比對、組回報
func (x *Executor) finish(job Job, root *os.Root, before snapshot, warns []string, out Output, red redactor, logText string) Report {
	text := red.apply(out.Combined)
	extra := append([]string{}, warns...)
	if out.Truncated {
		extra = append(extra, "輸出太長,後面的被丟掉")
	}
	withLog := func(extraLines []string) string {
		if len(extraLines) == 0 {
			return logText
		}
		return tailString(strings.Join(extraLines, "\n")+"\n"+logText, MaxLogBytes)
	}
	done := func(msg string, res Result) Report {
		res.Log = withLog(extra)
		if res.Files == nil {
			res.Files = []File{}
		}
		if res.Audio == nil {
			res.Audio = []Audio{}
		}
		return Report{State: StateDone, Message: clipMessage(msg), Result: &res}
	}

	if job.Kind == KindBatch {
		if strings.Contains(text, nothingRe) {
			return done("沒有缺的旁白,不用送出", Result{})
		}
		return done("已送出批次:"+lastLines(summary(text), 300), Result{})
	}
	// collect
	after, w2, err := takeSnapshot(root)
	if err != nil {
		return failWithLog(logText, "收完後讀不到 %s:%v", LiveRel, err)
	}
	extra = append(extra, w2...)
	files, err := diffSnapshots(before, after)
	if err != nil {
		return failWithLog(logText, "%v", err)
	}
	urls, dropped := extractURLs(text)
	for _, d := range dropped {
		extra = append(extra, "略過非 storage.googleapis.com 的網址:"+hostOf(d))
	}
	audio := buildAudio(urls, files, x.Cfg.Bucket)
	msg := summary(text)
	if len(files) == 0 {
		msg = "收完了,但沒有任何旁白清單有變動。" + msg
	} else {
		msg = fmt.Sprintf("收完了:%d 份旁白清單有變動。%s", len(files), msg)
	}
	r := done(msg, Result{Files: files, Audio: audio})
	return fitBody(r)
}

func hostOf(raw string) string {
	if i := strings.Index(raw, "://"); i >= 0 {
		raw = raw[i+3:]
	}
	if i := strings.IndexAny(raw, "/?#"); i >= 0 {
		raw = raw[:i]
	}
	return raw
}

// summary 輸出的重點一行:有「段失敗」的行用它,否則最後一個非空行
func summary(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	slices.Reverse(lines)
	for _, l := range lines {
		if strings.Contains(l, "段失敗") {
			return strings.TrimSpace(l)
		}
	}
	for _, l := range lines {
		if s := strings.TrimSpace(l); s != "" {
			return s
		}
	}
	return ""
}

// fitBody 整份回報編成 JSON 不能超過 MaxBodyBytes:先縮 log,還是太大就改回報失敗(不送被截斷的檔案)
func fitBody(r Report) Report {
	size := func() int { b, _ := json.Marshal(r); return len(b) }
	if size() <= MaxBodyBytes {
		return r
	}
	r.Result.Log = tailString(r.Result.Log, 1024)
	if size() <= MaxBodyBytes {
		return r
	}
	return fail("回報超過 %d MiB 上限(旁白清單前後內容太大),不上傳", MaxBodyBytes>>20)
}

// ValidJobID 工作 id 進網址前的檢查(server 發的是 uuid;不合法的一律不處理)
func ValidJobID(id string) bool { return jobIDRe.MatchString(id) }
