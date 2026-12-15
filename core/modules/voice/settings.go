package voice

import (
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"

	"omixor-core/model"
	"omixor-core/modules/internal/credhost"
	"omixor-core/service"
	"omixor-core/store"
)

// 組織的旁白發佈設定:要發佈到哪個網站(網址)、試聽音檔所在的 GCS bucket(選填)、是不是正式站(發佈確認的警語用)。
// 存在 store 的通用組織設定文件(OrgDoc,kind = voice);憑證(網站後台的管理員 token)不在這裡,走核心的組織憑證 write-only API(kind = voice,見 kinds.go)。
//
//	讀:組織成員
//	改:組織管理員;網址只收 https(連線規則由 core/egress 在連線當下檢查:內網位址要列在 OMIXOR_VOICE_ALLOWED_HOSTS)
//	isProduction 沒設過 = true(寧可多警告);舊 console 的規則一樣:它只影響畫面的確認警語,不限制能不能發佈

// docKind 存放用的 OrgDoc kind
const docKind = "voice"

const maxBaseURLLen = 200

// bucketRe GCS bucket 名稱(小寫英數、點、底線、減號,3 到 222 字;不驗證是否真的存在)
var bucketRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,220}[a-z0-9]$`)

// Settings 組織的設定。沒存過 = 空白預設(Saved = false)
type Settings struct {
	BaseURL      string `json:"baseUrl"`
	Bucket       string `json:"bucket"`
	IsProduction bool   `json:"isProduction"`

	Saved          bool             `json:"saved"`
	UpdatedAt      *model.Time      `json:"updatedAt,omitempty"`
	UpdatedBy      string           `json:"updatedBy,omitempty"`
	UpdatedByActor *model.ActorView `json:"updatedByActor,omitempty"`
}

// Configured 有網址才發佈得了
func (s Settings) Configured() bool { return s.BaseURL != "" }

// SettingsInput 修改設定:沒給(nil)的欄位不動;baseUrl、bucket 給空字串 = 清掉
type SettingsInput struct {
	BaseURL      *string `json:"baseUrl,omitempty"`
	Bucket       *string `json:"bucket,omitempty"`
	IsProduction *bool   `json:"isProduction,omitempty"`
}

// docData 存進 OrgDoc 的內容:只有設定本身(IsProduction 用指標,沒存過 = 預設 true)
type docData struct {
	BaseURL      string `json:"baseUrl"`
	Bucket       string `json:"bucket,omitempty"`
	IsProduction *bool  `json:"isProduction,omitempty"`
}

// normalizeBaseURL 網址:去空白,https、有主機、沒有帳密 / query / fragment,去掉結尾的 /;空字串回空字串(清掉)
func normalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	bad := func(why string) error {
		return service.Fail(400, "baseUrl must be an https URL like https://example.com (%s)", why)
	}
	if len(raw) > maxBaseURLLen {
		return "", bad("too long")
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "" || u.Hostname() == "":
		return "", bad("not a valid URL")
	case strings.ToLower(u.Scheme) != "https":
		return "", bad("only https is allowed")
	case u.User != nil:
		return "", bad("no user info")
	case u.RawQuery != "" || u.Fragment != "" || strings.Contains(raw, "?") || strings.Contains(raw, "#"):
		return "", bad("no query or fragment")
	}
	u.Scheme, u.Host = "https", strings.ToLower(u.Host)
	return strings.TrimRight(u.String(), "/"), nil
}

// cleanBucket bucket 名稱:去空白;空字串 = 清掉
func cleanBucket(raw string) (string, error) {
	b := strings.TrimSpace(raw)
	if b != "" && !bucketRe.MatchString(b) {
		return "", service.Fail(400, "bucket must be a Google Cloud Storage bucket name (lowercase letters, digits, dots, dashes and underscores)")
	}
	return b, nil
}

// apply 把輸入套到目前設定並檢查格式
func (in SettingsInput) apply(cur Settings) (Settings, error) {
	var err error
	if in.BaseURL != nil {
		if cur.BaseURL, err = normalizeBaseURL(*in.BaseURL); err != nil {
			return cur, err
		}
	}
	if in.Bucket != nil {
		if cur.Bucket, err = cleanBucket(*in.Bucket); err != nil {
			return cur, err
		}
	}
	if in.IsProduction != nil {
		cur.IsProduction = *in.IsProduction
	}
	return cur, nil
}

// docs 設定的存取(OrgDoc)與規則;權限、時鐘、稽核都用核心的
type docs struct{ svc *service.Service }

func (d docs) lock() func() {
	m := d.svc.ModuleLock(ModuleID)
	m.Lock()
	return m.Unlock
}

// load 讀組織的設定(不檢查權限);沒存過回空白預設(isProduction = true)
func (d docs) load(org string) (Settings, error) {
	doc, err := d.svc.Store.GetOrgDoc(org, docKind)
	if errors.Is(err, store.ErrNotFound) {
		return Settings{IsProduction: true}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	var x docData
	if err := json.Unmarshal(doc.Data, &x); err != nil {
		return Settings{}, err
	}
	by, who := d.svc.WhoPresent(doc.UpdatedBy)
	prod := x.IsProduction == nil || *x.IsProduction
	return Settings{BaseURL: x.BaseURL, Bucket: x.Bucket, IsProduction: prod, Saved: true, UpdatedAt: doc.UpdatedAt, UpdatedBy: by, UpdatedByActor: who}, nil
}

// Get 組織成員讀
func (d docs) Get(p *model.Principal, org string) (*Settings, error) {
	if err := d.svc.RequireViewer(p, org); err != nil {
		return nil, err
	}
	s, err := d.load(org)
	return &s, err
}

// Save 組織管理員改;回傳存好的設定
func (d docs) Save(p *model.Principal, org string, in SettingsInput) (*Settings, error) {
	if err := d.svc.RequireOrgAdmin(p, org); err != nil {
		return nil, err
	}
	defer d.lock()()
	cur, err := d.load(org)
	if err != nil {
		return nil, err
	}
	next, err := in.apply(cur)
	if err != nil {
		return nil, err
	}
	prod := next.IsProduction
	b, err := json.Marshal(docData{BaseURL: next.BaseURL, Bucket: next.Bucket, IsProduction: &prod})
	if err != nil {
		return nil, err
	}
	now, who := d.svc.NowTime(), d.svc.WhoActor(p)
	// 先存設定、再刪舊憑證:存失敗時憑證還在
	cleared, err := credhost.SaveThenDrop(
		func() error {
			return d.svc.Store.SaveOrgDoc(org, docKind, store.OrgDoc{Data: b, UpdatedAt: &now, UpdatedBy: who})
		},
		func() (bool, error) { return credhost.DropIfMoved(d.svc, p, org, CredKind, cur.BaseURL, next.BaseURL) },
	)
	if err != nil {
		return nil, err
	}
	d.svc.Audit(p, "integration.voice.save", org, map[string]any{"baseUrl": next.BaseURL, "bucket": next.Bucket, "isProduction": next.IsProduction, "credentialCleared": cleared})
	next.Saved, next.UpdatedAt = true, &now
	next.UpdatedBy, next.UpdatedByActor = d.svc.WhoPresent(who)
	return &next, nil
}
