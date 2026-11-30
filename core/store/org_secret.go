package store

import (
	"fmt"
	"regexp"

	"omixor-core/model"
)

// ---- 組織的整合憑證(加密後存放;表定義在 schema_org_secrets.go,方法在 pg_org_secret.go) ----
//
// 存的是 sealed(core/secretbox 的密文);store 不認得明文,加解密在模組(core/modules/integrations)。
// 列表與狀態只用 OrgSecretMeta(沒有密文),只有 GetOrgSecret 會回傳 sealed。

var secretKindRe = regexp.MustCompile(orgSecretKindPattern)

// ValidSecretKind kind 的格式:小寫英數與底線、字母開頭、2 到 32 字(資料庫的檢查約束用同一個 pattern);
// kind 由整合模組自己定義,store 不維護清單
func ValidSecretKind(kind string) bool { return secretKindRe.MatchString(kind) }

// OrgSecretMeta 一筆憑證的非機密資訊(列表、狀態用;不含密文)
type OrgSecretMeta struct {
	Org, Kind  string
	Method     string
	KeyID      string // 加密用的金鑰代號
	Hint       string // token 最後 4 碼或服務帳戶 email
	Account    string // 驗證時查到的帳號
	Scopes     []string
	CheckedAt  *model.Time // nil = 還沒驗證過
	CheckError string      // 最近一次驗證的失敗原因(空 = 成功);不含機密
	UpdatedAt  model.Time
	SetBy      string // 最後設定的人(actor id)
}

// OrgSecret 一筆憑證:非機密資訊加密後的密文
type OrgSecret struct {
	OrgSecretMeta
	Sealed string // secretbox v2 密文
}

// OrgSecretRef 一筆憑證的位置(重新加密時列舉用)
type OrgSecretRef struct{ Org, Kind string }

func checkSecretKind(kind string) error {
	if !ValidSecretKind(kind) {
		return fmt.Errorf("組織憑證的 kind 格式不對(小寫英數與底線、字母開頭、2 到 32 字):%q", kind)
	}
	return nil
}
