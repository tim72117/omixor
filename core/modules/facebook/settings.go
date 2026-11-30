package facebook

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"omixor-core/model"
	"omixor-core/service"
	"omixor-core/store"
)

// 組織的粉絲專頁設定:Graph API 版本與要管理的專頁清單。存在 store 的通用組織設定文件(OrgDoc,kind = facebook);
// 憑證(各專頁的 Page access token)不在這裡,走核心的組織憑證 write-only API(kind = facebook,見 kinds.go)。
//
//	讀:組織成員
//	改:組織管理員
//
// 專頁清單 pages 是「要管理哪些專頁」的白名單,可以幫專頁取顯示名稱;空清單 = 憑證裡的專頁全部都管。
// 版本空白 = 預設(defaultAPIVersion)。

// docKind 存放用的 OrgDoc kind
const docKind = "facebook"

const (
	maxNameLen    = 100
	minAPIVersion = 21 // 舊 console 的規則:v21 以上
)

var versionRe = regexp.MustCompile(`^v(\d{1,2})\.(\d{1,2})$`)

// PageRef 要管理的一個專頁
type PageRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Settings 組織的設定。沒存過 = 空白預設(Saved = false)
type Settings struct {
	// APIVersion 使用者設定的版本(空白 = 用預設);EffectiveVersion 實際使用的
	APIVersion       string    `json:"apiVersion"`
	EffectiveVersion string    `json:"effectiveVersion"`
	Pages            []PageRef `json:"pages"`

	Saved          bool             `json:"saved"`
	UpdatedAt      *model.Time      `json:"updatedAt,omitempty"`
	UpdatedBy      string           `json:"updatedBy,omitempty"`
	UpdatedByActor *model.ActorView `json:"updatedByActor,omitempty"`
}

func (s Settings) version() string {
	if s.APIVersion == "" {
		return defaultAPIVersion
	}
	return s.APIVersion
}

// label 設定裡替專頁取的名稱(沒有回空字串)
func (s Settings) label(id string) string {
	for _, p := range s.Pages {
		if p.ID == id {
			return p.Name
		}
	}
	return ""
}

// SettingsInput 修改設定:沒給(nil)的欄位不動;apiVersion 給空字串 = 回到預設;pages 給空陣列 = 全部管理
type SettingsInput struct {
	APIVersion *string    `json:"apiVersion,omitempty"`
	Pages      *[]PageRef `json:"pages,omitempty"`
}

type docData struct {
	APIVersion string    `json:"apiVersion"`
	Pages      []PageRef `json:"pages"`
}

// validVersion v21 以上、格式 vNN.N
func validVersion(v string) bool {
	m := versionRe.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	n, _ := strconv.Atoi(m[1])
	return n >= minAPIVersion
}

func cleanName(raw string) (string, error) {
	n := strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, raw))
	if len([]rune(n)) > maxNameLen {
		return "", service.Fail(400, "page name must be at most %d characters", maxNameLen)
	}
	return n, nil
}

func cleanPages(in []PageRef) ([]PageRef, error) {
	if len(in) > maxPages {
		return nil, service.Fail(400, "at most %d pages", maxPages)
	}
	out := []PageRef{}
	seen := map[string]bool{}
	for _, p := range in {
		id := strings.TrimSpace(p.ID)
		if !pageIDRe.MatchString(id) {
			return nil, service.Fail(400, "each page id must be numeric")
		}
		if seen[id] {
			return nil, service.Fail(400, "duplicate page id")
		}
		seen[id] = true
		name, err := cleanName(p.Name)
		if err != nil {
			return nil, err
		}
		out = append(out, PageRef{ID: id, Name: name})
	}
	return out, nil
}

func (in SettingsInput) apply(cur docData) (docData, error) {
	if in.APIVersion != nil {
		v := strings.TrimSpace(*in.APIVersion)
		if v != "" && !validVersion(v) {
			return cur, service.Fail(400, "apiVersion must look like v24.0 (v%d.0 or newer)", minAPIVersion)
		}
		cur.APIVersion = v
	}
	if in.Pages != nil {
		pages, err := cleanPages(*in.Pages)
		if err != nil {
			return cur, err
		}
		cur.Pages = pages
	}
	return cur, nil
}

// docs 設定的存取(OrgDoc)與規則;權限、時鐘、稽核都用核心的
type docs struct{ svc *service.Service }

func (d docs) view(x docData) Settings {
	s := Settings{APIVersion: x.APIVersion, Pages: append([]PageRef{}, x.Pages...)}
	s.EffectiveVersion = s.version()
	return s
}

// load 讀組織的設定(不檢查權限);沒存過回空白預設
func (d docs) load(org string) (Settings, error) {
	doc, err := d.svc.Store.GetOrgDoc(org, docKind)
	if errors.Is(err, store.ErrNotFound) {
		return d.view(docData{}), nil
	}
	if err != nil {
		return Settings{}, err
	}
	var x docData
	if err := json.Unmarshal(doc.Data, &x); err != nil {
		return Settings{}, err
	}
	s := d.view(x)
	s.Saved, s.UpdatedAt = true, doc.UpdatedAt
	s.UpdatedBy, s.UpdatedByActor = d.svc.WhoPresent(doc.UpdatedBy)
	return s, nil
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
	m := d.svc.ModuleLock(ModuleID)
	m.Lock()
	defer m.Unlock()
	cur, err := d.load(org)
	if err != nil {
		return nil, err
	}
	next, err := in.apply(docData{APIVersion: cur.APIVersion, Pages: cur.Pages})
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(next)
	if err != nil {
		return nil, err
	}
	now, who := d.svc.NowTime(), d.svc.WhoActor(p)
	if err := d.svc.Store.SaveOrgDoc(org, docKind, store.OrgDoc{Data: b, UpdatedAt: &now, UpdatedBy: who}); err != nil {
		return nil, err
	}
	d.svc.Audit(p, "integration.facebook.save", org, map[string]any{"apiVersion": next.APIVersion, "pages": len(next.Pages)})
	out := d.view(next)
	out.Saved, out.UpdatedAt = true, &now
	out.UpdatedBy, out.UpdatedByActor = d.svc.WhoPresent(who)
	return &out, nil
}
