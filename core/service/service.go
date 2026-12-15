// Package service 是核心的商業邏輯與權限(登入與 token 驗證在 auth.go):授權、組織與成員、Issue。HTTP(api)與 omixor-web 內建模式都呼叫這一層。
//
// 權限:
//   - 伺服器管理員(users.role = admin):所有組織的所有操作,管使用者、token、操作紀錄,建立組織
//   - 組織管理員(org_members.role = admin):自己組織的 Issue 與成員、匯出匯入
//   - 組織成員:自己組織的 Issue 與文件櫃的文件;作者一律是自己(不能冒名)
//   - 文件櫃的結構:組織管理員(見 cabinet.go)
//   - 不是成員:403
package service

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"omixor-core/errmask"
	"omixor-core/ldapauth"
	"omixor-core/model"
	"omixor-core/rnd"
	"omixor-core/secretbox"
	"omixor-core/store"
)

const TokenPrefix = model.UserTokenPrefix

// Error 帶 HTTP 狀態碼的錯誤(api 照它回應;omixor-web 內建模式照訊息顯示)
type Error struct {
	Code int
	Msg  string
	Data map[string]any // 額外要回給呼叫端的欄位(例如版本衝突的 currentVersion);api 併進回應的最上層
}

func (e *Error) Error() string { return e.Msg }

func fail(code int, format string, a ...any) error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, a...)}
}

// Code 錯誤的 HTTP 狀態碼(不是 *Error 時是 500;資料庫外鍵錯誤:仍被參照 ErrInUse → 409,指向不存在 ErrBadRef → 400)
// 對外的狀態碼規則以 core/httperr 為準(httperr 會 import service,這裡不能轉呼叫,否則循環);
// httperr 的測試(TestCodeMatchesService)確保兩邊對同一個錯誤的狀態碼一致。
func Code(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	switch {
	case errors.Is(err, store.ErrInUse), errors.Is(err, store.ErrVersionConflict), errors.Is(err, store.ErrLocked):
		return 409
	case errors.Is(err, store.ErrBadRef), errors.Is(err, store.ErrProjectNoKey):
		return 400
	case errors.Is(err, store.ErrNotFound):
		return 404
	}
	return 500
}

// auditErrText 寫進稽核紀錄的錯誤文字:資料庫錯誤、路徑、連線位址等內部細節換成通用訊息(原文進 log,去掉換行),其他照原訊息。
// (和 httperr 同一份判斷,放在不依賴 service 的 errmask;httperr 本身 import service,這裡不能反過來用它)
func auditErrText(err error) string {
	if m, ok := errmask.Mask(err, true); ok {
		log.Printf("稽核紀錄的錯誤原文(紀錄裡已改成通用訊息):%s", strings.NewReplacer("\r", `\r`, "\n", `\n`).Replace(err.Error()))
		return m
	}
	return err.Error()
}

// oauthStore OAuth 資料用的存放:有指定 OAuth 就用它,否則用 Store
func (s *Service) oauthStore() store.OAuthStore {
	if s.OAuth != nil {
		return s.OAuth
	}
	return s.Store
}

