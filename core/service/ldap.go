package service

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"omixor-core/ldapauth"
	"omixor-core/model"
)

// Directory 驗證帳號密碼的目錄服務(LDAP / Active Directory;實作見 ldapauth,伺服器啟動時由環境變數建立)
type Directory interface {
	Authenticate(username, password string) (*ldapauth.Identity, error)
}

// LDAPIDPrefix LDAP 身分存在使用者的 EvoleapID 欄位(原本只放 evoleap 的 id;欄位是唯一的文字,
// 加前綴就不會和 evoleap 的 id 撞,也不用改資料庫):ldap:<小寫帳號>
const LDAPIDPrefix = "ldap:"

// LDAPSettings 一次目錄登入要用的整組設定。伺服器用啟動時的欄位(見 Service.LDAPSettings);
// 宿主(console)的設定可以在執行中改,每次登入現取一份傳進 ProveLDAP,不改 Service 的欄位
type LDAPSettings struct {
	Dir         Directory
	Admins      []string // 伺服器管理員的帳號名單(不分大小寫)
	EmailDomain string
	TrustMail   bool
	// Failures 失敗鎖定;nil = 這個 service 自己的(宿主另有登入途徑時傳同一個進來共用)
	Failures *LoginFailures
	// KeepCase 帳號照輸入的大小寫交給目錄(目錄自己轉小寫當 ID;console 的網頁登入要保留大小寫);false = 先轉小寫
	KeepCase bool
	// Rate 這個入口自己的頻率限制,密碼驗證通過不佔名額;nil = 和其他 LDAP 入口共用、成功也計(server 只有網頁登入給,見 web_ldap.go)
	Rate *LoginRate
	// UncheckedMaxAge 目錄查不了帳號時,一次 OAuth 授權最長可以用多久(0 = DefaultUncheckedLDAPAge),見 oauth_ldap.go
	UncheckedMaxAge time.Duration
	// probe 網頁設定的測試登入(目錄是還沒套用的候選):密碼正確只退回這次預扣,不清掉帳號已經記的失敗次數
	probe bool
}

// LDAPSettings 目前的目錄登入:網頁設定的,否則啟動時的欄位(Dir 為 nil = 沒有啟用)
func (s *Service) LDAPSettings() LDAPSettings {
	set, _ := s.ldapSnapshot()
	return set
}

// ldapSnapshot 目前的設定與它是哪一版(網頁每次儲存都換一個 *ldapState,指標就是版本;nil = 啟動時的欄位)
func (s *Service) ldapSnapshot() (LDAPSettings, *ldapState) {
	if st := s.ldapLive.Load(); st != nil { // 網頁設定的(ldap_settings.go):可以在執行中換
		return st.set, st
	}
	return LDAPSettings{Dir: s.LDAP, Admins: s.LDAPAdmins, EmailDomain: s.LDAPEmailDomain, TrustMail: s.LDAPTrustMail}, nil
}

// LDAPSnapshot 目前的設定與它的世代(網頁存過新設定就換;環境變數的設定固定是空字串)。
// 驗證和之後的動作分成兩個請求的入口(OAuth 同意頁)記下世代,之後比對
func (s *Service) LDAPSnapshot() (LDAPSettings, string) {
	set, st := s.ldapSnapshot()
	if st == nil {
		return set, ""
	}
	return set, st.generation
}

// DataRateLimited 429 的 Data 有這個鍵 = 超過頻率限制(不是帳號失敗鎖定);只有帶 LDAPSettings.Rate 的呼叫才有
const DataRateLimited = "rateLimited"

// LoginWithLDAP 用 LDAP 帳號密碼證明身分,換 omixor 自己的 token(規則同 LoginWithEvoleap,差在身分來源)。
//   - 第一次通過 LDAP 的人自動建立成一般使用者(不屬於任何組織,要管理員用 email 加進組織)
//   - LDAPAdmins 名單上的帳號是伺服器管理員(每次登入都確認;從名單拿掉不會自動降級,要到使用者管理改)
//   - email 取目錄裡的 mail;沒有就用「帳號@LDAPEmailDomain」;兩個都沒有就不能建立(組織成員是用 email 加的)
func (s *Service) LoginWithLDAP(username, password, device, ip string) (*LoginResult, error) {
	set, version := s.ldapSnapshot()
	u, err := s.ProveLDAP(set, username, password, ip)
	if err != nil {
		return nil, err
	}
	return s.issueUnderLDAP(version, func() (*LoginResult, error) { return s.issueToken(u, device, s.mt(), "ldap") })
}

