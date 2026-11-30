package facebook_test

import (
	"context"
	"strings"
	"testing"
)

func TestSettingsAuthzAndValidation(t *testing.T) {
	e, boss, alice := newEnv(t)
	carol := e.login("evo-carol")

	// 成員讀得到(沒存過 = 預設);非成員 403
	r := getOK(t, e, alice, "settings")
	if r["saved"] != false || r["effectiveVersion"] != "v24.0" || r["apiVersion"] != "" || len(list(t, r["pages"])) != 0 {
		t.Fatalf("%v", r)
	}
	code, out := e.as(carol, "GET", o1+"settings", "")
	e.want(403, code, out, "非成員讀")

	// 只有組織管理員能改
	code, out = e.as(alice, "POST", o1+"settings", `{"apiVersion":"v25.0"}`)
	e.want(403, code, out, "成員改")
	code, out = e.as(carol, "POST", o1+"settings", `{"apiVersion":"v25.0"}`)
	e.want(403, code, out, "非成員改")
	code, out = e.as(boss, "POST", o1+"settings", `{"apiVersion":"v25.0","pages":[{"id":"`+pageA+`","name":" 品牌 A "}]}`)
	e.want(200, code, out, "管理員改")
	r = result(t, out)
	if r["effectiveVersion"] != "v25.0" || r["saved"] != true || list(t, r["pages"])[0].(map[string]any)["name"] != "品牌 A" {
		t.Fatalf("%v", r)
	}
	// 沒給的欄位不動
	code, out = e.as(boss, "POST", o1+"settings", `{"apiVersion":"v26.1"}`)
	e.want(200, code, out, "只改版本")
	if r = result(t, out); len(list(t, r["pages"])) != 1 || r["apiVersion"] != "v26.1" {
		t.Fatalf("%v", r)
	}
	// 空字串 = 回到預設
	code, out = e.as(boss, "POST", o1+"settings", `{"apiVersion":""}`)
	e.want(200, code, out, "清掉版本")
	if r = result(t, out); r["effectiveVersion"] != "v24.0" {
		t.Fatalf("%v", r)
	}

	long := strings.Repeat("字", 101)
	many := `{"id":"1"}` + strings.Repeat(`,{"id":"2"}`, 50)
	for name, body := range map[string]string{
		"版本太舊":    `{"apiVersion":"v20.0"}`,
		"版本格式":    `{"apiVersion":"24"}`,
		"版本不是數字":  `{"apiVersion":"latest"}`,
		"專頁 id":   `{"pages":[{"id":"abc"}]}`,
		"重複專頁":    `{"pages":[{"id":"1"},{"id":"1"}]}`,
		"名稱太長":    `{"pages":[{"id":"1","name":"` + long + `"}]}`,
		"超過 50 個": `{"pages":[` + many + `]}`,
	} {
		code, out = e.as(boss, "POST", o1+"settings", body)
		if code != 400 {
			t.Fatalf("%s:要 400,實際 %d %s", name, code, out)
		}
	}
}

// 外掛拿掉時資料庫的表原封不動:記錄表仍有這個模組,表與草稿都在;purge 要明確指令(這裡只確認「脫離」會被偵測、不動資料)
func TestRemovalKeepsDraftTable(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	code, out := e.as(alice, "POST", o1+"drafts", `{"message":"keep me"}`)
	e.want(200, code, out, "存草稿")
	det, err := e.pg.DetachedModules(context.Background(), []string{}) // 模擬這版程式沒編進 facebook
	if err != nil {
		t.Fatal(err)
	}
	if len(det) != 1 || det[0].Module != "facebook" || len(det[0].Tables) != 1 || det[0].Tables[0] != "omixor_facebook_drafts" {
		t.Fatalf("脫離的模組:%+v", det)
	}
	var n int
	if err := e.pg.ModuleDB().QueryRow(context.Background(), `select count(*) from omixor_facebook_drafts`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("表與草稿要還在:%d %v", n, err)
	}
	// 編進來的模組不能被 purge
	if err := e.pg.PurgeModule(context.Background(), "facebook", true); err == nil {
		t.Fatal("模組還在啟用中,purge 要拒絕")
	}
}
