package model

import (
	"strings"
	"testing"
)

// 功能清單:key 不重複;分頁的所屬頁面有登記且排在前面;實驗功能預設關、有說明;必要的預設開
func TestFeatureCatalog(t *testing.T) {
	seen := map[string]bool{}
	for _, f := range Features {
		if f.Key == "" || f.Name == "" || f.Description == "" {
			t.Fatalf("欄位不完整:%+v", f)
		}
		if seen[f.Key] {
			t.Fatalf("key 重複:%s", f.Key)
		}
		seen[f.Key] = true
		if f.Parent != "" {
			if !seen[f.Parent] {
				t.Fatalf("%s 的所屬頁面 %s 要先登記", f.Key, f.Parent)
			}
			if !strings.HasPrefix(f.Key, f.Parent+".") {
				t.Fatalf("分頁的 key 要是「頁面.分頁」:%s", f.Key)
			}
			if p, _ := FeatureByKey(f.Parent); p.Parent != "" {
				t.Fatalf("只有兩層:%s", f.Key)
			}
			if f.Required {
				t.Fatalf("分頁不能是必要的:%s", f.Key)
			}
		}
		if f.Experimental && (f.Default || f.ExperimentalNote == "") {
			t.Fatalf("實驗功能預設關、要有說明:%s", f.Key)
		}
		// 要另外接外部系統的功能(旁白發佈、網站訪客)預設關,其他已實作的預設開
		optIn := f.Key == "pipelines.voice" || f.Key == "monitoring.visitors"
		if !f.Experimental && f.Default == optIn {
			t.Fatalf("已實作的預設開(旁白發佈、網站訪客除外):%s", f.Key)
		}
		if f.Required && (!f.Default || f.Experimental) {
			t.Fatalf("必要的預設開:%s", f.Key)
		}
		if f.Edition != EditionStable && f.Edition != EditionDev {
			t.Fatalf("版本要是 stable 或 dev:%s %q", f.Key, f.Edition)
		}
		if f.Experimental && f.Edition != EditionDev {
			t.Fatalf("實驗功能只能在開發版:%s", f.Key)
		}
		if f.Required && f.Edition != EditionStable {
			t.Fatalf("必要的功能要在正式版:%s", f.Key)
		}
		if f.Parent != "" {
			if p, _ := FeatureByKey(f.Parent); p.Edition == EditionDev && f.Edition != EditionDev {
				t.Fatalf("分頁的版本不能比所屬頁面低(頁面是開發版,分頁也要是):%s", f.Key)
			}
		}
	}
	// 正式版的頁面:有分頁的話,至少一個分頁也在正式版;沒有的(例如只有核心時的 pipelines、monitoring,
	// 它們的正式版分頁在外掛)頁面必須被判定為關閉,不能留下空頁面。完整組合的檢查在 core/modules/catalog_test.go
	for _, p := range Features {
		if p.Parent != "" || p.Edition != EditionStable {
			continue
		}
		hasChild, stableChild := false, false
		for _, c := range Features {
			if c.Parent == p.Key {
				hasChild = true
				stableChild = stableChild || c.Edition == EditionStable
			}
		}
		if hasChild && !stableChild && (OrgSystemSettings{}).Enabled(ServerFeatures{}, p.Key) {
			t.Fatalf("正式版的頁面 %s 沒有正式版的分頁,預設要是關的(不能有空頁面)", p.Key)
		}
	}
	if f, _ := FeatureByKey("familyAssistant"); f.Edition != EditionDev {
		t.Fatal("家庭助理還在框架階段,屬於開發版")
	}
	for _, k := range []string{"overview", "settings", "system"} {
		if f, ok := FeatureByKey(k); !ok || !f.Required {
			t.Fatalf("%s 要是必要的", k)
		}
	}
}

// allOn 系統層全部開放(測試用)
func allOn() ServerFeatures {
	m := map[string]bool{}
	for _, f := range Features {
		m[f.Key] = true
	}
	return ServerFeatures{Features: m}
}

