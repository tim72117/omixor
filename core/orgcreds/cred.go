// Package orgcreds 是組織憑證(write-only、加密存放)的共用機制:任何外掛都能用,不必 import 特定模組。
//
//	cred.go      Cred(解密後的憑證,印出時遮住機密)、TokenSource / StoreSource(後端取用憑證的唯一入口)
//	kind.go      憑證種類(Kind)的登記:種類由模組在 init 登記(RegisterKind),這個套件不認得任何平台
//	service.go   規則(列出、設定、刪除、重新驗證;權限、write-only、稽核)
//	routes.go    REST 路由 /api/orgs/{org}/integrations/credentials[/{kind}[/delete|/test]](由 core/api 掛上)
//	reseal.go    金鑰輪替(重新加密所有憑證,包含沒有登記種類的列)
//
// 資料存在 store 的 omixor_org_secrets(kind 欄位只檢查格式,見 store.ValidSecretKind)。
// 外掛被拿掉(種類沒登記)時,那些列原封不動留在表裡:列表看不到、設定與刪除與測試回 400,reseal 照樣處理。
package orgcreds

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"omixor-core/secretbox"
	"omixor-core/service"
	"omixor-core/store"
)

// 組織的憑證怎麼被取用:TokenSource。
// 後端(讀 PR、Actions、Cloud Run 之類)只透過 TokenSource 拿憑證,不直接碰 store 或 secretbox;
// 雲端 server 用 StoreSource(解密存在 store 的密文),console 之類的宿主可以注入別的來源(例如本機設定檔)。

// Cred 一份解密後的憑證。Secret 是 token 或服務帳戶 JSON 原文。
// 印出、轉 JSON、轉 log 一律遮住 Secret(不小心 %v、%+v、%#v、json.Marshal、slog 都不會外流);要用請明確讀 Secret
type Cred struct {
	Kind   string
	Method string
	Secret string
}

const redacted = "[redacted]"

func (c Cred) String() string   { return fmt.Sprintf("Cred{%s/%s %s}", c.Kind, c.Method, redacted) }
func (c Cred) GoString() string { return c.String() }
func (c Cred) MarshalJSON() ([]byte, error) {
	return []byte(`{"kind":` + quote(c.Kind) + `,"method":` + quote(c.Method) + `,"secret":"` + redacted + `"}`), nil
}
func (c Cred) LogValue() slog.Value {
	return slog.GroupValue(slog.String("kind", c.Kind), slog.String("method", c.Method), slog.String("secret", redacted))
}

func quote(s string) string { return fmt.Sprintf("%q", s) }

// TokenSource 取某個組織某種平台目前的憑證。沒設定回 ErrNoCredential(用 errors.Is 辨認)
type TokenSource interface {
	Token(ctx context.Context, org, kind string) (Cred, error)
}

// ErrNoCredential 這個組織沒有設定該平台的憑證
var ErrNoCredential = service.Fail(404, "no credential is configured for this organization and platform")

// ErrNoKey 沒設 OMIXOR_SECRET_KEY:不能存也不能讀憑證
var ErrNoKey = service.Fail(503, "credential storage is unavailable: the server operator must set OMIXOR_SECRET_KEY (32 bytes) first")

// StoreSource 從 store 讀密文、用 Box 解密(AAD 綁組織與 kind;搬到別的組織或種類解不開)
type StoreSource struct {
	Store store.Store
	Box   secretbox.Box // nil = 沒設金鑰:一律 503
}

var _ TokenSource = StoreSource{}

// secretContext 密文綁定的用途(secretbox v2 的 context)。格式變了要換版本字尾,舊資料才不會被誤解
func secretContext(org, kind string) string { return "org:" + org + "/kind:" + kind + "/v1" }

func (s StoreSource) Token(_ context.Context, org, kind string) (Cred, error) {
	if s.Box == nil {
		return Cred{}, ErrNoKey
	}
	row, err := s.Store.GetOrgSecret(org, kind)
	if errors.Is(err, store.ErrNotFound) {
		return Cred{}, ErrNoCredential
	}
	if err != nil {
		return Cred{}, err
	}
	plain, err := s.Box.OpenWith(row.Sealed, secretContext(org, kind))
	if err != nil { // 原因(金鑰換了、資料被改)對外只有一句,不帶密文與金鑰細節
		return Cred{}, service.Fail(500, "the stored credential cannot be decrypted (the server key may have changed); set the credential again")
	}
	return Cred{Kind: kind, Method: row.Method, Secret: string(plain)}, nil
}
