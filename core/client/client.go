// Package client 連線上的 omixor server(omixor CLI、omixor-mcp 等用)。操作和 service 對應。
package client

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"omixor-core/model"
	"omixor-core/service"
)

// Error 伺服器回的錯誤(Status 是 HTTP 狀態碼;0 是連不上)
type Error struct {
	Status int
	Msg    string
	// Data 伺服器回應裡 error 以外的欄位(例如刪角色 409 的 code、taskCounts、total);沒有是 nil
	Data map[string]any
	// cause 連不上時的原始錯誤(含後端位址、dial tcp 資訊):只進 log,不對外(見 Cause、httperr.Causer)
	cause error
}

func (e *Error) Error() string { return e.Msg }

// Cause 連不上時的原始錯誤(httperr.Causer:對外只給固定句子,原文進 log);伺服器回的錯誤沒有
func (e *Error) Cause() error { return e.cause }

// HTTPError 伺服器回的錯誤是給使用者看的訊息(httperr.Public):狀態碼是伺服器回的(0 = 連不上)、Data 是 error 以外的欄位
func (e *Error) HTTPError() (int, map[string]any) { return e.Status, e.Data }

// Status 錯誤的 HTTP 狀態碼(連不上或不是伺服器的錯誤是 0)
func Status(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

type Client struct {
	Base string
	// Token 每次請求時取得目前的 omixor token
	Token func() string
	// Refresh 收到 401 時換一個新的 token(例如用 evoleap 的登入重新換);nil 表示不重試
	Refresh func(stale string) (string, error)
	HTTP    *http.Client
}

func New(base string) *Client {
	return &Client{Base: strings.TrimRight(base, "/"), HTTP: &http.Client{Timeout: 15 * time.Second}}
}

func esc(s string) string { return url.PathEscape(s) }

// Do 送出請求;out 給 nil 不解析。result 包在 {"result": …} 時自動拆開
func (c *Client) Do(method, path string, body, out any) error {
	var payload []byte
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	send := func(token string) (int, []byte, error) {
		var rd io.Reader
		if payload != nil {
			rd = bytes.NewReader(payload)
		}
		req, err := http.NewRequest(method, c.Base+path, rd)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Accept", "application/json")
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		hc := c.HTTP
		if hc == nil {
			hc = http.DefaultClient
		}
		resp, err := hc.Do(req)
		if err != nil {
			return 0, nil, &Error{Msg: "連不到 omixor server,請確認網路與伺服器位址", cause: fmt.Errorf("連不到 omixor server(%s):%w", c.Base, err)}
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		return resp.StatusCode, b, err
	}
	token := ""
	if c.Token != nil {
		token = c.Token()
	}
	if token == "" && c.Refresh != nil {
		t, err := c.Refresh("")
		if err != nil {
			return err
		}
		token = t
	}
	status, b, err := send(token)
	if err != nil {
		return err
	}
	if status == 401 && c.Refresh != nil {
		t, err := c.Refresh(token)
		if err != nil {
			return err
		}
		if status, b, err = send(t); err != nil {
			return err
		}
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  string          `json:"error"`
	}
	_ = json.Unmarshal(b, &env)
	if env.Error != "" {
		e := &Error{Status: status, Msg: env.Error}
		var all map[string]any
		if json.Unmarshal(b, &all) == nil {
			delete(all, "error")
			delete(all, "result")
			if len(all) > 0 {
				e.Data = all
			}
		}
		return e
	}
	if status/100 != 2 {
		return &Error{Status: status, Msg: fmt.Sprintf("omixor server 回應不對(HTTP %d)", status)}
	}
	if out == nil {
		return nil
	}
	if env.Result != nil {
		return json.Unmarshal(env.Result, out)
	}
	return json.Unmarshal(b, out)
}

// ---- 授權 ----

func (c *Client) LoginWithEvoleap(evoToken, device string) (*service.LoginResult, error) {
	var r service.LoginResult
	err := c.Do("POST", "/api/auth/evoleap", map[string]any{"token": evoToken, "device": device}, &r)
	return &r, err
}

// LoginWithLDAP 用目錄帳號密碼換 omixor token(伺服器有啟用 LDAP 才行)。密碼只放在這個請求的內容裡
func (c *Client) LoginWithLDAP(username, password, device string) (*service.LoginResult, error) {
	var r service.LoginResult
	err := c.Do("POST", "/api/auth/ldap", map[string]any{"username": username, "password": password, "device": device}, &r)
	return &r, err
}

type Me struct {
	User  model.User  `json:"user"`
	Token model.Token `json:"token"`
}

func (c *Client) Me() (*Me, error) {
	var m Me
	err := c.Do("GET", "/api/auth/me", nil, &m)
	return &m, err
}

// CreatePairCode 產生手機配對碼(已登入)
func (c *Client) CreatePairCode() (*service.PairCode, error) {
	var r service.PairCode
	return &r, c.Do("POST", "/api/auth/pair", map[string]any{}, &r)
}

// ClaimPairCode 用配對碼換 token(不用登入)
func (c *Client) ClaimPairCode(code, device string) (*service.LoginResult, error) {
	var r service.LoginResult
	err := c.Do("POST", "/api/auth/pair/claim", map[string]any{"code": code, "device": device}, &r)
	return &r, err
}

func (c *Client) Logout() error { return c.Do("POST", "/api/auth/logout", map[string]any{}, nil) }

// ---- 組織 ----

func (c *Client) ListOrgs() ([]model.Org, error) {
	var l []model.Org
	return l, c.Do("GET", "/api/orgs", nil, &l)
}

func (c *Client) CreateOrg(id, name string) (*model.Org, error) {
	return c.CreateOrgWith(model.Org{ID: id, Name: name})
}

// CreateOrgWith 建立組織,含圖示、顏色、備註
func (c *Client) CreateOrgWith(in model.Org) (*model.Org, error) {
	var o model.Org
	return &o, c.Do("POST", "/api/orgs", map[string]any{"id": in.ID, "name": in.Name, "symbol": in.Symbol, "color": in.Color, "note": in.Note}, &o)
}

// UpdateOrg 修改組織的名稱、圖示、顏色、備註(id 不能改)
func (c *Client) UpdateOrg(in model.Org) (*model.Org, error) {
	var o model.Org
	return &o, c.Do("PUT", "/api/orgs/"+esc(in.ID), map[string]any{"name": in.Name, "symbol": in.Symbol, "color": in.Color, "note": in.Note}, &o)
}

// DeleteOrg 刪除組織,連成員與 Issue 一起刪掉(伺服器管理員;不能復原)
func (c *Client) DeleteOrg(id string) error {
	return c.Do("POST", "/api/orgs/"+esc(id)+"/delete", map[string]any{}, nil)
}

func (c *Client) ListMembers(org string) ([]model.Member, error) {
	var l []model.Member
	return l, c.Do("GET", "/api/orgs/"+esc(org)+"/members", nil, &l)
}

// ListActors 組織看得到的 actor(使用者、角色、系統);kind、q(handle 或名稱前綴)、status 都可空
func (c *Client) ListActors(org, kind, q, status string) ([]service.ActorListItem, error) {
	v := url.Values{}
	for k, x := range map[string]string{"kind": kind, "q": q, "status": status} {
		if x != "" {
			v.Set(k, x)
		}
	}
	path := "/api/orgs/" + esc(org) + "/actors"
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	var l []service.ActorListItem
	return l, c.Do("GET", path, nil, &l)
}

func (c *Client) SaveMember(org, email, role string) (*model.Member, error) {
	var m model.Member
	return &m, c.Do("POST", "/api/orgs/"+esc(org)+"/members", map[string]any{"email": email, "role": role}, &m)
}

func (c *Client) RemoveMember(org, email string) error {
	return c.Do("POST", "/api/orgs/"+esc(org)+"/members/remove", map[string]any{"email": email}, nil)
}

// ---- Issue ----

func (c *Client) issues(org string) string { return "/api/orgs/" + esc(org) + "/issues" }

func (c *Client) ListIssues(org string) ([]model.Issue, error) {
	var l []model.Issue
	return l, c.Do("GET", c.issues(org), nil, &l)
}

// ListIssuesByRepo 只取標記某倉庫的 Issue(伺服器端 ?repo= 篩選;repo 空字串 = 全部)
func (c *Client) ListIssuesByRepo(org, repo string) ([]model.Issue, error) {
	path := c.issues(org)
	if repo != "" {
		path += "?repo=" + url.QueryEscape(repo)
	}
	var l []model.Issue
	return l, c.Do("GET", path, nil, &l)
}

// QueryIssues 依條件篩選、排序的 Issue(伺服器端 GET …/issues?q=&status=…;規則見 model.QueryIssues;零值 = 全部)
func (c *Client) QueryIssues(org string, q model.IssueQuery) ([]model.Issue, error) {
	path := c.issues(org)
	if v := q.Values(); len(v) > 0 {
		path += "?" + v.Encode()
	}
	var l []model.Issue
	return l, c.Do("GET", path, nil, &l)
}

// IssueBoard 看板(GET …/issues/board;規則見 model.BuildIssueBoard)
func (c *Client) IssueBoard(org string, q model.IssueQuery) (*model.IssueBoard, error) {
	path := c.issues(org) + "/board"
	q.Status, q.Sort = "", ""
	if v := q.Values(); len(v) > 0 {
		path += "?" + v.Encode()
	}
	var b model.IssueBoard
	if err := c.Do("GET", path, nil, &b); err != nil {
		return nil, err
	}
	return &b, nil
}

func (c *Client) GetIssue(org, id string) (*model.Issue, error) {
	var i model.Issue
	return &i, c.Do("GET", c.issues(org)+"/"+esc(id), nil, &i)
}

func (c *Client) CreateIssue(org string, in service.IssueInput) (*model.Issue, error) {
	var i model.Issue
	return &i, c.Do("POST", c.issues(org), in, &i)
}

func (c *Client) UpdateIssue(org, id string, in service.IssuePatch) (*model.Issue, error) {
	var i model.Issue
	return &i, c.Do("POST", c.issues(org)+"/"+esc(id), in, &i)
}

// AddIssueComment 新增一則留言(只附加這一則),回傳新增後的 Issue
func (c *Client) AddIssueComment(org, id string, in service.CommentInput) (*model.Issue, error) {
	var i model.Issue
	return &i, c.Do("POST", c.issues(org)+"/"+esc(id)+"/comments", in, &i)
}

// AcceptIssue 接受 Issue(呼叫者成為負責人、Issue 進行中);ReleaseIssue 放回(取消負責人、退回待處理)
func (c *Client) AcceptIssue(org, id string) (*model.Issue, error) {
	var i model.Issue
	return &i, c.Do("POST", c.issues(org)+"/"+esc(id)+"/accept", map[string]any{}, &i)
}

func (c *Client) ReleaseIssue(org, id string) (*model.Issue, error) {
	var i model.Issue
	return &i, c.Do("POST", c.issues(org)+"/"+esc(id)+"/release", map[string]any{}, &i)
}

// DeleteIssue 丟進垃圾桶(軟刪除)
func (c *Client) DeleteIssue(org, id string) error {
	return c.Do("POST", c.issues(org)+"/"+esc(id)+"/delete", map[string]any{}, nil)
}

// RestoreIssue 從垃圾桶拿回來(組織管理員)
func (c *Client) RestoreIssue(org, id string) (*model.Issue, error) {
	var i model.Issue
	return &i, c.Do("POST", c.issues(org)+"/"+esc(id)+"/restore", map[string]any{}, &i)
}

// PurgeIssue 永久刪除(組織管理員)
func (c *Client) PurgeIssue(org, id string) error {
	return c.Do("POST", c.issues(org)+"/"+esc(id)+"/purge", map[string]any{}, nil)
}

func (c *Client) ExportIssues(org string) ([]model.Issue, error) {
	var l []model.Issue
	return l, c.Do("GET", c.issues(org)+"/export", nil, &l)
}

func (c *Client) ImportIssues(org string, list []model.Issue) (*model.ImportResult, error) {
	var r model.ImportResult
	return &r, c.Do("POST", c.issues(org)+"/import", map[string]any{"issues": list}, &r)
}

// ---- 伺服器管理 ----

func (c *Client) ListUsers() ([]model.User, error) {
	var l []model.User
	return l, c.Do("GET", "/api/admin/users", nil, &l)
}

// SchemaCheck 資料庫結構檢核(伺服器管理員)
func (c *Client) SchemaCheck() (*model.SchemaReport, error) {
	var r model.SchemaReport
	if err := c.Do("GET", "/api/system/schema-check", nil, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *Client) SaveUser(email string, role *string, disabled *bool) (*model.User, error) {
	body := map[string]any{"email": email}
	if role != nil {
		body["role"] = *role
	}
	if disabled != nil {
		body["disabled"] = *disabled
	}
	var u model.User
	return &u, c.Do("POST", "/api/admin/users", body, &u)
}

func (c *Client) ListTokens() ([]model.Token, error) {
	var l []model.Token
	return l, c.Do("GET", "/api/admin/tokens", nil, &l)
}

func (c *Client) RevokeToken(id string) error {
	return c.Do("POST", "/api/admin/tokens/"+esc(id)+"/revoke", map[string]any{}, nil)
}

func (c *Client) ListAudit(limit int) ([]model.AuditEntry, error) {
	var l []model.AuditEntry
	return l, c.Do("GET", fmt.Sprintf("/api/admin/audit?limit=%d", limit), nil, &l)
}

// ---- 附件 ----

// SaveAttachment 上傳一張圖(PNG、JPEG、GIF、WebP),回傳附件 id
func (c *Client) SaveAttachment(org string, data []byte) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	err := c.Do("POST", "/api/orgs/"+esc(org)+"/attachments", map[string]string{"data": base64.StdEncoding.EncodeToString(data)}, &out)
	return out.ID, err
}

// GetAttachment 讀一張圖,回傳內容與 MIME 類型
func (c *Client) GetAttachment(org, id string) ([]byte, string, error) {
	var out struct {
		Type string `json:"type"`
		Data string `json:"data"`
	}
	if err := c.Do("GET", "/api/orgs/"+esc(org)+"/attachments/"+esc(id), nil, &out); err != nil {
		return nil, "", err
	}
	b, err := base64.StdEncoding.DecodeString(out.Data)
	return b, out.Type, err
}
