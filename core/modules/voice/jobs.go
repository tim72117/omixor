package voice

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	"omixor-core/model"
	"omixor-core/moduledb"
	"omixor-core/orgcreds"
	"omixor-core/service"
)

// 工作的業務規則:權限、驗證、狀態轉換。REST 路由、代理路由與 MCP 工具共用同一份(權限一律在這裡檢查)。

// svc 一個核心 service 對應一個:設定、資料庫、憑證來源、發佈中的鎖
type svc struct {
	s     *service.Service
	docs  docs
	jobs  jobDB
	hasDB bool
	creds orgcreds.TokenSource

	publishing sync.Map // 工作 id → struct{}:同一個工作同時只發佈一次
}

var svcs sync.Map // *service.Service → *svc

// installSvc 建立 API 路由時呼叫:為這個 service 建一個並登記(取代舊的)。db 是核心給模組的資料庫(nil = 沒有,工作功能回 503)
func installSvc(s *service.Service, db moduledb.DB) *svc {
	v := newSvc(s, db)
	svcs.Store(s, v)
	return v
}

// svcOf 這個 service 的實例;還沒建過(沒有經過路由建立,例如只掛 MCP 端點的測試)就現建一個,資料庫從 store 取
func svcOf(s *service.Service) *svc {
	if v, ok := svcs.Load(s); ok {
		return v.(*svc)
	}
	var db moduledb.DB
	if m, ok := s.Store.(interface{ ModuleDB() moduledb.DB }); ok {
		db = m.ModuleDB()
	}
	v, _ := svcs.LoadOrStore(s, newSvc(s, db))
	return v.(*svc)
}

func newSvc(s *service.Service, db moduledb.DB) *svc {
	return &svc{s: s, docs: docs{svc: s}, jobs: jobDB{db: db}, hasDB: db != nil, creds: orgcreds.StoreSource{Store: s.Store, Box: s.Secrets}}
}

func (v *svc) need() error {
	if !v.hasDB {
		return errNoDB
	}
	return nil
}

// view 工作 → 給畫面看的樣子(署名轉成人看得懂的名稱)
func (v *svc) info(j *Job, audio int) JobInfo {
	in := JobInfo{ID: j.ID, Kind: j.Kind, State: j.State, Script: j.Script, Options: j.Options, Agent: j.Agent, LeaseUntil: j.LeaseUntil,
		Message: j.Message, CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt, PublishedAt: j.PublishedAt, AudioCount: audio}
	in.RequestedBy, in.RequestedByActor = v.s.WhoPresent(j.RequestedBy)
	if j.PublishedBy != "" {
		in.PublishedBy, in.PublishedByActor = v.s.WhoPresent(j.PublishedBy)
	}
	return in
}

// EnqueueInput 送出工作
type EnqueueInput struct {
	Kind    string          `json:"kind"`
	Script  string          `json:"script"`
	Options json.RawMessage `json:"options,omitempty"`
}

// requireAdminOn 建立或重跑工作的門檻:組織管理員,而且組織有開這個功能(查看、取消、移除不看開關)
func (v *svc) requireAdminOn(p *model.Principal, org string) error {
	if err := v.s.RequireOrgAdmin(p, org); err != nil {
		return err
	}
	return v.s.RequireFeature(org, featureVoice)
}

// Enqueue 組織管理員送出一個工作(排隊中);檢查種類、腳本路徑、options。組織沒開功能 403
func (v *svc) Enqueue(ctx context.Context, p *model.Principal, org string, in EnqueueInput) (*JobView, error) {
	if err := v.requireAdminOn(p, org); err != nil {
		return nil, err
	}
	if !validKind(in.Kind) {
		return nil, service.Fail(400, "kind must be one of: %s", strings.Join(allKinds, ", "))
	}
	opts, err := cleanOptions(in.Options)
	if err != nil {
		return nil, err
	}
	if err := checkScript(in.Kind, in.Script, opts); err != nil {
		return nil, err
	}
	if err := v.need(); err != nil {
		return nil, err
	}
	now := v.s.NowTime()
	j := &Job{ID: newID(), Org: org, Kind: in.Kind, State: stateQueued, Script: in.Script, Options: opts, RequestedBy: v.s.WhoActor(p), CreatedAt: now, UpdatedAt: now}
	if err := v.jobs.insert(ctx, j); err != nil {
		return nil, err
	}
	v.s.Audit(p, "voice.job.enqueue", org, map[string]any{"job": j.ID, "kind": j.Kind, "script": j.Script})
	return &JobView{JobInfo: v.info(j, 0), Files: []FileSummary{}}, nil
}