// Enabled:必要的一律開;頁面關了分頁不顯示;分頁全關時頁面也不顯示;沒登記的 key 當作開
func TestFeatureEnabled(t *testing.T) {
	srv := allOn()
	s := OrgSystemSettings{Features: map[string]bool{"settings": false, "overview": false}}
	if !s.Enabled(srv, "settings") || !s.Enabled(srv, "overview") || !s.Enabled(srv, "system") {
		t.Fatal("必要的一律開")
	}
	if !s.Enabled(srv, "development") || !s.Enabled(srv, "development.issues") || s.Enabled(srv, "development.overview") {
		t.Fatal("預設:已實作的開、實驗的關")
	}
	if !s.Enabled(srv, "nope.unknown") {
		t.Fatal("沒登記的 key 當作開")
	}
	s.Features["development"] = false
	if s.Enabled(srv, "development") || s.Enabled(srv, "development.issues") || !s.Own(srv, "development.issues") {
		t.Fatal("頁面關了分頁不顯示(分頁自己的開關不變)")
	}
	s.Features["development"] = true
	s.Features["pipelines.runs"] = false
	if s.Enabled(srv, "pipelines") {
		t.Fatal("分頁全關時頁面也不顯示")
	}
	s.Features["pipelines.runs"] = true
	if !s.Enabled(srv, "pipelines") || !s.Enabled(srv, "pipelines.runs") {
		t.Fatal("系統層開放時:打開實驗分頁")
	}
	// 系統層用預設(實驗分頁不開放):組織存著開也不生效,也不算頁面的分頁
	def := ServerFeatures{}
	if s.Enabled(def, "pipelines.runs") || s.Own(def, "pipelines.runs") {
		t.Fatal("系統層沒開放的分頁存著開也不生效")
	}
	if !s.Features["pipelines.runs"] {
		t.Fatal("存著的值保留")
	}
	if !s.Enabled(srv, "channels") {
		t.Fatal("沒有分頁的頁面")
	}
	// 頁面的分頁全部沒開放(系統層關掉):頁面不顯示,不會留下空頁面;沒有分頁的頁面不受影響
	off := ServerFeatures{Features: map[string]bool{"pipelines.runs": false, "pipelines.deployments": false, "pipelines.environments": false, "pipelines.voice": false}}
	s2 := OrgSystemSettings{Features: map[string]bool{}}
	if s2.Enabled(off, "pipelines") || s2.Enabled(off, "pipelines.runs") || !s2.Enabled(off, "channels") {
		t.Fatal("分頁在系統層全部沒開放時,頁面也不顯示")
	}
	// 系統層關掉頁面:頁面與分頁都不可用
	off = ServerFeatures{Features: map[string]bool{"incidents": false}}
	if s2.Enabled(off, "incidents") || s2.Enabled(off, "incidents.list") || off.Has("incidents.list") || !off.Own("incidents.list") {
		t.Fatal("系統層關掉頁面,分頁也沒開放(分頁自己的開關不變)")
	}
}

// 系統層:預設照 Edition(原本正式版的開放、原本只有開發版的不開放);必要的永遠開放;沒登記的 key 當作開
func TestServerFeatures(t *testing.T) {
	def := ServerFeatures{}
	for _, f := range Features {
		want := f.Edition == EditionStable
		if f.SystemDefault() != want || def.Own(f.Key) != want {
			t.Fatalf("系統層預設:%s %v", f.Key, def.Own(f.Key))
		}
	}
	for _, k := range []string{"familyAssistant", "mcpGateway", "development.overview"} {
		if def.Has(k) {
			t.Fatalf("%s 預設不開放", k)
		}
	}
	if len(def.Available()) >= len(Features) || def.LegacyEdition() != EditionStable {
		t.Fatal("預設不是全部開放;相容的 edition 是 stable")
	}
	s := ServerFeatures{Features: map[string]bool{"settings": false, "familyAssistant": true, "channels": false}}
	if !s.Own("settings") || !s.Has("system") || !s.Has("familyAssistant") || s.Has("channels") || !s.Has("nope") {
		t.Fatal("必要的永遠開放;改過的照改過的;沒登記的當作開")
	}
	if s.LegacyEdition() != EditionDev {
		t.Fatal("開放了原本開發版的功能,相容的 edition 是 dev")
	}
	if len(allOn().Available()) != len(Features) {
		t.Fatal("全部開放時列全部")
	}
	c := s.Clone()
	c.Features["channels"] = true
	if s.Features["channels"] {
		t.Fatal("Clone 要深拷貝")
	}
}

