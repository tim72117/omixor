package integrations

import "omixor-core/orgcreds"

// 組織的整合憑證(GitHub、GitLab、GCP)的機制在 core/orgcreds(任何外掛共用,核心掛路由);這個檔只留這個模組讀憑證用的名字,
// 指向 orgcreds 同一個型別。讀 PR、Actions、Cloud Run 的程式只透過 TokenSource 拿憑證,不直接碰 store 或 secretbox。
// 憑證的種類(github、gitlab、gcp)在 kinds.go 登記。

// 憑證的種類(對應 store 的 omixor_org_secrets.kind)
const (
	CredGitHub = "github"
	CredGitLab = "gitlab"
	CredGCP    = "gcp"
)

type (
	// Cred 一份解密後的憑證(印出時遮住 Secret)
	Cred = orgcreds.Cred
	// TokenSource 取某個組織某種平台目前的憑證
	TokenSource = orgcreds.TokenSource
	// StoreSource 從 store 讀密文、用 Box 解密
	StoreSource = orgcreds.StoreSource
	// Identity 驗證成功時查到的資訊(都不是機密)
	Identity = orgcreds.Identity
)

// ErrNoCredential 這個組織沒有設定該平台的憑證(用 errors.Is 辨認)
var ErrNoCredential = orgcreds.ErrNoCredential

// source 取憑證的來源(預設讀 store;瀏覽器授權的憑證換成 access token,見 oauth_token.go。宿主可換)
func (s *Service) source() TokenSource {
	if s.Source != nil {
		return s.Source
	}
	return oauthSource{s}
}

// trunc 錯誤訊息裡回顯輸入時截短(以字為單位)
func trunc(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