// List 組織成員讀清單(新的在前,最多 maxListed 筆);states 空 = 全部,有不認得的狀態 400
func (v *svc) List(ctx context.Context, p *model.Principal, org string, states []string) ([]JobView, error) {
	if err := v.s.RequireViewer(p, org); err != nil {
		return nil, err
	}
	for _, s := range states {
		if !validState(s) {
			return nil, service.Fail(400, "state must be one of: %s", strings.Join(allStates, ", "))
		}
	}
	if err := v.need(); err != nil {
		return nil, err
	}
	if states == nil {
		states = []string{}
	}
	rows, err := v.jobs.list(ctx, org, states, maxListed)
	if err != nil {
		return nil, err
	}
	out := make([]JobView, 0, len(rows))
	for _, r := range rows {
		files := r.files
		if files == nil {
			files = []FileSummary{}
		}
		out = append(out, JobView{JobInfo: v.info(r.job, r.audio), Files: files})
	}
	return out, nil
}

// Detail 組織成員讀一個工作:檔案帶 unified diff(有上限)、音檔清單、代理的紀錄
func (v *svc) Detail(ctx context.Context, p *model.Principal, org, id string) (*JobDetail, error) {
	if err := v.s.RequireViewer(p, org); err != nil {
		return nil, err
	}
	if err := v.need(); err != nil {
		return nil, err
	}
	j, err := v.jobs.get(ctx, org, id)
	if err != nil {
		return nil, err
	}
	d := &JobDetail{Files: []DetailFile{}, Audio: []Audio{}}
	if r := j.Result; r != nil {
		d.Audio = append(d.Audio, r.Audio...)
		d.Log = r.Log
		for _, f := range r.Files {
			df := DetailFile{FileSummary: FileSummary{Path: f.Path, SHA256: f.SHA256, Size: len(f.After), Publish: f.Publish},
				Course: f.Course, Lesson: f.Lesson, IsNew: f.Before == ""}
			df.Diff, df.DiffTruncated = unifiedDiff(f.Before, f.After)
			d.Files = append(d.Files, df)
		}
	}
	d.JobInfo = v.info(j, len(d.Audio))
	return d, nil
}

// Cancel 組織管理員取消排隊中、執行中或待審核的工作(執行中的取消後,代理下一次回報會收到 409 並停掉)
func (v *svc) Cancel(ctx context.Context, p *model.Principal, org, id string) (*JobView, error) {
	if err := v.s.RequireOrgAdmin(p, org); err != nil {
		return nil, err
	}
	if err := v.need(); err != nil {
		return nil, err
	}
	now := v.s.NowTime()
	j, err := v.jobs.mutate(ctx, org, id, now.Time, func(j *Job) error {
		if j.State != stateQueued && j.State != stateRunning && j.State != stateReview {
			return service.Fail(409, "a %s job cannot be cancelled", j.State)
		}
		j.State, j.LeaseUntil, j.Message = stateCancelled, nil, "cancelled"
		return nil
	})
	if err != nil {
		return nil, err
	}
	v.s.Audit(p, "voice.job.cancel", org, map[string]any{"job": j.ID})
	return &JobView{JobInfo: v.info(j, audioCount(j.Result)), Files: summaries(j.Result)}, nil
}

// Retry 組織管理員把失敗的工作放回排隊(同一筆;清掉代理、租約、上次的紀錄),受排隊上限限制。
// 匯入的舊 console 紀錄腳本欄位不是代理能執行的格式,不能重試
func (v *svc) Retry(ctx context.Context, p *model.Principal, org, id string) (*JobView, error) {
	if err := v.requireAdminOn(p, org); err != nil {
		return nil, err
	}
	if err := v.need(); err != nil {
		return nil, err
	}
	now := v.s.NowTime()
	j, err := v.jobs.requeue(ctx, org, id, now.Time, func(j *Job) error {
		if j.State != stateFailed {
			return service.Fail(409, "only a failed job can be retried (this one is %s)", j.State)
		}
		if checkScript(j.Kind, j.Script, j.Options) != nil {
			return service.Fail(409, "this job cannot be run again (it is imported history); submit a new job instead")
		}
		j.State, j.Agent, j.LeasedBy, j.LeaseUntil, j.Message, j.Result = stateQueued, "", "", nil, "", nil
		return nil
	})
	if err != nil {
		return nil, err
	}
	v.s.Audit(p, "voice.job.retry", org, map[string]any{"job": j.ID})
	return &JobView{JobInfo: v.info(j, 0), Files: []FileSummary{}}, nil
}

// Discard 組織管理員把已結束(已發佈、已取消、失敗)的工作從清單移除;沒結束的要先取消
func (v *svc) Discard(ctx context.Context, p *model.Principal, org, id string) error {
	if err := v.s.RequireOrgAdmin(p, org); err != nil {
		return err
	}
	if err := v.need(); err != nil {
		return err
	}
	state, err := v.jobs.deleteFinished(ctx, org, id)
	if err != nil {
		return err
	}
	v.s.Audit(p, "voice.job.discard", org, map[string]any{"job": id, "state": state})
	return nil
}

func audioCount(r *Result) int {
	if r == nil {
		return 0
	}
	return len(r.Audio)
}
