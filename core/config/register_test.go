package config

import (
	"strings"
	"testing"
)

// 外掛登記的測試變數:在 package init 登記(和真正的外掛一樣);只存在於 config 的測試執行檔,不進 docs/configuration.md
var (
	regPort = Register(&Var{Name: "OMIXOR_TEST_PLUGIN_PORT", Kind: Int, Default: "7", Range: &[2]int{1, 100}, Group: GroupServer, Programs: progs(Server),
		Doc: "測試用外掛變數"})
	regSecret = Register(&Var{Name: "OMIXOR_TEST_PLUGIN_SECRET", Legacy: []string{"OPS_TEST_PLUGIN_SECRET"}, Kind: String, Secret: true, Group: GroupServer, Programs: progs(Server, MCP),
		RequiredFor: progs(MCP), Doc: "測試用外掛機密"})
)

func mustPanic(t *testing.T, want string, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("應該 panic(含 %q)", want)
		}
		if s, _ := r.(string); !strings.Contains(s, want) {
			t.Fatalf("panic 訊息 %q 不含 %q", s, want)
		}
	}()
	fn()
}

func TestRegisterAppearsEverywhere(t *testing.T) {
	if v, ok := Lookup("OMIXOR_TEST_PLUGIN_PORT"); !ok || v != regPort {
		t.Fatal("Lookup 找不到登記的變數")
	}
	if v, ok := Lookup("OPS_TEST_PLUGIN_SECRET"); !ok || v != regSecret {
		t.Fatal("舊名稱也要能 Lookup")
	}
	if got := LoadFrom(mapEnv(nil)).Int(regPort); got != 7 {
		t.Fatalf("預設值 = %d", got)
	}
	if u := Usage(Server); !strings.Contains(u, "OMIXOR_TEST_PLUGIN_PORT") || !strings.Contains(u, "舊名稱:OPS_TEST_PLUGIN_SECRET") {
		t.Error("Usage(Server) 要列出登記的變數")
	}
	if strings.Contains(Usage(Local), "OMIXOR_TEST_PLUGIN") {
		t.Error("Usage(Local) 不該列只給 server/web 的外掛變數")
	}
	if md := Markdown(); !strings.Contains(md, "`OMIXOR_TEST_PLUGIN_SECRET`") {
		t.Error("Markdown 要列出登記的變數")
	}
	if c := LoadFrom(mapEnv(map[string]string{"OPS_TEST_PLUGIN_SECRET": "s3cret-value-xyz"})); c.Str(regSecret) != "s3cret-value-xyz" {
		t.Error("舊名稱要能讀到")
	}
}

func TestRegisteredVarValidated(t *testing.T) {
	base := map[string]string{"OMIXOR_DATABASE_URL": "postgres://u:p@h/db"}
	with := func(k, v string) func(string) string {
		m := map[string]string{k: v}
		for bk, bv := range base {
			m[bk] = bv
		}
		return mapEnv(m)
	}
	err := LoadFrom(with("OMIXOR_TEST_PLUGIN_PORT", "abc")).Validate(Server)
	if err == nil || !strings.Contains(err.Error(), "OMIXOR_TEST_PLUGIN_PORT 要是整數") {
		t.Fatalf("型別錯誤要點名變數:%v", err)
	}
	err = LoadFrom(with("OMIXOR_TEST_PLUGIN_PORT", "1000")).Validate(Server)
	if err == nil || !strings.Contains(err.Error(), "OMIXOR_TEST_PLUGIN_PORT 要在 1 到 100 之間") {
		t.Fatalf("範圍錯誤:%v", err)
	}
	if err := LoadFrom(with("OMIXOR_TEST_PLUGIN_PORT", "50")).Validate(Server); err != nil {
		t.Fatal(err)
	}
	// 必填只對指定的程式
	err = LoadFrom(mapEnv(nil)).Validate(MCP)
	if err == nil || !strings.Contains(err.Error(), "OMIXOR_TEST_PLUGIN_SECRET 沒設(必填)") {
		t.Fatalf("MCP 要求必填:%v", err)
	}
	if err := LoadFrom(with("X", "")).Validate(Server); err != nil {
		t.Fatalf("Server 不要求:%v", err)
	}
}