type Service struct {
	Store store.Store
	// DeleteOrgGuard 宿主對刪組織的限制與收尾(nil = 沒有):可以不呼叫 del 直接拒絕,del 成功之後清自己的紀錄
	DeleteOrgGuard func(org string, del func() error) error
	// HostUserEmail 宿主固定建立、移除不掉的使用者(omixor-local 的本機使用者;空 = 沒有)。
	// 只影響目錄登入對不上他時給的說明(見 identity.go)
	HostUserEmail string
	// OAuth OAuth 授權資料的存放(client、授權碼、token、CSRF、登入交易);nil = 用 Store(雲端的預設)。
	// 宿主要把 OAuth 資料放在別處時才設(見 oauthStore)
	OAuth   store.OAuthStore
	Evoleap string // evoleap 網址(證明身分用)
	// EvoleapConsole evoleap 核准頁網址(OAuth 同意畫面的 evoleap 登入導向 <EvoleapConsole>/login/cli?id=…;空 = 用 Evoleap)
	EvoleapConsole string
	// OAuthEvoleapOff true = 關掉 OAuth 同意畫面的 evoleap 登入(只剩配對碼);Evoleap 是空字串時本來就沒有
	OAuthEvoleapOff bool
	Bootstrap       string        // 第一位伺服器管理員的 email(使用者表是空的時才用)
	TTL             time.Duration // token 有效期(0 是不到期)
	Client          *http.Client
	Now             func() time.Time
	// LDAP 帳號密碼驗證(nil = 沒有啟用 LDAP 登入);LDAPAdmins 是伺服器管理員的帳號名單,
	// LDAPEmailDomain 在目錄沒有 mail 時用「帳號@網域」當 email(見 ldap.go)
	LDAP            Directory
	LDAPAdmins      []string
	LDAPEmailDomain string
	// LDAPTrustMail true:管理員先用 email 加進名單、還沒登入過的人,會和目錄裡 mail 相同的 LDAP 帳號對上。
	// 預設 false:目錄的 mail 如果使用者自己能改(OpenLDAP 常見),就能冒用別人預先加入的身分(見 ldap.go)
	LDAPTrustMail bool
	// LDAPMaxFailures、LDAPFailWindow 同一個帳號在這段時間內連續輸錯幾次就先擋(0 = 5 次、10 分鐘),見 ldap.go
	LDAPMaxFailures int
	LDAPFailWindow  time.Duration
	ldapFails       LoginFailures                               // 每個帳號輸錯的次數(有上限,見 ldap_failures.go)
	ldapSource      atomic.Pointer[func() (LDAPSettings, bool)] // 宿主的目錄設定(見 oauth_ldap.go)
	// NewLDAPDirectory 網頁設定的 LDAP 怎麼建目錄(nil = ldapauth.New;測試換假目錄)
	NewLDAPDirectory func(ldapauth.Config) (Directory, error)
	ldapManage       ldapManagement            // 網頁能不能看、改 LDAP 設定(啟動時寫,見 ldap_settings.go)
	ldapLive         atomic.Pointer[ldapState] // 網頁設定目前生效的值;nil = 用上面的 LDAP* 欄位
	ldapSaveMu       sync.Mutex                // 網頁儲存 LDAP 設定一次一個
	reauthFails      LoginFailures             // 敏感設定前重新確認密碼的失敗次數(每個使用者,見 reauth.go)
	// GitLab 自建 GitLab 的 OAuth2 登入(nil = 沒有啟用,見 gitlab.go)
	GitLab *GitLabLogin
	// Secrets 加密組織整合憑證用的箱子(core/secretbox 的 v2;選用模組 core/modules/integrations 用)。
	// nil = 沒設 OMIXOR_SECRET_KEY:不能存憑證(503),不退回明文
	Secrets secretbox.Box
	// AgentCredTTL 角色憑證有效時間(0 = 2 小時)
	AgentCredTTL time.Duration
	agents       agentState
	// cabinetMu 文件櫃的「讀了再改」(結構檢查、範本檢查)在這把鎖裡(單一程式內)
	cabinetMu sync.Mutex
	// channelMu 訊息頻道的「讀了再改」(成員、綁 Issue 不重複、已讀不倒退)在這把鎖裡(單一程式內;PostgreSQL 另有唯一索引擋重複綁 Issue)
	channelMu sync.Mutex
	// incidentMu 事件的「讀了再改」在這把鎖裡(單一程式內)
	incidentMu sync.Mutex
	// decisionMu 待決定 / 需要協助的「讀了再改」在這把鎖裡(單一程式內;多個實例靠 store 的條件式更新)
	decisionMu sync.Mutex
	// moduleLocks 選用模組各自的「讀了再改」鎖(見 module.go 的 ModuleLock;moduleMu 只保護這個 map)
	moduleMu    sync.Mutex
	moduleLocks map[string]*sync.Mutex
	// mcpMu 外部 MCP 伺服器登記、工具清單與角色權限的「讀了再改」在這把鎖裡(單一程式內)
	mcpMu sync.Mutex
	// systemMu 系統設定的「讀了再改」在這把鎖裡(單一程式內)
	systemMu sync.Mutex
	// issueLocks 每個 Issue 的「讀了再改」鎖(見 issues.go 的 issueLock;issueMu 只保護這個 map)
	issueMu    sync.Mutex
	issueLocks map[string]*sync.Mutex
	// 以上各把鎖的取得順序見 locks.go

	// 登入端點的頻率限制(每個來源每分鐘、整個服務每分鐘)
	LoginPerIP, LoginTotal int
	// OAuthRegPerIP、OAuthRegTotal OAuth 動態註冊(POST /oauth/register)每分鐘的來源上限、整個服務上限(0 = 5、30);見 oauth.go
	OAuthRegPerIP, OAuthRegTotal int
	oauth                        oauthState
	commitQuota                  quotaWindow // commits 回報與連結的每使用者每小時配額(見 commits.go)
	logins                       loginLimits // 配對、LDAP、evoleap、GitLab 各自的限額(見 ratelimit.go)
	webTx                        webLoginTxs // 進行中的網頁版 evoleap 登入(見 web_evoleap.go)
	webChecked                   webRechecks // LDAP 網頁 session 上次向目錄確認的時間(見 web_recheck.go)
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) mt() model.Time { return model.Time{Time: s.now().Truncate(time.Second)} }

