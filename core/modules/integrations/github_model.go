package integrations

import (
	"time"

	"omixor-core/model"
)

// GitHub 唯讀整合的資料格式與解析(從 console 的 github.go 搬來,不再依賴 App、連線、鑰匙圈)。
// 解析函式(GHParse*)都是純函式:輸入 GitHub 回的 JSON(已解成 map[string]any),輸出下面的結構,方便單元測試。
// 給 LLM 與 API 看的文字一律英文(狀態用 State 欄位的固定字詞)。

// GHRepo repo 基本資料
type GHRepo struct {
	DefaultBranch string      `json:"defaultBranch"`
	Description   string      `json:"description"`
	ID            string      `json:"id"` // owner/name
	IsPrivate     bool        `json:"isPrivate"`
	OpenIssues    int         `json:"openIssues"`
	PushedAt      *model.Time `json:"pushedAt,omitempty"`
	Stars         int         `json:"stars"`
	URL           string      `json:"url"`
}

// GHChecks 一個 commit 的 check-runs 統計
type GHChecks struct {
	Failure int `json:"failure"`
	Pending int `json:"pending"`
	Skipped int `json:"skipped"`
	Success int `json:"success"`
	Total   int `json:"total"`
}

// State failure / pending / none / success
func (c GHChecks) State() string {
	switch {
	case c.Failure > 0:
		return "failure"
	case c.Pending > 0:
		return "pending"
	case c.Total == 0:
		return "none"
	}
	return "success"
}

// GHPull 一個 PR
type GHPull struct {
	Author    string      `json:"author"`
	Base      string      `json:"base"`
	Branch    string      `json:"branch"`
	Checks    *GHChecks   `json:"checks,omitempty"`
	CreatedAt *model.Time `json:"createdAt,omitempty"`
	Draft     bool        `json:"draft"`
	HeadSHA   string      `json:"headSHA"`
	Labels    []string    `json:"labels"`
	Number    int         `json:"number"`
	Repo      string      `json:"repo"`
	Reviewers []string    `json:"reviewers"`
	Title     string      `json:"title"`
	UpdatedAt *model.Time `json:"updatedAt,omitempty"`
	URL       string      `json:"url"`
}

// GHRun 一次 Actions 執行
type GHRun struct {
	Actor      string      `json:"actor"`
	Attempt    int         `json:"attempt"`
	Branch     string      `json:"branch"`
	Conclusion *string     `json:"conclusion,omitempty"`
	CreatedAt  *model.Time `json:"createdAt,omitempty"`
	Event      string      `json:"event"`
	ID         int         `json:"id"`
	Repo       string      `json:"repo"`
	RunNumber  int         `json:"runNumber"`
	SHA        string      `json:"sha"`
	StartedAt  *model.Time `json:"startedAt,omitempty"`
	Status     string      `json:"status"`
	Title      string      `json:"title"`
	UpdatedAt  *model.Time `json:"updatedAt,omitempty"`
	URL        string      `json:"url"`
	Workflow   string      `json:"workflow"`
	// 以下是輸出時補的衍生欄位(GHParseRun 不填,ghWithDerived 填)
	State           string `json:"state,omitempty"`
	DurationSeconds *int   `json:"durationSeconds,omitempty"`
}

func ghConclusion(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// IsFailure 結論是失敗類
func (r GHRun) IsFailure() bool {
	switch ghConclusion(r.Conclusion) {
	case "failure", "timed_out", "startup_failure":
		return true
	}
	return false
}

// IsRunning 還沒結束
func (r GHRun) IsRunning() bool { return r.Status != "completed" }

// Duration 秒;還在跑或缺時間時 ok = false
func (r GHRun) Duration() (float64, bool) {
	if r.IsRunning() || r.UpdatedAt == nil {
		return 0, false
	}
	s := r.StartedAt
	if s == nil {
		s = r.CreatedAt
	}
	if s == nil {
		return 0, false
	}
	return r.UpdatedAt.Sub(s.Time).Seconds(), true
}

// StateName 統一的英文狀態:queued / running / success / failure / cancelled / skipped / timed_out / action_required,其他照結論或狀態原文
func (r GHRun) StateName() string {
	if r.IsRunning() {
		switch r.Status {
		case "queued", "waiting", "pending":
			return "queued"
		}
		return "running"
	}
	if r.Conclusion != nil {
		return *r.Conclusion
	}
	return r.Status
}

// ghWithDerived 補上 State 與 DurationSeconds(輸出給呼叫端前用)
func ghWithDerived(r GHRun) GHRun {
	r.State = r.StateName()
	if d, ok := r.Duration(); ok {
		n := int(d)
		r.DurationSeconds = &n
	}
	return r
}

// GHStep 工作的一個步驟
type GHStep struct {
	Conclusion *string `json:"conclusion,omitempty"`
	Name       string  `json:"name"`
	Number     int     `json:"number"`
	Status     string  `json:"status"`
}

// GHJob 一次執行裡的一個工作
type GHJob struct {
	CompletedAt *model.Time `json:"completedAt,omitempty"`
	Conclusion  *string     `json:"conclusion,omitempty"`
	ID          int         `json:"id"`
	Name        string      `json:"name"`
	StartedAt   *model.Time `json:"startedAt,omitempty"`
	Status      string      `json:"status"`
	Steps       []GHStep    `json:"steps"`
	URL         string      `json:"url"`
}

// ghBad 已結束且不是成功、略過、取消
func ghBad(status string, conclusion *string) bool {
	if status != "completed" {
		return false
	}
	switch ghConclusion(conclusion) {
	case "success", "skipped", "cancelled":
		return false
	}
	return true
}

// GHFile PR 改到的檔案
type GHFile struct {
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Filename  string `json:"filename"`
	Status    string `json:"status"`
}

// GHPullDetail PR 詳情:內容、檢查、改動檔案
type GHPullDetail struct {
	Additions      int      `json:"additions"`
	Body           string   `json:"body"`
	ChangedFiles   int      `json:"changedFiles"`
	Deletions      int      `json:"deletions"`
	Files          []GHFile `json:"files"`
	MergeableState string   `json:"mergeableState"`
	Pull           GHPull   `json:"pull"`
}

// ---- JSON 欄位讀取(GitHub 回的 JSON 解成 map[string]any 後的寬鬆讀法;缺欄位或型別不對一律回零值) ----

func ghStr(v any) string { s, _ := v.(string); return s }

func ghBool(v any) bool { b, _ := v.(bool); return b }

func ghNum(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok
}

func ghInt(v any) int { f, _ := ghNum(v); return int(f) }

func ghMap(v any) map[string]any { m, _ := v.(map[string]any); return m }

// ghMaps 物件陣列;不是陣列或有非物件的元素時回 nil
func ghMaps(v any) []map[string]any {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(arr))
	for _, e := range arr {
		m, ok := e.(map[string]any)
		if !ok {
			return nil
		}
		out = append(out, m)
	}
	return out
}

