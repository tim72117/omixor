package server

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// 洩漏掃描的三組規則(刻意不同):
//   - credentialWords:角色憑證頁的回應整段轉小寫後比對,連「credential」「secret」這些字都不能出現;
//     其他整合回應的錯誤句子可以提到這些字,所以那裡不用這組
//   - secretShapes:整合回應裡 token、金鑰的樣子(大小寫要一致)
//   - tokenShapes:組織憑證寫入後的回應與稽核,不能有測試用的 token 片段
var (
	credentialWords = []string{"credential", "secret", "omx_"}
	secretShapes    = []string{"omx_", "ghp_", "glpat-", "PRIVATE KEY", "access_token"}
	tokenShapes     = []string{ghSecret, "SECRETtokenVALUE", "PRIVATE KEY", "-----BEGIN"}
)

// noLeaks body 裡不能含任何一個 patterns(照字面比對);what 說明是哪個情境
func noLeaks(t *testing.T, body, what string, patterns ...string) {
	t.Helper()
	for _, bad := range patterns {
		if strings.Contains(body, bad) {
			t.Fatalf("%s:不能帶憑證 %q:%s", what, bad, body)
		}
	}
}

// noCredentials 回應裡不能有角色憑證、密鑰、token
func noCredentials(t *testing.T, w *httptest.ResponseRecorder, what string) {
	t.Helper()
	noLeaks(t, strings.ToLower(w.Body.String()), what, credentialWords...)
}

// noSecrets 整合回應裡不能有 token、金鑰的樣子(錯誤句子可以提到「credential」這個詞,所以不用 noCredentials)
func noSecrets(t *testing.T, w *httptest.ResponseRecorder, what string) {
	t.Helper()
	noLeaks(t, w.Body.String(), what, secretShapes...)
}

// noToken 回應(與稽核)裡沒有任何一段 token
func noToken(t *testing.T, s, what string) {
	t.Helper()
	noLeaks(t, s, what, tokenShapes...)
}