func TestRegisteredSecretMasked(t *testing.T) {
	c := LoadFrom(mapEnv(map[string]string{"OMIXOR_TEST_PLUGIN_SECRET": "plugin-secret-12345", "OMIXOR_TEST_PLUGIN_PORT": "bad"}))
	if s := c.String(); strings.Contains(s, "plugin-secret-12345") {
		t.Errorf("String() 洩漏機密:%s", s)
	}
	if got := c.Redact("連線失敗 plugin-secret-12345"); strings.Contains(got, "plugin-secret-12345") {
		t.Errorf("Redact 沒遮蔽:%s", got)
	}
}

func TestRegisterUnknownStillRejected(t *testing.T) {
	mustPanic(t, "未定義的設定", func() { LoadFrom(mapEnv(nil)).Str(&Var{Name: "OMIXOR_TEST_NOT_REGISTERED"}) })
	mustPanic(t, "已定義的設定名稱", func() { ProcessEnv("OMIXOR_TEST_NOT_REGISTERED") })
}

func TestRegisterLatePanics(t *testing.T) {
	LoadFrom(mapEnv(nil)) // 載入過了
	mustPanic(t, "太晚了", func() {
		Register(&Var{Name: "OMIXOR_TEST_LATE", Kind: String, Group: GroupServer, Programs: progs(Server), Doc: "x"})
	})
	mustPanic(t, "太晚了", func() { RegisterRule(Server, func(*Config) error { return nil }) })
	if _, ok := Lookup("OMIXOR_TEST_LATE"); ok {
		t.Fatal("太晚登記的不能留下")
	}
}

func TestRegisterRejectsBadDefinitions(t *testing.T) {
	// 這些在載入前才能走到各項檢查,所以直接呼叫 checkRegistered / add
	ok := func() *Var {
		return &Var{Name: "OMIXOR_TEST_X", Kind: Int, Group: GroupServer, Programs: progs(Server), Doc: "x"}
	}
	cases := map[string]func(v *Var){
		"OMIXOR_ 開頭":  func(v *Var) { v.Name = "FOO" },
		"Group":       func(v *Var) { v.Group = "亂寫" },
		"預設值自己就不合法":   func(v *Var) { v.Default = "abc" },
		"機密,不該有預設值":   func(v *Var) { v.Secret = true; v.Default = "1" },
		"Range":       func(v *Var) { v.Kind = String; v.Range = &[2]int{1, 2} },
		"Choices":     func(v *Var) { v.Kind = Enum },
		"必填的程式":       func(v *Var) { v.RequiredFor = progs(Local) },
		"舊名稱":         func(v *Var) { v.Legacy = []string{"FOO"} },
		"程式 nope 不認得": func(v *Var) { v.Programs = []Program{"nope"} },
	}
	for want, mod := range cases {
		v := ok()
		mod(v)
		mustPanic(t, want, func() { checkRegistered(v) })
	}
	checkRegistered(ok()) // 正常的不 panic
}

func TestAddDuplicatePanics(t *testing.T) {
	// 與內建、與已登記的外掛變數、與舊名稱重複都 panic;失敗前不能留下半個登記
	n := len(All)
	for _, name := range []string{"OMIXOR_DATABASE_URL", "OPS_DATABASE_URL", "OMIXOR_TEST_PLUGIN_PORT", "OPS_TEST_PLUGIN_SECRET"} {
		mustPanic(t, "名稱重複 "+name, func() {
			add(&Var{Name: name, Kind: String, Group: GroupServer, Programs: progs(Server), Doc: "x"})
		})
	}
	mustPanic(t, "名稱重複 OPS_TEST_PLUGIN_SECRET", func() {
		add(&Var{Name: "OMIXOR_TEST_DUP_LEGACY", Legacy: []string{"OPS_TEST_PLUGIN_SECRET"}, Kind: String, Group: GroupServer, Programs: progs(Server), Doc: "x"})
	})
	if len(All) != n {
		t.Fatal("重複登記不能改到 All")
	}
}
