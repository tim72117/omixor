package orgcreds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode"

	"omixor-core/egress"
	"omixor-core/service"
	"omixor-core/store"
)

// 憑證的種類(kind)由模組登記,不寫死在這個套件:
//
//	func init() {
//	    orgcreds.RegisterKind(orgcreds.Kind{ID: "github", Label: "GitHub", Methods: []string{"pat"}, Parse: ..., Verify: ...})
//	}
//
// 只能在 init 登記(程式開始處理請求之後再登記會 panic);順序就是列表的順序。

// CredentialInput 設定憑證的輸入。Token(多數平台)或 ServiceAccountJSON(JSON 物件或字串)擇一。
// 印出時遮住機密
type CredentialInput struct {
	Method             string          `json:"method"`
	Token              string          `json:"token,omitempty"`
	ServiceAccountJSON json.RawMessage `json:"serviceAccountJson,omitempty"`
}

func (CredentialInput) String() string   { return "CredentialInput{" + redacted + "}" }
func (CredentialInput) GoString() string { return "CredentialInput{" + redacted + "}" }

// Identity 驗證成功時查到的資訊(都不是機密)
type Identity struct {
	Account string   // GitHub login、GitLab 使用者(或 token 名稱)、服務帳戶 email
	Scopes  []string // 查得到的權限範圍;查不到是 nil
}

// VerifyEnv 驗證時的執行環境
type VerifyEnv struct {
	// Org 這份憑證屬於哪個組織(例如要讀該組織設定的平台網址)
	Org string
	// Svc 核心 service(store、時鐘);不用權限檢查,呼叫前已經驗過
	Svc *service.Service
	// Doer 對外連線的 client;nil = 種類自己建(測試與宿主可以注入)
	Doer egress.Doer
	// Creds 撤銷時讀同組織其他憑證(例如應用程式的 client secret)的來源;nil = 直接讀 store。
	// 組織正在被刪除時,store 裡已經沒有了,這裡是刪除前讀出來的
	Creds TokenSource
}

// VerifyFunc 用憑證打一次平台(「我是誰」API)。失敗的錯誤要能安全對外:憑證被拒用 Rejected,
// 連不上等用 egress.PublicError,不可以夾帶憑證
type VerifyFunc func(ctx context.Context, env VerifyEnv, c Cred) (Identity, error)

// Kind 一種憑證
type Kind struct {
	// ID 對應 store 的 kind 欄位:格式見 store.ValidSecretKind
	ID    string
	Label string
	// Methods 允許的 method;第一個是預設
	Methods []string
	// Parse 檢查輸入格式(method 已經是 Methods 其中之一),回傳要驗證與加密存放的明文與提示(不是機密;太短的 token 不給提示)。
	// 錯誤用 service.Fail(400, ...),訊息不可以回顯輸入內容
	Parse func(method string, in CredentialInput) (secret, hint string, err error)
	// Verify 存之前與重新驗證時呼叫;驗證不過就不存
	Verify VerifyFunc
	// WebOnly 設定、刪除、重新驗證只收網頁登入的組織管理員(omx_ token 也不行)
	WebOnly bool
	// Prepare 可省略:重新驗證之前呼叫(讀憑證之前),讓瀏覽器授權的憑證先換新權杖。錯誤要能安全對外
	Prepare func(ctx context.Context, env VerifyEnv) error
	// Revoke 可省略:憑證被刪掉(next = nil)或換掉之後,向平台撤銷舊的。attempted = 有沒有東西要撤銷
	Revoke func(ctx context.Context, env VerifyEnv, old Cred, next *Cred) (attempted bool, err error)
}

var reg struct {
	sync.Mutex
	kinds []Kind
	used  bool
}

// RegisterKind 登記一種憑證(只能在 init 呼叫)。ID 格式不對、重複、沒有 method、Parse 或 Verify 是 nil、
// 或已經有人用過登記表(列表、設定…)時 panic
func RegisterKind(k Kind) {
	reg.Lock()
	defer reg.Unlock()
	if reg.used {
		panic("orgcreds: RegisterKind(" + k.ID + ") 太晚了;種類只能在 init 登記")
	}
	addKind(k)
}