func RandID(prefix string, n int) string {
	s, _ := rnd.URLSafe(n)
	return prefix + s
}

func HashToken(tok string) []byte { h := sha256.Sum256([]byte(tok)); return h[:] }

// auditEntry 呼叫者做了 action 的一筆稽核紀錄
func (s *Service) auditEntry(p *model.Principal, action, org string, detail map[string]any) model.AuditEntry {
	e := model.AuditEntry{At: s.mt(), Action: action, Org: org, Detail: detail}
	if p != nil {
		e.Actor = s.whoActor(p)
		if p.Agent == nil { // email 快照:使用者操作當時的 email;角色沒有
			e.Email = p.User.Email
		}
		e.Source = p.Via
	}
	return e
}

func (s *Service) Audit(p *model.Principal, action, org string, detail map[string]any) {
	e := s.auditEntry(p, action, org, detail)
	// 稽核比什麼都重要:actor 對不上(不該發生)時,不帶 actor 再寫一次,不要整筆丟掉
	if err := s.Store.AddAudit(e); errors.Is(err, store.ErrBadRef) {
		e.Actor = ""
		_ = s.Store.AddAudit(e)
	}
}

func needServerAdmin(p *model.Principal) error {
	if !p.ServerAdmin() {
		return fail(403, "要 omixor 伺服器管理員才能做")
	}
	return nil
}

func (s *Service) ListUsers(p *model.Principal) ([]model.User, error) {
	if err := needServerAdmin(p); err != nil {
		return nil, err
	}
	return s.Store.ListUsers()
}

