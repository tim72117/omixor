package jira

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"omixor-core/service"
)

// Jira 的讀取:專案清單、搜尋(Cloud 的 /rest/api/2/search/jql 用 nextPageToken 分頁;沒有這個端點(404/405/410)的
// Server / Data Center 改用 /rest/api/2/search 的 startAt 分頁)、留言。每次呼叫只讀一頁,下一頁用 cursor 接著讀。

// searchFields 搜尋要帶回來的欄位(同舊 console)
const searchFields = "summary,description,status,priority,labels,created,updated,resolutiondate,reporter,creator,comment,issuetype,attachment"

// 讀取上限
const (
	maxProjects       = 1000
	maxCommentsPerKey = 200 // 每筆 Issue 最多取幾則留言(超過的截掉並在結果裡警告)
	commentPage       = 100
)

// flex 字串或數字都收(Jira 的 id 有的版本是字串、有的是數字)
type flex string

func (f *flex) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*f = flex(s)
		return nil
	}
	var n json.Number
	if json.Unmarshal(b, &n) == nil {
		*f = flex(n.String())
		return nil
	}
	*f = ""
	return nil
}

type rawUser struct {
	DisplayName  string `json:"displayName"`
	Name         string `json:"name"`
	EmailAddress string `json:"emailAddress"`
}

type rawComment struct {
	ID      flex    `json:"id"`
	Author  rawUser `json:"author"`
	Body    any     `json:"body"`
	Created string  `json:"created"`
}

type rawAttachment struct {
	ID       flex   `json:"id"`
	Filename string `json:"filename"`
	MimeType string `json:"mimeType"`
	Size     int64  `json:"size"`
	Content  string `json:"content"`
}

type rawIssue struct {
	Key    string `json:"key"`
	Fields struct {
		Summary     string `json:"summary"`
		Description any    `json:"description"`
		Status      struct {
			StatusCategory struct {
				Key string `json:"key"`
			} `json:"statusCategory"`
		} `json:"status"`
		Priority struct {
			Name string `json:"name"`
		} `json:"priority"`
		Labels         []string `json:"labels"`
		Created        string   `json:"created"`
		Updated        string   `json:"updated"`
		ResolutionDate string   `json:"resolutiondate"`
		Reporter       rawUser  `json:"reporter"`
		Creator        rawUser  `json:"creator"`
		IssueType      struct {
			Name string `json:"name"`
		} `json:"issuetype"`
		Comment struct {
			Comments []rawComment `json:"comments"`
			Total    int          `json:"total"`
		} `json:"comment"`
		Attachment []rawAttachment `json:"attachment"`
	} `json:"fields"`
}

// textOf wiki 標記或純文字的欄位(API v2 都是字串);其他型別(例如 v3 的 ADF 物件)不轉換,當作空白
func textOf(v any) string {
	s, _ := v.(string)
	return s
}

// ---- 專案 ----

// Project 可以匯入的專案
type Project struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