func registerLocked(k Kind) {
	reg.Lock()
	defer reg.Unlock() // addKind 可能 panic,鎖要放掉
	addKind(k)
}

func addKind(k Kind) {
	switch {
	case !store.ValidSecretKind(k.ID):
		panic(fmt.Sprintf("orgcreds: 憑證種類 id 格式不對:%q", k.ID))
	case len(k.Methods) == 0:
		panic("orgcreds: 憑證種類 " + k.ID + " 沒有 Methods")
	case k.Parse == nil || k.Verify == nil:
		panic("orgcreds: 憑證種類 " + k.ID + " 的 Parse 或 Verify 是 nil")
	}
	for _, m := range k.Methods {
		if strings.TrimSpace(m) == "" {
			panic("orgcreds: 憑證種類 " + k.ID + " 有空白的 method")
		}
	}
	for _, x := range reg.kinds {
		if x.ID == k.ID {
			panic("orgcreds: 憑證種類重複登記:" + k.ID)
		}
	}
	k.Methods = append([]string{}, k.Methods...)
	reg.kinds = append(reg.kinds, k)
}

// RegisterKindForTest 測試用:不受「太晚登記」限制,測試結束自動取消登記
func RegisterKindForTest(t interface{ Cleanup(func()) }, k Kind) {
	registerLocked(k)
	t.Cleanup(func() {
		reg.Lock()
		defer reg.Unlock()
		for i := range reg.kinds {
			if reg.kinds[i].ID == k.ID {
				reg.kinds = append(reg.kinds[:i], reg.kinds[i+1:]...)
				return
			}
		}
	})
}

// Kinds 已登記的種類(登記順序;複本)。呼叫後就不能再登記
func Kinds() []Kind {
	reg.Lock()
	defer reg.Unlock()
	reg.used = true
	return append([]Kind{}, reg.kinds...)
}

// KindByID 找已登記的種類。呼叫後就不能再登記
func KindByID(id string) (Kind, bool) {
	for _, k := range Kinds() {
		if k.ID == id {
			return k, true
		}
	}
	return Kind{}, false
}

// ---- 給種類實作用的小工具 ----

// Rejected 平台拒絕了憑證(401、403、被撤銷或停用)。訊息固定、不帶憑證與上游內容
func Rejected(platform string, why string) error {
	return service.Fail(400, "%s rejected the credential (%s); nothing was saved", platform, why)
}

// 限制
const (
	maxTokenLen = 1024
	hintMinLen  = 12 // token 太短時不給「最後 4 碼」提示(提示會洩漏太多)
)

// ParseTokenInput 一般 token 型憑證(PAT)的輸入檢查:要有 token、不能太長、不含空白與控制字元;提示是最後 4 碼。
// 給了 serviceAccountJson 一律 400(那是 gcp 用的欄位)
func ParseTokenInput(in CredentialInput) (secret, hint string, err error) {
	if len(in.ServiceAccountJSON) > 0 {
		return "", "", service.Fail(400, "serviceAccountJson is only for gcp; use token")
	}
	tok := strings.TrimSpace(in.Token)
	switch {
	case tok == "":
		return "", "", service.Fail(400, "token is required")
	case len(tok) > maxTokenLen:
		return "", "", service.Fail(400, "token is too long")
	case strings.IndexFunc(tok, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0:
		return "", "", service.Fail(400, "token must not contain whitespace or control characters")
	}
	if len(tok) >= hintMinLen {
		hint = tok[len(tok)-4:]
	}
	return tok, hint, nil
}

// PublicMessage 驗證失敗要對外說的話:本來就能對外的錯誤(egress.PublicError 的固定句子)照給,其他一律一句
func PublicMessage(err error) string {
	var he interface{ HTTPError() (int, map[string]any) }
	if errors.As(err, &he) {
		return err.Error()
	}
	return "could not reach the platform"
}