func ghOptStr(v any) *string {
	if s, ok := v.(string); ok {
		return &s
	}
	return nil
}

func ghDate(v any) *model.Time {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil
	}
	return &model.Time{Time: t.UTC().Truncate(time.Millisecond)}
}

func ghLogin(v any) string { return ghStr(ghMap(v)["login"]) }

// ---- 解析 ----

func GHParseRepo(d map[string]any) GHRepo {
	return GHRepo{ID: ghStr(d["full_name"]), Description: ghStr(d["description"]), DefaultBranch: ghStr(d["default_branch"]),
		IsPrivate: ghBool(d["private"]), OpenIssues: ghInt(d["open_issues_count"]), Stars: ghInt(d["stargazers_count"]),
		PushedAt: ghDate(d["pushed_at"]), URL: ghStr(d["html_url"])}
}

func GHParsePull(d map[string]any, repo string) GHPull {
	head, base := ghMap(d["head"]), ghMap(d["base"])
	labels, reviewers := []string{}, []string{}
	for _, l := range ghMaps(d["labels"]) {
		labels = append(labels, ghStr(l["name"]))
	}
	for _, r := range ghMaps(d["requested_reviewers"]) {
		reviewers = append(reviewers, ghStr(r["login"]))
	}
	return GHPull{Repo: repo, Number: ghInt(d["number"]), Title: ghStr(d["title"]), Author: ghLogin(d["user"]),
		Branch: ghStr(head["ref"]), Base: ghStr(base["ref"]), Draft: ghBool(d["draft"]), Labels: labels, Reviewers: reviewers,
		HeadSHA: ghStr(head["sha"]), CreatedAt: ghDate(d["created_at"]), UpdatedAt: ghDate(d["updated_at"]), URL: ghStr(d["html_url"])}
}

func GHParseChecks(obj any) GHChecks {
	var c GHChecks
	for _, r := range ghMaps(ghMap(obj)["check_runs"]) {
		c.Total++
		if ghStr(r["status"]) != "completed" {
			c.Pending++
			continue
		}
		switch ghStr(r["conclusion"]) {
		case "success", "neutral":
			c.Success++
		case "skipped", "cancelled", "stale":
			c.Skipped++
		default:
			c.Failure++
		}
	}
	return c
}

func GHParseRun(d map[string]any, repo string) GHRun {
	title := ghStr(d["display_title"])
	if title == "" {
		title = ghStr(ghMap(d["head_commit"])["message"])
	}
	return GHRun{ID: ghInt(d["id"]), Repo: repo, Workflow: ghStr(d["name"]), Title: title, Branch: ghStr(d["head_branch"]),
		Event: ghStr(d["event"]), Status: ghStr(d["status"]), Conclusion: ghOptStr(d["conclusion"]), SHA: ghStr(d["head_sha"]),
		Actor: ghLogin(d["actor"]), RunNumber: ghInt(d["run_number"]), Attempt: max(1, ghInt(d["run_attempt"])),
		CreatedAt: ghDate(d["created_at"]), StartedAt: ghDate(d["run_started_at"]), UpdatedAt: ghDate(d["updated_at"]),
		URL: ghStr(d["html_url"])}
}

func GHParseJob(d map[string]any) GHJob {
	steps := []GHStep{}
	for _, s := range ghMaps(d["steps"]) {
		steps = append(steps, GHStep{Number: ghInt(s["number"]), Name: ghStr(s["name"]), Status: ghStr(s["status"]), Conclusion: ghOptStr(s["conclusion"])})
	}
	return GHJob{ID: ghInt(d["id"]), Name: ghStr(d["name"]), Status: ghStr(d["status"]), Conclusion: ghOptStr(d["conclusion"]),
		StartedAt: ghDate(d["started_at"]), CompletedAt: ghDate(d["completed_at"]), URL: ghStr(d["html_url"]), Steps: steps}
}

func GHParseFile(d map[string]any) GHFile {
	return GHFile{Filename: ghStr(d["filename"]), Status: ghStr(d["status"]), Additions: ghInt(d["additions"]), Deletions: ghInt(d["deletions"])}
}