// SaveUser 以 email 新增或修改使用者(伺服器管理員)。停用(或從停用改回啟用)時撤銷這個人全部的登入(user_logins.go)
func (s *Service) SaveUser(p *model.Principal, email string, role *string, disabled *bool) (*model.User, error) {
	if err := needServerAdmin(p); err != nil {
		return nil, err
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if !strings.Contains(email, "@") {
		return nil, fail(400, "要給 email")
	}
	if role != nil && !model.OneOf(*role, model.Roles) {
		return nil, fail(400, "role 必須是 admin 或 member")
	}
	u, err := s.Store.UserByEmail(email)
	created := false
	if errors.Is(err, store.ErrNotFound) {
		u, created = &model.User{ID: RandID("u_", 9), Email: email, Role: "member", CreatedAt: s.mt()}, true
	} else if err != nil {
		return nil, err
	}
	wasDisabled := u.Disabled
	if role != nil {
		u.Role = *role
	}
	if disabled != nil {
		u.Disabled = *disabled
	}
	if u.ID == p.User.ID && (u.Role != "admin" || u.Disabled) {
		return nil, fail(400, "不能把自己降級或停用")
	}
	if wasDisabled && !u.Disabled { // 先撤銷再啟用:撤銷失敗就維持停用
		if err := s.revokeUserLogins(p, u); err != nil {
			return nil, err
		}
	}
	if err := s.saveUser(u); err != nil {
		return nil, err
	}
	if u.Disabled { // 先停用再撤銷:撤銷失敗時舊的登入也已經不能用,重試會再撤銷
		if err := s.revokeUserLogins(p, u); err != nil {
			return nil, err
		}
	}
	action := "user.update"
	if created {
		action = "user.add"
	}
	s.Audit(p, action, "", map[string]any{"email": email, "role": u.Role, "disabled": u.Disabled})
	return u, nil
}

func (s *Service) ListTokens(p *model.Principal) ([]model.Token, error) {
	if err := needServerAdmin(p); err != nil {
		return nil, err
	}
	return s.Store.ListTokens(s.now())
}

func (s *Service) RevokeToken(p *model.Principal, id string) error {
	if err := needServerAdmin(p); err != nil {
		return err
	}
	if err := s.Store.RevokeToken(id, s.now()); err != nil {
		return fail(404, "找不到 token %s", id)
	}
	s.Audit(p, "token.revoke", "", map[string]any{"token": id})
	return nil
}

func (s *Service) ListAudit(p *model.Principal, limit int) ([]model.AuditEntry, error) {
	if err := needServerAdmin(p); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	l, err := s.Store.ListAudit(limit)
	if err != nil {
		return nil, err
	}
	// 相容輸出:userId = 使用者 actor 的使用者 id(使用者列已不在,例如已刪除:退回 actor id)、角色 = agent:<handle>;email 是當時的快照
	ids := make([]string, 0, len(l))
	for _, e := range l {
		ids = append(ids, e.Actor)
	}
	n, err := s.LoadActors(ids...)
	if err != nil {
		return nil, err
	}
	for i := range l {
		id := l[i].Actor
		l[i].ActorRef = n.View(id)
		l[i].UserID = n.Legacy(id, model.LegacyUserID)
		if r, ok := n.Record(id); ok && l[i].UserID == "" && r.Kind == model.ActorKindUser {
			l[i].UserID = id
		}
	}
	return l, nil
}

// ================= 組織與成員 =================

// orgRole 呼叫的人在這個組織的角色(伺服器管理員是 admin);組織不存在 404、不是成員 403
func (s *Service) orgRole(p *model.Principal, org string) (string, error) {
	if p.Agent != nil { // 角色身分預設拒絕;開放的操作用 viewer(見 agents.go)
		return "", fail(403, "角色身分不能做這件事")
	}
	if !model.ValidOrgID(org) {
		return "", fail(400, "組織 id 不對:%s", org)
	}
	if _, err := s.Store.GetOrg(org); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", fail(404, "找不到組織 %s", org)
		}
		return "", err
	}
	if p.ServerAdmin() {
		return "admin", nil
	}
	r, err := s.Store.MemberRole(org, p.User.ID)
	if errors.Is(err, store.ErrNotFound) {
		return "", fail(403, "你不是組織 %s 的成員", org)
	}
	return r, err
}

func (s *Service) needOrgAdmin(p *model.Principal, org string) error {
	r, err := s.orgRole(p, org)
	if err != nil {
		return err
	}
	if r != "admin" {
		return fail(403, "要組織 %s 的管理員才能做", org)
	}
	return nil
}

// ListOrgs 我能用的組織(伺服器管理員是全部)
func (s *Service) ListOrgs(p *model.Principal) ([]model.Org, error) {
	if p.ServerAdmin() {
		list, err := s.Store.ListOrgs()
		for k := range list {
			list[k].MyRole = "admin"
		}
		return list, err
	}
	return s.Store.OrgsOfUser(p.User.ID)
}

// CreateOrg 建立組織(伺服器管理員)
func (s *Service) CreateOrg(p *model.Principal, id, name string) (*model.Org, error) {
	return s.CreateOrgWith(p, model.Org{ID: id, Name: name})
}

// CreateOrgWith 建立組織,含圖示、顏色、備註(伺服器管理員)。
// 從瀏覽器(p.Browser)建立時,建立者同時成為新組織的管理員成員:瀏覽器裡伺服器管理員當一般成員(沒有跨組織權限),
// 不加的話建好的組織他自己看不到、也管不了。CLI、token 的建立行為不變(伺服器管理員本來就能用所有組織)
func (s *Service) CreateOrgWith(p *model.Principal, in model.Org) (*model.Org, error) {
	if err := needServerAdmin(p); err != nil {
		return nil, err
	}
	id, name := strings.TrimSpace(in.ID), in.Name
	if !model.ValidOrgID(id) || strings.HasPrefix(id, "deleted-orgs") {
		return nil, fail(400, "組織 id 只能用英數字、- 與 _")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = id
	}
	o := model.Org{ID: id, Name: name, Symbol: strings.TrimSpace(in.Symbol), Color: strings.TrimSpace(in.Color),
		Note: strings.TrimSpace(in.Note), CreatedAt: s.mt()}
	if err := s.Store.CreateOrg(o); err != nil {
		return nil, fail(409, "%v", err)
	}
	if p.Browser && p.User.ID != "" {
		m := model.Member{Org: id, UserID: p.User.ID, Email: p.User.Email, Name: p.User.Name, Role: "admin", AddedAt: s.mt()}
		if err := s.Store.SaveMember(m); err != nil {
			return nil, err
		}
	}
	s.Audit(p, "org.create", id, map[string]any{"name": name})
	o.MyRole = "admin"
	return &o, nil
}

