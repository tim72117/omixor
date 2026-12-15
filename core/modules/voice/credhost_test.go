package voice_test

import "testing"

// 網址換了主機要刪掉舊 token;只改大小寫、結尾斜線或其他欄位保留
func TestSettingsHostChangeDropsCredential(t *testing.T) {
	e, boss, _ := newEnv(t)
	e.setup(boss)
	save := func(body string) {
		t.Helper()
		code, out := e.as(boss, "POST", o1+"settings", body)
		e.want(200, code, out, "改設定")
	}
	stored := func() bool {
		_, err := e.st.GetOrgSecret("o1", "voice")
		return err == nil
	}

	save(`{"baseUrl":"HTTPS://SITE.example.com/"}`)
	save(`{"bucket":"other-bucket"}`)
	if !stored() {
		t.Fatal("主機沒變不該刪憑證")
	}
	save(`{"baseUrl":"https://other.example.com"}`)
	if stored() {
		t.Fatal("換主機要刪憑證")
	}
}
