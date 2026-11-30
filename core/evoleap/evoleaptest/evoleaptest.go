// Package evoleaptest 假的 evoleap 伺服器,給 api 與模組的測試共用(只給 _test.go 匯入)。
package evoleaptest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// me 測試用的登入 token → /api/me 的回應
var me = map[string]string{
	"evo-boss":   `{"user":{"id":"e1","email":"Boss@Example.com","name":"老闆","google":true}}`,
	"evo-alice":  `{"user":{"id":"e2","email":"alice@example.com","name":"Alice","google":true}}`,
	"evo-bob":    `{"user":{"id":"e3","email":"bob@example.com","name":"Bob","google":true}}`,
	"evo-pw":     `{"user":{"id":"e4","email":"pw@example.com","google":false}}`,
	"evo-random": `{"user":{"id":"e5","email":"random@example.com","google":true}}`,
	"evo-carol":  `{"user":{"id":"e6","email":"carol@example.com","name":"Carol","google":true}}`,
}

// Me 假的 evoleap /api/me:認得上面的 token,其餘回 {"user":null}
func Me(t *testing.T) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, ok := me[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]; ok {
			w.Write([]byte(u))
			return
		}
		w.Write([]byte(`{"user":null}`))
	}))
	t.Cleanup(s.Close)
	return s
}