// ProveLDAP 用目錄帳號密碼證明身分、回傳對上的 omixor 使用者(不發 token;REST 登入與 OAuth 同意頁共用,
// 因此兩邊的每來源頻率限制、帳號失敗鎖定與稽核是同一份)。密碼不寫進任何紀錄
func (s *Service) ProveLDAP(set LDAPSettings, username, password, ip string) (*model.User, error) {
	id, err := s.VerifyDirectory(set, username, password, ip)
	if err != nil {
		var de *DirectoryError
		if errors.As(err, &de) { // 連線、服務帳號、BaseDN 這類設定問題:細節只留在伺服器紀錄,不給登入的人
			log.Printf("LDAP 驗證失敗(帳號 %s):%v", strings.ToLower(strings.TrimSpace(username)), de.Cause)
			return nil, fail(502, "LDAP 驗證失敗,請聯絡管理員")
		}
		return nil, err
	}
	return s.resolveDirectory(set, DirectoryIdentity{ID: id.ID, Email: id.Email, Name: id.Name}, set.isAdmin(id.ID))
}

// DirectoryError 目錄連線或設定的問題(不代表帳號密碼不對)。Cause 只給宿主寫紀錄、分類成固定句子,不能原樣給登入的人
type DirectoryError struct{ Cause error }

func (e *DirectoryError) Error() string { return "LDAP 驗證失敗:" + e.Cause.Error() }
func (e *DirectoryError) Unwrap() error { return e.Cause }

// VerifyDirectory 只驗證目錄帳號密碼、不對應 omixor 使用者:所有目錄登入(REST、OAuth 同意頁、console 網頁)共用的
// 每來源頻率限制(ip)、帳號失敗鎖定與稽核都在這裡。錯誤:帳密錯 401、不在群組 403、鎖定與太頻繁 429(Data.retryAfter 秒)、
// 目錄故障或設定問題 *DirectoryError。需要「密碼對了但對不到使用者」要另外處理的宿主用它,再自己呼叫 ResolveDirectoryUserWith
func (s *Service) VerifyDirectory(set LDAPSettings, username, password, ip string) (*ldapauth.Identity, error) {
	if set.Dir == nil {
		return nil, fail(404, "這台伺服器沒有啟用 LDAP 登入")
	}
	var window time.Time
	var allowed bool
	if set.Rate != nil {
		per, total := s.loginMax()
		window, allowed = set.Rate.take(s.now(), limitKey(ip), per, total)
	} else {
		window, allowed = s.takeLogin(&s.logins.ldap, ip)
	}
	if !allowed {
		data := map[string]any{"retryAfter": 60}
		if set.Rate != nil { // 宿主要分得出「太頻繁」和「帳號鎖定」;server 的回應不變
			data[DataRateLimited] = true
		}
		return nil, &Error{Code: 429, Msg: "登入嘗試太頻繁,請一分鐘後再試", Data: data}
	}
	typed := strings.TrimSpace(username)
	username = strings.ToLower(typed) // 計數與紀錄一律用小寫
	if !set.KeepCase {
		typed = username
	}
	if username == "" || password == "" {
		return nil, fail(400, "要給帳號與密碼")
	}
	// 先預扣一次再送目錄(見 LoginFailures)。不管帳號存不存在都一樣計算,所以不會洩漏哪些帳號存在
	fails, max, win := set.Failures, 0, time.Duration(0)
	if fails == nil {
		fails, max, win = &s.ldapFails, s.LDAPMaxFailures, s.LDAPFailWindow
	} else {
		max, win = fails.Max, fails.Window
	}
	if wait, ok := fails.reserve(username, s.now(), max, win); !ok {
		s.Audit(nil, "login.denied", "", map[string]any{"via": "ldap", "username": username, "reason": "too-many-failures"})
		return nil, &Error{Code: 429, Msg: fmt.Sprintf("這個帳號連續輸錯太多次,請 %d 分鐘後再試", int(wait/time.Minute)+1),
			Data: map[string]any{"retryAfter": max1(int(wait.Seconds()))}}
	}
	passed := fails.Succeeded // 目錄認得這組帳密
	if set.probe {
		passed = fails.Abort
	}
	id, err := set.Dir.Authenticate(typed, password)
	if err != nil {
		if errors.Is(err, ldapauth.ErrInvalidCredentials) {
			s.Audit(nil, "login.denied", "", map[string]any{"via": "ldap", "username": username, "reason": "credentials"})
			return nil, fail(401, "帳號或密碼錯誤")
		}
		if errors.Is(err, ldapauth.ErrNotInGroup) {
			passed(username)
			s.Audit(nil, "login.denied", "", map[string]any{"via": "ldap", "username": username, "reason": "not-in-group"})
			return nil, fail(403, "%s", ldapauth.ErrNotInGroup.Error())
		}
		fails.Abort(username)
		return nil, &DirectoryError{Cause: err}
	}
	passed(username)
	if set.Rate != nil {
		set.Rate.refund(window, limitKey(ip))
	}
	return id, nil
}

