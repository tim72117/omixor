// Package testutil 放各套件測試共用的小工具,只給 _test.go 匯入。
// 只依賴標準函式庫,不匯入任何 core 套件(避免循環)。
package testutil

import (
	"bytes"
	"encoding/json"
	"log"
	"strings"
	"testing"
	"time"
)

// WaitFor 每 10ms 檢查一次 cond,最多等 5 秒;逾時就以 what 說明在等什麼並失敗
func WaitFor(t testing.TB, cond func() bool, what string) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("等不到條件:" + what)
}

// MustJSON 序列化失敗就 panic(測試資料不該序列化失敗)
func MustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// CaptureLog 把標準 log 導進回傳的緩衝區,測試結束還原成原本的輸出
func CaptureLog(t testing.TB) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(old) })
	return &buf
}

// Sha40 回傳 40 個 c 組成的假 commit sha
func Sha40(c byte) string { return strings.Repeat(string(c), 40) }