func (c *session) projects(ctx context.Context) ([]Project, error) {
	var list []Project
	if err := c.getJSON(ctx, "/rest/api/2/project", &list); err != nil {
		return nil, err
	}
	out := make([]Project, 0, len(list))
	for _, p := range list {
		if p.Key != "" {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	if len(out) > maxProjects {
		out = out[:maxProjects]
	}
	return out, nil
}

// ---- 搜尋與分頁游標 ----

// cursor 下一頁的位置。不透明字串(base64 的 JSON):綁查詢的雜湊,查詢換了的舊游標會被拒絕
type cursor struct {
	H string `json:"h"`
	M string `json:"m"` // c = Cloud(nextPageToken)、d = Server / Data Center(startAt)
	T string `json:"t,omitempty"`
	S int    `json:"s,omitempty"`
}

const maxCursorLen = 2048

func queryHash(jql string) string {
	sum := sha256.Sum256([]byte(jql))
	return hex.EncodeToString(sum[:6])
}

func (c cursor) encode() string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeCursor 空字串 = 第一頁(回 nil)。格式不對或不是這個查詢的游標 400
func decodeCursor(s, jql string) (*cursor, error) {
	if s == "" {
		return nil, nil
	}
	bad := service.Fail(400, "cursor is invalid or belongs to a different query; start again without a cursor")
	if len(s) > maxCursorLen {
		return nil, bad
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, bad
	}
	var c cursor
	if json.Unmarshal(b, &c) != nil || c.H != queryHash(jql) || (c.M != "c" && c.M != "d") || c.S < 0 || c.S > 10_000_000 || len(c.T) > 1000 {
		return nil, bad
	}
	return &c, nil
}

// page 一頁搜尋結果。Total < 0 = Jira 沒說;Next 是下一頁的游標(空 = 沒有了)
type page struct {
	Issues []rawIssue
	Total  int
	Next   string
}

// search 讀一頁(最多 max 筆)。cur = nil 從頭:先試 Cloud 的端點,沒有再退到舊端點
func (c *session) search(ctx context.Context, jql string, max int, cur *cursor) (*page, error) {
	if cur == nil || cur.M == "c" {
		q := url.Values{"jql": {jql}, "fields": {searchFields}, "maxResults": {strconv.Itoa(max)}}
		if cur != nil && cur.T != "" {
			q.Set("nextPageToken", cur.T)
		}
		r, err := c.get(ctx, "/rest/api/2/search/jql?"+q.Encode(), "application/json")
		if err != nil {
			return nil, err
		}
		switch {
		case cur == nil && (r.Status == http.StatusNotFound || r.Status == http.StatusMethodNotAllowed || r.Status == http.StatusGone):
			return c.searchLegacy(ctx, jql, max, 0)
		case !r.OK():
			return nil, searchErr(r.Status, r.Body)
		}
		var d struct {
			Issues        []rawIssue `json:"issues"`
			NextPageToken string     `json:"nextPageToken"`
			IsLast        bool       `json:"isLast"`
		}
		if json.Unmarshal(r.Body, &d) != nil {
			return nil, errFormat
		}
		p := &page{Issues: d.Issues, Total: -1}
		if d.NextPageToken != "" && !d.IsLast && len(d.Issues) > 0 {
			p.Next = cursor{H: queryHash(jql), M: "c", T: d.NextPageToken}.encode()
		}
		return p, nil
	}
	return c.searchLegacy(ctx, jql, max, cur.S)
}

func (c *session) searchLegacy(ctx context.Context, jql string, max, start int) (*page, error) {
	q := url.Values{"jql": {jql}, "fields": {searchFields}, "maxResults": {strconv.Itoa(max)}, "startAt": {strconv.Itoa(start)}}
	r, err := c.get(ctx, "/rest/api/2/search?"+q.Encode(), "application/json")
	if err != nil {
		return nil, err
	}
	if !r.OK() {
		return nil, searchErr(r.Status, r.Body)
	}
	var d struct {
		Issues []rawIssue `json:"issues"`
		Total  int        `json:"total"`
	}
	if json.Unmarshal(r.Body, &d) != nil {
		return nil, errFormat
	}
	p := &page{Issues: d.Issues, Total: d.Total}
	if next := start + len(d.Issues); len(d.Issues) > 0 && next < d.Total {
		p.Next = cursor{H: queryHash(jql), M: "d", S: next}.encode()
	}
	return p, nil
}

// searchErr 搜尋失敗:400 多半是 JQL 的問題,帶 Jira 的說明(截短,JQL 不是機密);其他同 statusErr
func searchErr(status int, body []byte) error {
	if status != http.StatusBadRequest {
		return statusErr(status)
	}
	var e struct {
		ErrorMessages []string `json:"errorMessages"`
	}
	msg := ""
	if json.Unmarshal(body, &e) == nil && len(e.ErrorMessages) > 0 {
		msg = ": " + clip(strings.TrimSpace(e.ErrorMessages[0]), 200)
	}
	return service.Fail(400, "Jira rejected the query%s", msg)
}

// ---- 留言 ----

// comments 一筆 Issue 的留言(最多 maxCommentsPerKey 則)。搜尋結果帶的留言不完整時另外分頁讀完。
// truncated = 有被截掉
func (c *session) comments(ctx context.Context, is rawIssue) (list []rawComment, truncated bool, err error) {
	cm := is.Fields.Comment
	list = cm.Comments
	if cm.Total > len(list) {
		list = nil
		for start := 0; len(list) < maxCommentsPerKey; {
			if err := ctx.Err(); err != nil {
				return nil, false, err
			}
			q := url.Values{"startAt": {strconv.Itoa(start)}, "maxResults": {strconv.Itoa(commentPage)}}
			var d struct {
				Comments []rawComment `json:"comments"`
				Total    int          `json:"total"`
			}
			if err := c.getJSON(ctx, "/rest/api/2/issue/"+url.PathEscape(is.Key)+"/comment?"+q.Encode(), &d); err != nil {
				return nil, false, err
			}
			list = append(list, d.Comments...)
			start += len(d.Comments)
			if len(d.Comments) == 0 || start >= d.Total {
				if d.Total > maxCommentsPerKey {
					truncated = true
				}
				break
			}
			truncated = start < d.Total
		}
	}
	if len(list) > maxCommentsPerKey {
		list, truncated = list[:maxCommentsPerKey], true
	}
	return list, truncated, nil
}

// parseTime Jira 的時間格式 2024-01-02T03:04:05.000+0800
func parseTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, l := range []string{"2006-01-02T15:04:05.000-0700", "2006-01-02T15:04:05-0700", time.RFC3339Nano, "2006-01-02"} {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
