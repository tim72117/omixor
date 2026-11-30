package integrations

import (
	"encoding/json"
	"regexp"
	"strings"

	"omixor-core/model"
)

// GitLab 讀取的回傳格式(給 API 與之後的工具用;欄位名稱同 console 的畫面,時間用 model.Time)與 GitLab v4 原始回應的解析。
// 原始回應用型別化的 struct 解碼(不用 map[string]any),欄位對不上就解不出來、不會默默變零值之外的東西。

type GLProject struct {
	DefaultBranch  string      `json:"defaultBranch"`
	Description    string      `json:"description"`
	ID             int         `json:"id"`
	Key            string      `json:"key"` // 追蹤時寫的路徑或 id
	LastActivityAt *model.Time `json:"lastActivityAt,omitempty"`
	Name           string      `json:"name"`
	Path           string      `json:"path"` // path_with_namespace
	URL            string      `json:"url"`
	Visibility     string      `json:"visibility"`
}

type GLPipelineRef struct {
	ID     int    `json:"id"`
	Status string `json:"status"`
	URL    string `json:"url"`
}

type GLApproval struct {
	Approved   bool     `json:"approved"`
	ApprovedBy []string `json:"approvedBy"`
	Left       int      `json:"left"`
	Required   int      `json:"required"`
}

type GLMergeRequest struct {
	Approval     *GLApproval    `json:"approval,omitempty"`
	Author       string         `json:"author"`
	AuthorName   string         `json:"authorName"`
	CreatedAt    *model.Time    `json:"createdAt,omitempty"`
	Draft        bool           `json:"draft"`
	HasConflicts bool           `json:"hasConflicts"`
	ID           int            `json:"id"`
	IID          int            `json:"iid"`
	Labels       []string       `json:"labels"`
	MergeStatus  string         `json:"mergeStatus"`
	Pipeline     *GLPipelineRef `json:"pipeline,omitempty"`
	Project      string         `json:"project"`
	Reviewers    []string       `json:"reviewers"`
	SHA          string         `json:"sha"`
	SourceBranch string         `json:"sourceBranch"`
	TargetBranch string         `json:"targetBranch"`
	Title        string         `json:"title"`
	UpdatedAt    *model.Time    `json:"updatedAt,omitempty"`
	URL          string         `json:"url"`
}

type GLPipeline struct {
	CreatedAt  *model.Time `json:"createdAt,omitempty"`
	Duration   *int        `json:"duration,omitempty"`
	FinishedAt *model.Time `json:"finishedAt,omitempty"`
	ID         int         `json:"id"`
	IID        int         `json:"iid"`
	Project    string      `json:"project"`
	Ref        string      `json:"ref"`
	SHA        string      `json:"sha"`
	Source     string      `json:"source"`
	StartedAt  *model.Time `json:"startedAt,omitempty"`
	Status     string      `json:"status"`
	UpdatedAt  *model.Time `json:"updatedAt,omitempty"`
	URL        string      `json:"url"`
	User       string      `json:"user"`
	UserName   string      `json:"userName"`
}

type GLJob struct {
	AllowFailure  bool        `json:"allowFailure"`
	CreatedAt     *model.Time `json:"createdAt,omitempty"`
	Duration      *float64    `json:"duration,omitempty"`
	FailureReason string      `json:"failureReason"`
	FinishedAt    *model.Time `json:"finishedAt,omitempty"`
	ID            int         `json:"id"`
	Name          string      `json:"name"`
	Stage         string      `json:"stage"`
	StartedAt     *model.Time `json:"startedAt,omitempty"`
	Status        string      `json:"status"`
	URL           string      `json:"url"`
}

type GLFile struct {
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	NewPath   string `json:"newPath"`
	OldPath   string `json:"oldPath"`
	Status    string `json:"status"` // added、deleted、renamed、modified
}

type GLMRDetail struct {
	Additions    int            `json:"additions"`
	ChangesCount string         `json:"changesCount"`
	Deletions    int            `json:"deletions"`
	Description  string         `json:"description"`
	Files        []GLFile       `json:"files"`
	MR           GLMergeRequest `json:"mr"`
}

// GLOverview 組織追蹤的專案的概況(快取 60 秒)
type GLOverview struct {
	// Errors 專案(追蹤時寫的路徑或 id)→ 對外安全的錯誤說明;讀得到的專案不在裡面
	Errors    map[string]string `json:"errors"`
	FetchedAt *model.Time       `json:"fetchedAt"`
	MRs       []GLMergeRequest  `json:"mrs"`
	Pipelines []GLPipeline      `json:"pipelines"`
	Projects  []GLProject       `json:"projects"`
	// Cached 這份是快取(沒有重新向 GitLab 讀)
	Cached bool `json:"cached"`
	// RateLimited GitLab 限流中,這份是舊的;RetryAfterSeconds 建議幾秒後再試
	RateLimited       bool `json:"rateLimited"`
	RetryAfterSeconds int  `json:"retryAfterSeconds,omitempty"`
}

