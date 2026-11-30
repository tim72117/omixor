package orgcreds_test

import (
	"context"
	"testing"

	"omixor-core/module"
	"omixor-core/orgcreds"
	"omixor-core/secretbox"
)

// 外掛的「加上 → 拿掉 → 重開機 → 再加上」循環(用假外掛 ghostplug:有遷移、登記一種憑證):
// 拿掉外掛後憑證列還在、API 不列也不收、換金鑰(reseal)照樣處理;重開機(再跑遷移)成功;再加上之後資料原樣回來
func TestPluginRemovalKeepsCredentialRows(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	quiet := func(string, ...any) {}
	plug := func(t *testing.T) {
		tk := &testKind{}
		k := tk.kind()
		k.ID = "ghostplug"
		orgcreds.RegisterKindForTest(t, k)
		module.RegisterForTest(t, module.Module{ID: "ghostplug", Name: "Ghost", Migrations: []module.Migration{{
			Version: 1, Name: "things", Tables: []string{"omixor_ghostplug_things"},
			SQL: `create table if not exists omixor_ghostplug_things (id text primary key)`}}})
		if err := module.Migrate(ctx, e.st, quiet); err != nil {
			t.Fatal(err)
		}
	}
	configured := func() bool {
		for _, v := range list(t, e, e.alice) {
			if v.Kind == "ghostplug" {
				return v.Configured
			}
		}
		return false
	}

	t.Run("added", func(t *testing.T) {
		plug(t)
		code, out := e.raw(t, e.boss, "POST", credBase+"/ghostplug", `{"method":"pat","token":"`+secret+`"}`)
		if code != 200 {
			t.Fatalf("設定憑證:%d %s", code, out)
		}
		noSecret(t, "設定回應", out)
		if !configured() {
			t.Fatal("外掛在時要列出已設定")
		}
	})

	// 拿掉外掛(子測試的 Cleanup 已取消登記)→ 重開機
	if err := module.Migrate(ctx, e.st, quiet); err != nil {
		t.Fatalf("外掛拿掉後重開機要成功:%v", err)
	}
	if configured() {
		t.Fatal("外掛拿掉後 API 不該再列出它的憑證")
	}
	if code, out := e.raw(t, e.boss, "POST", credBase+"/ghostplug", `{"method":"pat","token":"`+secret+`"}`); code != 400 {
		t.Fatalf("外掛拿掉後不收設定:%d %s", code, out)
	}
	before, err := e.st.GetOrgSecret("o1", "ghostplug")
	if err != nil || before.Account != "tester" {
		t.Fatalf("憑證列要還在:%+v %v", before, err)
	}
	stats, err := orgcreds.ResealSecrets(e.st, box(t, key(2), key(1)))
	if err != nil || stats.Total != 1 || stats.Resealed != 1 || len(stats.Failed) != 0 {
		t.Fatalf("換金鑰要涵蓋已拿掉外掛的列:%+v %v", stats, err)
	}
	after, _ := e.st.GetOrgSecret("o1", "ghostplug")
	if after.KeyID != secretbox.KeyID(key(2)) || after.Account != "tester" {
		t.Fatalf("換成新金鑰、其他欄位不變:%+v", after)
	}

	t.Run("re-added", func(t *testing.T) {
		plug(t)
		if !configured() {
			t.Fatal("再加上外掛,原本的憑證要原樣回來")
		}
	})
}
