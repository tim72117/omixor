package integrations

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	"golang.org/x/sync/errgroup"

	"omixor-core/httperr"
	"omixor-core/model"
)

// GitLab 讀取的各個查詢(都在 glSession 上;不快取,快取在 gitlab_reader.go)

const (
	glMaxMRPages   = 5
	glMaxMRDetails = 50
	glMaxJobPages  = 10
	glMaxDiffPages = 10
	glParallel     = 6
)

// glEach 同時最多 glParallel 個地跑 f(0..n-1);只有限流錯誤會中止並回傳(其他錯誤由 f 自己吞掉)
func glEach(n int, f func(i int) error) error {
	var g errgroup.Group
	g.SetLimit(glParallel)
	for i := 0; i < n; i++ {
		g.Go(func() error { return f(i) })
	}
	return g.Wait()
}

// glIgnoreExceptRateLimit 補充資料(head pipeline、核准、觸發者)讀不到就略過;限流要往上報,別的專案不用再試
func glIgnoreExceptRateLimit(err error) error {
	if se, ok := glStatusOf(err); ok && se.Status == http.StatusTooManyRequests {
		return err
	}
	return nil
}

// fetchProject 專案資料、開著的 MR(含 head pipeline 與核准)、最近 20 個 pipelines(含觸發者)
func (s *glSession) fetchProject(ctx context.Context, key string) (GLProject, []GLMergeRequest, []GLPipeline, error) {
	p := glProjectPath(key)
	raw, err := glGet[glRawProject](ctx, s, p)
	if err != nil {
		return GLProject{}, nil, nil, err
	}
	mrs, err := s.openMRs(ctx, p, key)
	if err != nil {
		return GLProject{}, nil, nil, err
	}
	pls, err := s.recentPipelines(ctx, p, key)
	if err != nil {
		return GLProject{}, nil, nil, err
	}
	return raw.convert(key), mrs, pls, nil
}

// openMRs 開著的 MR(最多 5 頁),再補每個 MR 的 head pipeline(詳情才有)與核准狀態
func (s *glSession) openMRs(ctx context.Context, p, key string) ([]GLMergeRequest, error) {
	raws, err := glGetAll[glRawMR](ctx, s, p+"/merge_requests?state=opened&order_by=updated_at&sort=desc", glMaxMRPages)
	if err != nil {
		return nil, err
	}
	mrs := make([]GLMergeRequest, len(raws))
	for i, r := range raws {
		mrs[i] = r.convert(key)
	}
	err = glEach(min(len(mrs), glMaxMRDetails), func(i int) error {
		mp := fmt.Sprintf("%s/merge_requests/%d", p, mrs[i].IID)
		if d, err := glGet[glRawMR](ctx, s, mp); err == nil {
			mrs[i].Pipeline = d.HeadPipeline.convert()
		} else if err = glIgnoreExceptRateLimit(err); err != nil {
			return err
		}
		return glIgnoreExceptRateLimit(s.fillApproval(ctx, mp, &mrs[i]))
	})
	return mrs, err
}

// fillApproval 讀核准狀態填進 mr;讀不到不填
func (s *glSession) fillApproval(ctx context.Context, mp string, mr *GLMergeRequest) error {
	a, err := glGet[glRawApproval](ctx, s, mp+"/approvals")
	if err != nil {
		return err
	}
	mr.Approval = a.convert()
	return nil
}

// recentPipelines 最近 20 個 pipelines;清單沒有觸發者與時間長度,讀詳情補上
func (s *glSession) recentPipelines(ctx context.Context, p, key string) ([]GLPipeline, error) {
	raws, err := glGet[[]glRawPipeline](ctx, s, p+"/pipelines?per_page=20&order_by=id&sort=desc")
	if err != nil {
		return nil, err
	}
	pls := make([]GLPipeline, len(raws))
	for i, r := range raws {
		pls[i] = r.convert(key)
	}
	err = glEach(len(pls), func(i int) error {
		d, err := glGet[glRawPipeline](ctx, s, fmt.Sprintf("%s/pipelines/%d", p, pls[i].ID))
		if err != nil {
			return glIgnoreExceptRateLimit(err)
		}
		pls[i] = d.convert(key)
		return nil
	})
	return pls, err
}

// jobs pipeline 的 jobs(依建立順序)與 stage 順序
func (s *glSession) jobs(ctx context.Context, key string, pipeline int) (GLJobList, error) {
	raws, err := glGetAll[glRawJob](ctx, s, fmt.Sprintf("%s/pipelines/%d/jobs", glProjectPath(key), pipeline), glMaxJobPages)
	if err != nil {
		return GLJobList{}, err
	}
	out := GLJobList{Jobs: make([]GLJob, len(raws)), Stages: []string{}}
	for i, r := range raws {
		out.Jobs[i] = r.convert()
	}
	sort.SliceStable(out.Jobs, func(i, j int) bool { return out.Jobs[i].ID < out.Jobs[j].ID })
	seen := map[string]bool{}
	for _, j := range out.Jobs {
		if !seen[j.Stage] {
			seen[j.Stage] = true
			out.Stages = append(out.Stages, j.Stage)
		}
	}
	return out, nil
}