// GLJobList 一個 pipeline 的 jobs 與 stage 順序
type GLJobList struct {
	Jobs   []GLJob  `json:"jobs"`
	Stages []string `json:"stages"`
}

// GLJobLog job 紀錄的最後幾行(去掉顏色碼、遮蔽機密)
type GLJobLog struct {
	Tail string `json:"tail"`
}

// ---- 原始回應 ----

type glRawUser struct {
	Username string `json:"username"`
	Name     string `json:"name"`
}

type glRawProject struct {
	ID             int         `json:"id"`
	Name           string      `json:"name"`
	Path           string      `json:"path_with_namespace"`
	Description    string      `json:"description"`
	DefaultBranch  string      `json:"default_branch"`
	WebURL         string      `json:"web_url"`
	LastActivityAt *model.Time `json:"last_activity_at"`
	Visibility     string      `json:"visibility"`
}

func (r glRawProject) convert(key string) GLProject {
	return GLProject{ID: r.ID, Key: key, Name: r.Name, Path: r.Path, Description: r.Description, DefaultBranch: r.DefaultBranch,
		URL: r.WebURL, LastActivityAt: r.LastActivityAt, Visibility: r.Visibility}
}

type glRawPipelineRef struct {
	ID     int    `json:"id"`
	Status string `json:"status"`
	WebURL string `json:"web_url"`
}

func (r *glRawPipelineRef) convert() *GLPipelineRef {
	if r == nil {
		return nil
	}
	return &GLPipelineRef{ID: r.ID, Status: r.Status, URL: r.WebURL}
}

// glLabels labels 是字串陣列(with_labels_details=true 時是物件陣列)
type glLabels []string

func (l *glLabels) UnmarshalJSON(b []byte) error {
	var items []json.RawMessage
	if err := json.Unmarshal(b, &items); err != nil {
		return err
	}
	*l = glLabels{}
	for _, it := range items {
		var s string
		var o struct{ Name string }
		if json.Unmarshal(it, &s) == nil {
			*l = append(*l, s)
		} else if json.Unmarshal(it, &o) == nil {
			*l = append(*l, o.Name)
		}
	}
	return nil
}

// glFlex 字串或數字(changes_count 是字串,有的版本是數字)
type glFlex string

func (f *glFlex) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*f = glFlex(s)
		return nil
	}
	var n json.Number
	if json.Unmarshal(b, &n) == nil {
		*f = glFlex(n.String())
	}
	return nil
}

type glRawMR struct {
	ID                  int               `json:"id"`
	IID                 int               `json:"iid"`
	Title               string            `json:"title"`
	Description         string            `json:"description"`
	Author              glRawUser         `json:"author"`
	SourceBranch        string            `json:"source_branch"`
	TargetBranch        string            `json:"target_branch"`
	Draft               bool              `json:"draft"`
	WorkInProgress      bool              `json:"work_in_progress"`
	Labels              glLabels          `json:"labels"`
	Reviewers           []glRawUser       `json:"reviewers"`
	CreatedAt           *model.Time       `json:"created_at"`
	UpdatedAt           *model.Time       `json:"updated_at"`
	WebURL              string            `json:"web_url"`
	SHA                 string            `json:"sha"`
	DetailedMergeStatus string            `json:"detailed_merge_status"`
	MergeStatus         string            `json:"merge_status"`
	HasConflicts        bool              `json:"has_conflicts"`
	HeadPipeline        *glRawPipelineRef `json:"head_pipeline"`
	ChangesCount        glFlex            `json:"changes_count"`
}

func (r glRawMR) convert(key string) GLMergeRequest {
	reviewers := []string{}
	for _, u := range r.Reviewers {
		reviewers = append(reviewers, u.Username)
	}
	labels := []string(r.Labels)
	if labels == nil {
		labels = []string{}
	}
	status := r.DetailedMergeStatus
	if status == "" {
		status = r.MergeStatus
	}
	return GLMergeRequest{Project: key, ID: r.ID, IID: r.IID, Title: r.Title, Author: r.Author.Username, AuthorName: r.Author.Name,
		SourceBranch: r.SourceBranch, TargetBranch: r.TargetBranch, Draft: r.Draft || r.WorkInProgress, Labels: labels, Reviewers: reviewers,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, URL: r.WebURL, SHA: r.SHA, MergeStatus: status, HasConflicts: r.HasConflicts,
		Pipeline: r.HeadPipeline.convert()}
}