// 退場的 key:存著的舊值當作新 key 的值(新 key 有值時以新 key 為準);搬移後只剩新 key
func TestLegacyFeatureKeys(t *testing.T) {
	if CanonicalFeatureKey("development.github") != "development.repos" || CanonicalFeatureKey("cabinet") != "cabinet" {
		t.Fatal("CanonicalFeatureKey")
	}
	if v, ok := StoredFeature(map[string]bool{"development.github": false}, "development.repos"); !ok || v {
		t.Fatal("只有舊 key 時用舊值")
	}
	if v, ok := StoredFeature(map[string]bool{"development.github": false, "development.repos": true}, "development.repos"); !ok || !v {
		t.Fatal("新 key 有值時以新 key 為準")
	}
	if _, ok := StoredFeature(map[string]bool{}, "development.repos"); ok {
		t.Fatal("都沒有時 ok = false")
	}
	m := map[string]bool{"development.github": false}
	MigrateLegacyFeatures(m)
	if v, ok := m["development.repos"]; !ok || v || len(m) != 1 {
		t.Fatal(m)
	}
	m = map[string]bool{"development.github": false, "development.repos": true}
	MigrateLegacyFeatures(m)
	if !m["development.repos"] || len(m) != 1 {
		t.Fatal(m)
	}
	for old := range LegacyFeatureKeys {
		if _, ok := FeatureByKey(old); ok {
			t.Fatal("退場的 key 不該再登記:", old)
		}
	}
}

// 空頁面規則:有登記分頁的頁面,至少要有一個分頁實際開著(系統層開放 && 組織層開)才算開;
// 不看建置組合:分頁一個都沒有開放(例如只有核心、分頁都在外掛)時,頁面一律關
func TestPageNeedsEnabledTab(t *testing.T) {
	for _, p := range Features {
		if p.Parent != "" {
			continue
		}
		tabs := 0
		for _, c := range Features {
			if c.Parent == p.Key {
				tabs++
			}
		}
		if tabs == 0 {
			continue
		}
		// 系統層預設 + 組織預設:頁面開 <=> 有分頁實際開著
		srv, org := ServerFeatures{}, OrgSystemSettings{}
		anyOn := false
		for _, c := range Features {
			anyOn = anyOn || (c.Parent == p.Key && org.Enabled(srv, c.Key))
		}
		if got := org.Enabled(srv, p.Key); got != anyOn {
			t.Fatalf("%s:頁面 %v 但分頁有開 = %v", p.Key, got, anyOn)
		}
		// 系統層全部開放、組織把分頁全關:頁面關
		all, off := allOn(), OrgSystemSettings{Features: map[string]bool{}}
		for _, c := range Features {
			if c.Parent == p.Key {
				off.Features[c.Key] = false
			}
		}
		if off.Enabled(all, p.Key) {
			t.Fatalf("%s 的分頁全關時頁面要關", p.Key)
		}
		// 組織打開任一個系統層開放的分頁,頁面就開
		for _, c := range Features {
			if c.Parent == p.Key {
				off.Features[c.Key] = true
				if !off.Enabled(all, p.Key) || !off.Enabled(all, c.Key) {
					t.Fatalf("%s 開著時頁面 %s 要開", c.Key, p.Key)
				}
				break
			}
		}
	}
	// 只有核心(pipelines.voice、monitoring.visitors 都不存在)時:頁面關著,即使系統層全開放也沒有穩定分頁讓它預設打開
	for _, k := range []string{"pipelines", "monitoring"} {
		if _, ok := FeatureByKey(k + map[string]string{"pipelines": ".voice", "monitoring": ".visitors"}[k]); ok {
			continue // 外掛編進來了:完整組合由 core/modules/catalog_test.go 檢查
		}
		if (OrgSystemSettings{}).Enabled(ServerFeatures{}, k) || (OrgSystemSettings{}).Enabled(allOn(), k) {
			t.Fatalf("只有核心時 %s 不該是開的(預設只有實驗分頁)", k)
		}
	}
}