// UpdateOrg 更新組織的名稱、圖示、顏色、備註(該組織的管理員或伺服器管理員;id 不能改)。
// 組織管理員只能改這四個外觀欄位:body 帶了和現有值不同的建立時間(結構欄位)就拒絕;其他欄位(id、MyRole)不會寫入
func (s *Service) UpdateOrg(p *model.Principal, o model.Org) error {
	if err := s.needOrgAdmin(p, o.ID); err != nil {
		return err
	}
	if !p.ServerAdmin() {
		cur, err := s.Store.GetOrg(o.ID)
		if err != nil {
			return fail(404, "找不到組織 %s", o.ID)
		}
		if !o.CreatedAt.IsZero() && !o.CreatedAt.Time.Truncate(time.Second).Equal(cur.CreatedAt.Time.Truncate(time.Second)) {
			return fail(400, "組織管理員只能改名稱、圖示、顏色、備註")
		}
	}
	o.Name = strings.TrimSpace(o.Name)
	if o.Name == "" {
		return fail(400, "要給組織名稱")
	}
	o.Symbol, o.Color, o.Note = strings.TrimSpace(o.Symbol), strings.TrimSpace(o.Color), strings.TrimSpace(o.Note)
	if err := s.Store.UpdateOrg(o); err != nil {
		return fail(404, "找不到組織 %s", o.ID)
	}
	s.Audit(p, "org.update", o.ID, map[string]any{"name": o.Name})
	return nil
}

// OrgDeleteHook 刪組織時要跟著做的事(例如向平台撤銷組織的授權)。刪除之前呼叫(組織的資料都還在,要用的先讀出來),
// 回傳的 done 在刪除之後呼叫一次;deleted = false 是沒刪成,只收尾、不做任何對外的事
type OrgDeleteHook func(s *Service, p *model.Principal, org string) (done func(deleted bool))

var orgDeleteHooks []OrgDeleteHook

// OnOrgDelete 登記 OrgDeleteHook(只能在 init 呼叫;core 的套件用,避免 service 反過來 import 它們)
func OnOrgDelete(h OrgDeleteHook) { orgDeleteHooks = append(orgDeleteHooks, h) }

// DeleteOrg 刪除組織,連成員與 Issue 一起刪掉(伺服器管理員;不能復原)。每個入口(REST、CLI、本機端點)都經過這裡,
// 宿主的限制(DeleteOrgGuard)與 OrgDeleteHook 因此一致
func (s *Service) DeleteOrg(p *model.Principal, id string) error {
	if err := needServerAdmin(p); err != nil {
		return err
	}
	if s.DeleteOrgGuard != nil {
		return s.DeleteOrgGuard(id, func() error { return s.deleteOrg(p, id) })
	}
	return s.deleteOrg(p, id)
}

func (s *Service) deleteOrg(p *model.Principal, id string) error {
	done := make([]func(bool), 0, len(orgDeleteHooks))
	for _, h := range orgDeleteHooks {
		done = append(done, h(s, p, id))
	}
	err := s.Store.DeleteOrg(id)
	for _, f := range done {
		f(err == nil)
	}
	if err != nil {
		return fail(404, "找不到組織 %s", id)
	}
	s.Audit(p, "org.delete", id, nil)
	return nil
}

func (s *Service) ListMembers(p *model.Principal, org string) ([]model.Member, error) {
	if _, err := s.orgRole(p, org); err != nil {
		return nil, err
	}
	l, err := s.Store.ListMembers(org)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(l))
	for _, m := range l {
		ids = append(ids, m.ActorID)
	}
	n, err := s.LoadActors(ids...)
	if err != nil {
		return nil, err
	}
	for i := range l {
		l[i].ActorRef = n.View(l[i].ActorID)
	}
	return l, nil
}