// traceTail job 紀錄的最後幾行(拿掉顏色碼;機密遮蔽由呼叫端做)
func (s *glSession) traceTail(ctx context.Context, key string, job, lines int) (string, error) {
	text, err := glText(ctx, s, fmt.Sprintf("%s/jobs/%d/trace", glProjectPath(key), job))
	if err != nil {
		return "", err
	}
	return tailLines(glCleanTrace(text), lines), nil
}

// mrDetail MR 的說明、head pipeline、核准與變更的檔案
func (s *glSession) mrDetail(ctx context.Context, key string, iid int) (GLMRDetail, error) {
	mp := fmt.Sprintf("%s/merge_requests/%d", glProjectPath(key), iid)
	d, err := glGet[glRawMR](ctx, s, mp)
	if err != nil {
		return GLMRDetail{}, err
	}
	mr := d.convert(key)
	if err := glIgnoreExceptRateLimit(s.fillApproval(ctx, mp, &mr)); err != nil {
		return GLMRDetail{}, err
	}
	diffs, err := s.mrDiffs(ctx, mp)
	if err != nil {
		return GLMRDetail{}, err
	}
	out := GLMRDetail{MR: mr, Description: d.Description, Files: []GLFile{}, ChangesCount: string(d.ChangesCount)}
	for _, x := range diffs {
		f := x.convert()
		out.Additions += f.Additions
		out.Deletions += f.Deletions
		out.Files = append(out.Files, f)
	}
	if out.ChangesCount == "" {
		out.ChangesCount = strconv.Itoa(len(out.Files))
	}
	return out, nil
}

// mrDiffs 變更的檔案:先用 /diffs;GitLab 15.7 以前沒有(404)改用 /changes
func (s *glSession) mrDiffs(ctx context.Context, mp string) ([]glRawDiff, error) {
	diffs, err := glGetAll[glRawDiff](ctx, s, mp+"/diffs", glMaxDiffPages)
	if se, ok := glStatusOf(err); ok && se.Status == http.StatusNotFound {
		c, err := glGet[struct {
			Changes []glRawDiff `json:"changes"`
		}](ctx, s, mp+"/changes")
		return c.Changes, err
	}
	return diffs, err
}

// glOverviewData 全部追蹤中的專案讀出來的原料
type glOverviewData struct {
	projects  []GLProject
	mrs       []GLMergeRequest
	pipelines []GLPipeline
	errors    map[string]string
}

// overview 讀全部追蹤中的專案(依序)。單一專案失敗記在 errors;憑證失效(401)或限流整份失敗
func (s *glSession) overview(ctx context.Context, keys []string) (glOverviewData, error) {
	d := glOverviewData{projects: []GLProject{}, mrs: []GLMergeRequest{}, pipelines: []GLPipeline{}, errors: map[string]string{}}
	for _, k := range keys {
		p, m, pl, err := s.fetchProject(ctx, k)
		if err != nil {
			if fatal := glFatalForOverview(err); fatal != nil {
				return d, fatal
			}
			d.errors[k] = glPublicMessage(err)
			continue
		}
		d.projects = append(d.projects, p)
		d.mrs = append(d.mrs, m...)
		d.pipelines = append(d.pipelines, pl...)
	}
	sort.SliceStable(d.mrs, func(i, j int) bool { return timeOrZero(d.mrs[i].UpdatedAt).After(timeOrZero(d.mrs[j].UpdatedAt)) })
	sort.SliceStable(d.pipelines, func(i, j int) bool {
		return timeOrZero(d.pipelines[i].CreatedAt).After(timeOrZero(d.pipelines[j].CreatedAt))
	})
	return d, nil
}

// glFatalForOverview 單一專案的錯誤要不要讓整份概況失敗:連線層的錯誤(連不上、憑證、被擋)、401、限流會;
// 403、404、5xx 只記在那個專案
func glFatalForOverview(err error) error {
	se, ok := glStatusOf(err)
	if !ok || se.Status == http.StatusUnauthorized || se.Status == http.StatusTooManyRequests {
		return err
	}
	return nil
}

// glPublicMessage 對外安全的錯誤說明(給 GLOverview.Errors)
func glPublicMessage(err error) string { return httperr.Classify(err).Msg }

func timeOrZero(t *model.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.Time
}
