package jira

import (
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"strings"
	"unicode"

	"omixor-core/model"
	"omixor-core/service"
	"omixor-core/store"
)

// 組織的 Jira 設定(非機密:網址與登入用 email)。憑證(API token / 個人存取權杖)另外存在 core/orgcreds(kind = jira,加密、write-only)。
//
//	讀:組織成員
//	改:組織管理員。網址換了會一併刪掉已存的憑證(避免之前存的憑證被送去新的主機)
//
// 存放:核心 store 的通用組織設定文件(GetOrgDoc / SaveOrgDoc),kind = jira;data 只有設定本身(不含 saved、updatedAt、updatedBy)。

const (
	docKind    = "jira"
	maxEmail   = 254
	maxBaseURL = 300
)

// Settings 組織的 Jira 設定(給呼叫端看的樣子)
type Settings struct {
	BaseURL string `json:"baseUrl"`
	// Email 登入用的帳號 email(Jira Cloud 必填:憑證是 email:API token);只是提示用,憑證本身不在這裡
	Email string `json:"email,omitempty"`
	// IsCloud 網址是 Jira Cloud(*.atlassian.net、*.jira.com):用 email + API token;其他用個人存取權杖(Server / Data Center)
	IsCloud        bool             `json:"isCloud"`
	Saved          bool             `json:"saved"`
	UpdatedAt      *model.Time      `json:"updatedAt,omitempty"`
	UpdatedBy      string           `json:"updatedBy,omitempty"`
	UpdatedByActor *model.ActorView `json:"updatedByActor,omitempty"`
}

// SettingsInput 修改設定(整份取代)
type SettingsInput struct {
	BaseURL string `json:"baseUrl"`
	Email   string `json:"email,omitempty"`
}

// storedSettings 存在文件裡的內容
type storedSettings struct {
	BaseURL string `json:"baseUrl"`
	Email   string `json:"email,omitempty"`
}

// IsCloudURL 網址是 Jira Cloud
func IsCloudURL(base string) bool {
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return strings.HasSuffix(h, ".atlassian.net") || strings.HasSuffix(h, ".jira.com")
}

// browseCuts 畫面網址裡的這些片段之後都不是 API 的根
var browseCuts = []string{"/browse/", "/jira/", "/projects/", "/secure/", "/issues/"}

// NormalizeBaseURL 只留 https://host[:port][/context](去掉 /browse/…、/jira/… 這類畫面網址、query 與結尾的 /);
// 沒寫 scheme 補 https;http、帳密、沒有主機都不收。結果和舊 console 的格式一致(Issue 連結 = <結果>/browse/<KEY>)。
// allowedHosts 是維運者允許的內網主機:直接寫內網 IP 或 localhost 只有在名單內才收(其餘檢查在連線當下,見 core/egress)
func NormalizeBaseURL(raw string, allowedHosts []string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", service.Fail(400, "baseUrl is required, for example https://your-team.atlassian.net")
	}
	if len(s) > maxBaseURL {
		return "", service.Fail(400, "baseUrl is too long")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return "", service.Fail(400, "baseUrl is not a valid URL, for example https://your-team.atlassian.net")
	}
	switch {
	case u.Scheme != "https":
		return "", service.Fail(400, "baseUrl must use https")
	case u.User != nil:
		return "", service.Fail(400, "baseUrl must not contain a user name or password")
	}
	host := strings.ToLower(u.Hostname())
	if privateLiteral(host) && !containsFold(allowedHosts, host) {
		return "", service.Fail(400, "baseUrl points to a private or local address; the operator must list the host in OMIXOR_JIRA_ALLOWED_HOSTS first")
	}
	p := u.EscapedPath()
	for _, cut := range browseCuts {
		if i := strings.Index(p, cut); i >= 0 {
			p = p[:i]
		}
	}
	hostPort := host
	if strings.Contains(host, ":") {
		hostPort = "[" + host + "]"
	}
	if port := u.Port(); port != "" {
		hostPort += ":" + port
	}
	return "https://" + hostPort + strings.TrimRight(p, "/"), nil
}