// SaveMember 把人加進組織或改角色(組織管理員)。組織管理員只能加入已存在的伺服器使用者;
// 名單上還沒有這個 email 時要建立待連結的使用者,等同新增伺服器使用者(SaveUser),所以只有伺服器管理員可以(R-9)
func (s *Service) SaveMember(p *model.Principal, org, email, role string) (*model.Member, error) {
	if err := s.needOrgAdmin(p, org); err != nil {
		return nil, err
	}
	if role == "" {
		role = "member"
	}
	if !model.OneOf(role, model.Roles) {
		return nil, fail(400, "role 必須是 admin 或 member")
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if !strings.Contains(email, "@") {
		return nil, fail(400, "要給 email")
	}
	u, err := s.Store.UserByEmail(email)
	if errors.Is(err, store.ErrNotFound) {
		// 先驗格式(400),再談權限(403):沒有 @ 或保留的本機身分不論誰來都是 400,不要被權限檢查蓋掉
		if err := validUserEmail(email); err != nil {
			return nil, err
		}
		if err := needServerAdmin(p); err != nil {
			return nil, fail(403, "%s 還不是伺服器的使用者:只有伺服器管理員可以新增使用者,請伺服器管理員先建立,或請對方先登入一次", email)
		}
		u = &model.User{ID: RandID("u_", 9), Email: email, Role: "member", CreatedAt: s.mt()}
		if err := s.saveUser(u); err != nil {
			return nil, err
		}
		s.Audit(p, "user.add", org, map[string]any{"email": email})
	} else if err != nil {
		return nil, err
	}
	m := model.Member{Org: org, UserID: u.ID, Email: u.Email, Name: u.Name, Role: role, AddedAt: s.mt()}
	if err := s.Store.SaveMember(m); err != nil {
		return nil, err
	}
	s.Audit(p, "member.save", org, map[string]any{"email": email, "role": role})
	m.ActorRef = s.WhoView(u.ActorID)
	return &m, nil
}

func (s *Service) RemoveMember(p *model.Principal, org, email string) error {
	if err := s.needOrgAdmin(p, org); err != nil {
		return err
	}
	u, err := s.Store.UserByEmail(strings.ToLower(strings.TrimSpace(email)))
	if err != nil {
		return fail(404, "找不到 %s", email)
	}
	if err := s.removeMemberAndRelease(p, org, u); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fail(404, "%s 不是組織 %s 的成員", email, org)
		}
		return err
	}
	s.agents.mu.Lock()
	s.pruneChainNode(org, u.ActorID) // 組織鏈、頻道的成員是 actor id
	s.agents.mu.Unlock()
	s.pruneChannelNode(org, u.ActorID)
	s.dropProjectMemberships(p, org, u.ActorID) // 專案成員資格也清掉(再加回組織不會自動恢復受限專案的權限)
	s.Audit(p, "member.remove", org, map[string]any{"email": u.Email})
	return nil
}

// removeMemberAndRelease 退回他在這個組織領走的任務(角色憑證在他手上,不撤銷的話移出後還能用角色身分讀寫),再移除成員。
// 先退回再移除:退回失敗時成員還在,可以重試。不是成員回 store.ErrNotFound,什麼都不動(伺服器管理員非成員也能領任務)
func (s *Service) removeMemberAndRelease(p *model.Principal, org string, u *model.User) error {
	s.agents.mu.Lock()
	defer s.agents.mu.Unlock()
	if _, err := s.Store.MemberRole(org, u.ID); err != nil {
		return err
	}
	if err := s.releaseTasksClaimedBy(p, u, org, removedMemberRelease); err != nil {
		return err
	}
	return s.Store.RemoveMember(org, u.ID)
}

// EnsureOrgsForIssues 啟動時:已經有 Issue 但還沒有組織紀錄的(從前沒有組織表時存的),補建組織
func (s *Service) EnsureOrgsForIssues() error {
	orgs, err := s.Store.IssueOrgs()
	if err != nil {
		return err
	}
	for _, id := range orgs {
		if !model.ValidOrgID(id) {
			continue
		}
		if _, err := s.Store.GetOrg(id); errors.Is(err, store.ErrNotFound) {
			name := id
			if id == "default" {
				name = "evoleap"
			}
			if err := s.Store.CreateOrg(model.Org{ID: id, Name: name, CreatedAt: s.mt()}); err != nil {
				return err
			}
		}
	}
	return nil
}
