package pipeline

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// Runner 做一個工作並回傳最終回報(*Executor 實作它;測試也可以換成假的)
type Runner interface {
	Execute(ctx context.Context, job Job) Report
}

// 預設輪詢間隔:沒工作 10 秒、剛做完 1 秒(見 README)
const (
	DefaultIdle = 10 * time.Second
	DefaultBusy = time.Second
	// DefaultLease server 沒給 lease 時假設的租約秒數
	DefaultLease = 600
	// MaxHeartbeat 心跳最長間隔:取消只能從心跳的 409 得知,不能等到租約的 1/3(600 秒的租約是 200 秒)
	MaxHeartbeat = 20 * time.Second
)

// Agent 領工作的迴圈
type Agent struct {
	Host Host
	Run  Runner
	Name string
	Caps []string

	Idle, Busy time.Duration // 0 = 預設
	// Heartbeat 心跳間隔;0 = 見 heartbeatEvery
	Heartbeat time.Duration
	// ReportRetries 最終回報遇到網路或 5xx 錯誤時再試的次數(每次間隔 RetryWait);0 = 3 次、2 秒
	ReportRetries int
	RetryWait     time.Duration

	Logf     func(format string, args ...any)
	OnCur    func(*Current) // 目前的工作變了(nil = 沒有)
	OnRecord func(Record)   // 一個工作結束
	OnError  func(string)   // 領取失敗等錯誤(給 status)
}

func (a *Agent) logf(format string, args ...any) {
	if a.Logf != nil {
		a.Logf(format, args...)
	}
}

func orDur(d, def time.Duration) time.Duration {
	if d <= 0 {
		return def
	}
	return d
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// heartbeatEvery 心跳間隔:有指定就用指定的;否則租約的 1/3,最少 1 秒、最多 MaxHeartbeat
func heartbeatEvery(set time.Duration, lease int) time.Duration {
	if set > 0 {
		return set
	}
	if lease <= 0 {
		lease = DefaultLease
	}
	return min(max(time.Duration(lease)*time.Second/3, time.Second), MaxHeartbeat)
}

// Loop 一直領工作直到 ctx 取消。同一時間只做一個工作
func (a *Agent) Loop(ctx context.Context) {
	for ctx.Err() == nil {
		job, err := a.Host.Next(a.Name, a.Caps)
		switch {
		case err != nil:
			a.logf("領工作失敗:%v", err)
			if a.OnError != nil {
				a.OnError(err.Error())
			}
			sleep(ctx, orDur(a.Idle, DefaultIdle))
		case job == nil:
			if a.OnError != nil {
				a.OnError("")
			}
			sleep(ctx, orDur(a.Idle, DefaultIdle))
		default:
			if a.OnError != nil {
				a.OnError("")
			}
			a.Handle(ctx, *job)
			sleep(ctx, orDur(a.Busy, DefaultBusy))
		}
	}
}

// Handle 做一個領到的工作:先送一次 running 確認租約,執行期間定期心跳(heartbeatEvery),最後回報。
// 收到 409(租約丟失、工作被取消)就終止子行程、丟掉這個工作(不再回報)。ctx 取消(代理結束)回報 failed「agent stopped」
func (a *Agent) Handle(ctx context.Context, job Job) {
	start := time.Now()
	rec := Record{ID: job.ID, Kind: job.Kind, Script: job.Script, StartedAt: start}
	finish := func(outcome, msg string, res *Result) {
		rec.Outcome, rec.Message, rec.DurationSeconds = outcome, msg, int(time.Since(start).Seconds())
		if res != nil {
			rec.Files, rec.Audio, rec.Log = len(res.Files), len(res.Audio), tailString(res.Log, 16<<10)
		}
		if a.OnCur != nil {
			a.OnCur(nil)
		}
		if a.OnRecord != nil {
			a.OnRecord(rec)
		}
	}
	if !ValidJobID(job.ID) {
		a.logf("工作 id 不合法,略過:%q", job.ID)
		return
	}
	if a.OnCur != nil {
		a.OnCur(&Current{ID: job.ID, Kind: job.Kind, Script: job.Script, StartedAt: start})
	}
	jctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var lost atomic.Bool
	var status atomic.Value // Executor 回報的進度文字,心跳優先用它
	jctx = WithStatus(jctx, func(s string) { status.Store(s) })
	beat := func(msg string) {
		if s, ok := status.Load().(string); ok && s != "" {
			msg = s
		}
		err := a.report(job.ID, Report{State: StateRunning, Message: msg})
		switch {
		case errors.Is(err, ErrLeaseLost):
			lost.Store(true)
			cancel()
		case err != nil:
			a.logf("心跳失敗(工作 %s):%v", job.ID, err)
		}
	}
	beat("開始執行")
	if lost.Load() {
		a.logf("工作 %s 一開始就丟了租約,放棄", job.ID)
		finish("lease-lost", "租約丟失", nil)
		return
	}

	every := heartbeatEvery(a.Heartbeat, job.Lease)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-jctx.Done():
				return
			case <-t.C:
				beat(fmt.Sprintf("執行中(%d 秒)", int(time.Since(start).Seconds())))
			}
		}
	}()
	rep := a.Run.Execute(jctx, job)
	cancel() // 停心跳
	wg.Wait()

	switch {
	case lost.Load():
		a.logf("工作 %s 租約丟失,已終止並放棄", job.ID)
		finish("lease-lost", "租約丟失,已終止", rep.Result)
	case ctx.Err() != nil:
		stopped := Report{State: StateFailed, Message: "agent stopped"}
		if err := a.report(job.ID, stopped); err != nil && !errors.Is(err, ErrLeaseLost) {
			a.logf("回報 agent stopped 失敗:%v", err)
		}
		finish("stopped", "agent stopped", rep.Result)
	default:
		outcome, msg := a.send(job.ID, rep)
		finish(outcome, msg, rep.Result)
	}
}

// report 回報一次,一律帶代理名稱
func (a *Agent) report(id string, r Report) error {
	r.Agent = a.Name
	return a.Host.Report(id, r)
}

// send 最終回報,回傳要記下的實際結果:送到了 = 回報的狀態;409(工作被取消或租約丟失,不再試)= lease-lost;
// 其他錯誤重試幾次仍失敗 = unreported
func (a *Agent) send(id string, rep Report) (outcome, message string) {
	tries := a.ReportRetries
	if tries <= 0 {
		tries = 3
	}
	wait := orDur(a.RetryWait, 2*time.Second)
	var err error
	for i := 0; i < tries; i++ {
		if err = a.report(id, rep); err == nil {
			return rep.State, rep.Message
		}
		if errors.Is(err, ErrLeaseLost) {
			a.logf("工作 %s 回報時租約已丟失,結果丟棄", id)
			return "lease-lost", "最終回報被拒(409:工作已取消或租約丟失),原本要回報 " + rep.State
		}
		a.logf("回報工作 %s 失敗(第 %d 次):%v", id, i+1, err)
		if i < tries-1 {
			time.Sleep(wait)
		}
	}
	return "unreported", fmt.Sprintf("最終回報沒有送到(原本要回報 %s):%v", rep.State, err)
}