// privateLiteral 主機是不該直接連的字面位址(IP 字面值的內網、迴圈、link-local,或 localhost 名稱)
func privateLiteral(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast()
}

func checkEmail(raw string) (string, error) {
	e := strings.TrimSpace(raw)
	switch {
	case len(e) > maxEmail:
		return "", service.Fail(400, "email is too long")
	case strings.ContainsAny(e, ": ") || strings.IndexFunc(e, unicode.IsControl) >= 0:
		return "", service.Fail(400, "email must not contain a colon, spaces or control characters")
	}
	return e, nil
}

// svc 模組的服務層:包核心的 service.Service(權限、稽核、時鐘、store 都用核心的)
type svc struct {
	Svc  *service.Service
	conf Config
}

func newSvc(s *service.Service) *svc { return &svc{Svc: s, conf: loadConfig()} }

// lock 設定的「讀了再改」在這把鎖裡(單一程式內;見 service.ModuleLock)
func (s *svc) lock() func() {
	m := s.Svc.ModuleLock(ModuleID)
	m.Lock()
	return m.Unlock
}

// load 讀設定(不檢查權限;呼叫端先檢查);沒存過回空白(Saved = false)
func (s *svc) load(org string) (Settings, error) {
	d, err := s.Svc.Store.GetOrgDoc(org, docKind)
	if errors.Is(err, store.ErrNotFound) {
		return Settings{}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	var st storedSettings
	if err := json.Unmarshal(d.Data, &st); err != nil {
		return Settings{}, err
	}
	by, who := s.Svc.WhoPresent(d.UpdatedBy)
	return Settings{BaseURL: st.BaseURL, Email: st.Email, IsCloud: IsCloudURL(st.BaseURL), Saved: true, UpdatedAt: d.UpdatedAt, UpdatedBy: by, UpdatedByActor: who}, nil
}

// GetSettings 組織成員讀
func (s *svc) GetSettings(p *model.Principal, org string) (*Settings, error) {
	if err := s.Svc.RequireViewer(p, org); err != nil {
		return nil, err
	}
	x, err := s.load(org)
	if err != nil {
		return nil, err
	}
	return &x, nil
}

// SaveSettings 組織管理員改;網址和原本的不同時,刪掉已存的憑證
func (s *svc) SaveSettings(p *model.Principal, org string, in SettingsInput) (*Settings, error) {
	if err := s.Svc.RequireOrgAdmin(p, org); err != nil {
		return nil, err
	}
	base, err := NormalizeBaseURL(in.BaseURL, s.conf.AllowedHosts)
	if err != nil {
		return nil, err
	}
	email, err := checkEmail(in.Email)
	if err != nil {
		return nil, err
	}
	defer s.lock()()
	cur, err := s.load(org)
	if err != nil {
		return nil, err
	}
	now := s.Svc.NowTime()
	by := s.Svc.WhoActor(p)
	data, _ := json.Marshal(storedSettings{BaseURL: base, Email: email})
	if err := s.Svc.Store.SaveOrgDoc(org, docKind, store.OrgDoc{Data: data, UpdatedAt: &now, UpdatedBy: by}); err != nil {
		return nil, err
	}
	cleared := false
	if cur.BaseURL != "" && cur.BaseURL != base {
		// 憑證是對舊網址驗證過的;不刪的話,換成別的主機後下一次讀取就會把它送過去
		if err := s.Svc.Store.DeleteOrgSecret(org, CredKind); err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		cleared = true
	}
	s.Svc.Audit(p, "integration.jira.save", org, map[string]any{"baseUrl": base, "credentialCleared": cleared})
	by2, who := s.Svc.WhoPresent(by)
	return &Settings{BaseURL: base, Email: email, IsCloud: IsCloudURL(base), Saved: true, UpdatedAt: &now, UpdatedBy: by2, UpdatedByActor: who}, nil
}