func max1(n int) int {
	if n < 1 {
		return 1
	}
	return n
}

// DirectoryIdentity 目錄(LDAP / AD,或宿主自己的帳號目錄)已經驗證過的身分:ID 是穩定的小寫帳號,Email、Name 可以是空的
type DirectoryIdentity struct{ ID, Email, Name string }

// ResolveDirectoryUser 把目錄驗證過的身分對上 omixor 使用者(LoginWithLDAP 與宿主自己的目錄登入共用;密碼驗證、失敗計數、發 token 不在這裡):
//   - 對應鍵是 LDAPIDPrefix+ID(存在 EvoleapID 欄位);第一次出現的人自動建立成一般使用者,isAdmin(來源目錄的管理員名單)為真則是伺服器管理員
//   - email 取目錄的 mail;沒有(或不合法)就用「帳號@LDAPEmailDomain」;兩個都沒有就不能建立
//   - 同 email 已被另一個身分用 → 403;管理員預先用 email 加入但還沒對上身分的人,要 LDAPTrustMail 才會接手
//   - 停用的帳號 403;isAdmin 為真但目前不是管理員 → 升級(從名單拿掉不會自動降級)
//
// 回傳已存好的使用者(LastLoginAt 已更新)
func (s *Service) ResolveDirectoryUser(id DirectoryIdentity, isAdmin bool) (*model.User, error) {
	return s.resolveDirectory(s.LDAPSettings(), id, isAdmin)
}

// ResolveDirectoryUserWith 同 ResolveDirectoryUser,但用呼叫者給的整組設定(設定可以在執行中改的宿主,例如 console 的網頁登入)。
// 傳 ProveLDAP 用的同一份設定,網頁登入和 OAuth 授權就對到同一位使用者
func (s *Service) ResolveDirectoryUserWith(set LDAPSettings, id DirectoryIdentity) (*model.User, error) {
	return s.resolveDirectory(set, id, set.isAdmin(id.ID))
}

// resolveDirectory ResolveDirectoryUser 的本體,email 網域與是否信任 mail 照 set
func (s *Service) resolveDirectory(set LDAPSettings, id DirectoryIdentity, isAdmin bool) (*model.User, error) {
	return s.resolveExternalUser(set.externalIdentity(id, isAdmin))
}

// externalIdentity 目錄身分依這份設定對到使用者的政策
func (set LDAPSettings) externalIdentity(id DirectoryIdentity, isAdmin bool) externalIdentity {
	return externalIdentity{
		key: LDAPIDPrefix + id.ID, email: directoryEmail(set.EmailDomain, id.ID, id.Email), name: id.Name,
		admin: isAdmin, trustMail: set.TrustMail,
		via: "ldap", detail: map[string]any{"username": id.ID},
		noEmail: fail(403, "這個 LDAP 帳號(%s)沒有 email:目錄裡要有 mail 屬性,或請管理員設定 OMIXOR_LDAP_EMAIL_DOMAIN", id.ID),
		pending: "管理員已經用這個 email(%s)預先加入你,但這台伺服器不會自動把 LDAP 帳號對上預先加入的名單。請先讓管理員移除這筆,或請伺服器管理員開 OMIXOR_LDAP_TRUST_MAIL",
		pendingHost: "%s 是這台本機守護服務的本機使用者(OMIXOR_LOCAL_USER),移除不掉,LDAP 帳號預設也不會自動對上。" +
			"先確認目錄的 mail 屬性使用者自己改不了,再開啟「信任 mail」:LDAP 用環境變數設定的,加 OMIXOR_LDAP_TRUST_MAIL=true 重新啟動;" +
			"在網頁儲存的,到 LDAP 登入設定打開「信任 mail」。然後重新登入",
	}
}

// directoryEmail 目錄帳號的 email:目錄的 mail(沒有 @ 或是保留的本機身分當作沒有),沒有就「帳號@domain」,都沒有回空字串
func directoryEmail(domain, id, mail string) string {
	email := strings.ToLower(strings.TrimSpace(mail))
	if validUserEmail(email) != nil {
		email = ""
	}
	if email == "" && domain != "" {
		email = id + "@" + strings.TrimPrefix(strings.ToLower(domain), "@")
	}
	return email
}

func (set LDAPSettings) isAdmin(id string) bool {
	for _, a := range set.Admins {
		if strings.EqualFold(strings.TrimSpace(a), id) {
			return true
		}
	}
	return false
}