type glRawApproval struct {
	Approved          bool `json:"approved"`
	ApprovalsRequired int  `json:"approvals_required"`
	ApprovalsLeft     int  `json:"approvals_left"`
	ApprovedBy        []struct {
		User glRawUser `json:"user"`
	} `json:"approved_by"`
}

func (r glRawApproval) convert() *GLApproval {
	a := &GLApproval{Approved: r.Approved, Required: r.ApprovalsRequired, Left: r.ApprovalsLeft, ApprovedBy: []string{}}
	for _, x := range r.ApprovedBy {
		if x.User.Username != "" {
			a.ApprovedBy = append(a.ApprovedBy, x.User.Username)
		}
	}
	return a
}

type glRawPipeline struct {
	ID         int         `json:"id"`
	IID        int         `json:"iid"`
	Status     string      `json:"status"`
	Ref        string      `json:"ref"`
	SHA        string      `json:"sha"`
	Source     string      `json:"source"`
	User       glRawUser   `json:"user"`
	CreatedAt  *model.Time `json:"created_at"`
	UpdatedAt  *model.Time `json:"updated_at"`
	StartedAt  *model.Time `json:"started_at"`
	FinishedAt *model.Time `json:"finished_at"`
	WebURL     string      `json:"web_url"`
	Duration   *float64    `json:"duration"`
}

func (r glRawPipeline) convert(key string) GLPipeline {
	p := GLPipeline{Project: key, ID: r.ID, IID: r.IID, Status: r.Status, Ref: r.Ref, SHA: r.SHA, Source: r.Source,
		User: r.User.Username, UserName: r.User.Name, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, URL: r.WebURL}
	if r.Duration != nil {
		d := int(*r.Duration)
		p.Duration = &d
	}
	return p
}

type glRawJob struct {
	ID            int         `json:"id"`
	Name          string      `json:"name"`
	Stage         string      `json:"stage"`
	Status        string      `json:"status"`
	CreatedAt     *model.Time `json:"created_at"`
	StartedAt     *model.Time `json:"started_at"`
	FinishedAt    *model.Time `json:"finished_at"`
	WebURL        string      `json:"web_url"`
	AllowFailure  bool        `json:"allow_failure"`
	FailureReason string      `json:"failure_reason"`
	Duration      *float64    `json:"duration"`
}

func (r glRawJob) convert() GLJob {
	return GLJob{ID: r.ID, Name: r.Name, Stage: r.Stage, Status: r.Status, CreatedAt: r.CreatedAt, StartedAt: r.StartedAt,
		FinishedAt: r.FinishedAt, URL: r.WebURL, AllowFailure: r.AllowFailure, FailureReason: r.FailureReason, Duration: r.Duration}
}

type glRawDiff struct {
	OldPath     string `json:"old_path"`
	NewPath     string `json:"new_path"`
	NewFile     bool   `json:"new_file"`
	DeletedFile bool   `json:"deleted_file"`
	RenamedFile bool   `json:"renamed_file"`
	Diff        string `json:"diff"`
}

// convert 一個檔案的變更;+/- 行數從 diff 內容算
func (r glRawDiff) convert() GLFile {
	f := GLFile{OldPath: r.OldPath, NewPath: r.NewPath, Status: "modified"}
	switch {
	case r.NewFile:
		f.Status = "added"
	case r.DeletedFile:
		f.Status = "deleted"
	case r.RenamedFile:
		f.Status = "renamed"
	}
	for _, line := range strings.Split(r.Diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
		case strings.HasPrefix(line, "+"):
			f.Additions++
		case strings.HasPrefix(line, "-"):
			f.Deletions++
		}
	}
	return f
}

var (
	glANSIRe    = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	glSectionRe = regexp.MustCompile(`section_(start|end):\d+:[A-Za-z0-9_.\-]+(\[[^\]]*\])?`)
)

// glCleanTrace 拿掉 ANSI 顏色、GitLab 的 section 標記;\r 覆寫的進度列只留最後一段
func glCleanTrace(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		l = glSectionRe.ReplaceAllString(l, "")
		if j := strings.LastIndex(strings.TrimRight(l, "\r"), "\r"); j >= 0 {
			l = l[j+1:]
		}
		l = glANSIRe.ReplaceAllString(l, "")
		lines[i] = strings.TrimRight(l, "\r")
	}
	return strings.Join(lines, "\n")
}
