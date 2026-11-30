package integrations

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"omixor-core/model"
	"omixor-core/service"
	"omixor-core/storetest"
)

// 真的 store(PG):OrgDoc kind = gcp 的存取、權限、稽核;存的 data 只有設定本身

func TestGCPDocStoreWithRealService(t *testing.T) {
	st := storetest.New(t)
	svc := &service.Service{Store: st}
	now := model.Now()
	_ = st.CreateOrg(model.Org{ID: "o1", Name: "組織一", CreatedAt: now})
	for _, u := range []struct{ id, email, role string }{{"u1", "boss@x", "admin"}, {"u2", "alice@x", "member"}} {
		_ = st.SaveUser(model.User{ID: u.id, Email: u.email, Role: "member", CreatedAt: now})
		_ = st.SaveMember(model.Member{Org: "o1", UserID: u.id, Email: u.email, Role: u.role, AddedAt: now})
	}
	boss := &model.Principal{User: model.User{ID: "u1", Email: "boss@x", Role: "member"}}
	alice := &model.Principal{User: model.User{ID: "u2", Email: "alice@x", Role: "member"}}
	mallory := &model.Principal{User: model.User{ID: "u9", Email: "m@x", Role: "member"}}

	deps := newGCPDeps(For(svc), nil, nil, GCPAllowList{"o1": {"proj-one"}})
	r := newGCPReader(deps)
	ctx := context.Background()

	v, err := r.GetSettings(ctx, alice, "o1")
	if err != nil || v.Saved || v.Region != GCPDefaultRegion || v.Auth != "adc" {
		t.Fatalf("沒存過是預設:%+v %v", v, err)
	}
	proj, svcs := "proj-one", []string{"api"}
	if _, err := r.SaveSettings(ctx, alice, "o1", GCPSettingsInput{Project: &proj}); asServiceError(err) == nil || asServiceError(err).Code != 403 {
		t.Fatalf("成員不能改:%v", err)
	}
	if _, err := r.GetSettings(ctx, mallory, "o1"); asServiceError(err) == nil || asServiceError(err).Code != 403 {
		t.Fatalf("非成員不能讀:%v", err)
	}
	other := "proj-other"
	if _, err := r.SaveSettings(ctx, boss, "o1", GCPSettingsInput{Project: &other}); asServiceError(err) == nil || asServiceError(err).Code != 403 {
		t.Fatalf("不在允許清單:%v", err)
	}
	if _, err := st.GetOrgDoc("o1", "gcp"); err == nil {
		t.Fatal("被拒的設定不能寫進 store")
	}
	saved, err := r.SaveSettings(ctx, boss, "o1", GCPSettingsInput{Project: &proj, Services: &svcs})
	if err != nil || !saved.Saved || saved.UpdatedAt == nil || saved.UpdatedBy == "" {
		t.Fatalf("%+v %v", saved, err)
	}
	d, err := st.GetOrgDoc("o1", "gcp")
	var data map[string]any
	if err != nil || json.Unmarshal(d.Data, &data) != nil || data["project"] != "proj-one" || data["saved"] != false || data["updatedAt"] != nil || data["updatedBy"] != nil || d.UpdatedAt == nil {
		t.Fatalf("data 只放設定本身:%s %v", d.Data, err)
	}
	back, err := r.GetSettings(ctx, alice, "o1")
	if err != nil || back.Project != "proj-one" || len(back.Services) != 1 || back.Jobs == nil || !back.Saved || back.UpdatedBy == "" {
		t.Fatalf("%+v %v", back, err)
	}
	audits, err := st.ListAudit(50)
	found := false
	for _, a := range audits {
		found = found || a.Action == "integration.gcp.save"
	}
	if err != nil || !found {
		t.Fatalf("要有稽核:%v %v", audits, err)
	}
}

func TestGCPScrubMasksPEM(t *testing.T) {
	got := gcpScrub("oops -----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgk\nabc\n-----END PRIVATE KEY----- done password=x1")
	if strings.Contains(got, "MIIEv") || strings.Contains(got, "x1") || !strings.Contains(got, "done") {
		t.Fatal(got)
	}
	if got := gcpScrub("-----BEGIN PRIVATE KEY-----\nMIIE"); strings.Contains(got, "MIIE") {
		t.Fatal("沒有結尾也要遮到最後:", got)
	}
}

// 匯入:成員不能匯入;格式不對或 ADC 不允許的略過;核心存過就不動;稽核是 integration.gcp.import
func TestGCPImport(t *testing.T) {
	st := storetest.New(t)
	svc := &service.Service{Store: st}
	now := model.Now()
	_ = st.CreateOrg(model.Org{ID: "o1", Name: "組織一", CreatedAt: now})
	for _, u := range []struct{ id, email, role string }{{"u1", "boss@x", "admin"}, {"u2", "alice@x", "member"}} {
		_ = st.SaveUser(model.User{ID: u.id, Email: u.email, Role: "member", CreatedAt: now})
		_ = st.SaveMember(model.Member{Org: "o1", UserID: u.id, Email: u.email, Role: u.role, AddedAt: now})
	}
	boss := &model.Principal{User: model.User{ID: "u1", Email: "boss@x", Role: "member"}}
	alice := &model.Principal{User: model.User{ID: "u2", Email: "alice@x", Role: "member"}}
	r := newGCPReader(newGCPDeps(For(svc), nil, nil, GCPAllowList{"o1": {"proj-one"}}))
	ctx := context.Background()

	if _, err := r.ImportSettings(ctx, alice, "o1", GCPImport{Project: "proj-one"}); asServiceError(err) == nil || asServiceError(err).Code != 403 {
		t.Fatalf("成員不能匯入:%v", err)
	}
	// ADC:專案不在允許清單略過,壞區域用預設,壞名稱略過、重複合併
	res, err := r.ImportSettings(ctx, boss, "o1", GCPImport{Project: "proj-other", Region: "BAD", Services: []string{"api", "api", "Bad_Name"}, Jobs: []string{"job-1"}})
	if err != nil || !res.Imported || res.Settings.Project != "" || res.Settings.Region != GCPDefaultRegion ||
		len(res.Settings.Services) != 1 || len(res.Settings.Jobs) != 1 || len(res.Skipped) != 3 || !res.Settings.Saved {
		t.Fatalf("%+v %v", res, err)
	}
	res, err = r.ImportSettings(ctx, boss, "o1", GCPImport{Project: "proj-one", Services: []string{"web"}})
	if err != nil || res.Imported || res.Settings.Services[0] != "api" || res.Settings.Project != "" {
		t.Fatalf("存過就不動:%+v %v", res, err)
	}
	audits, _ := st.ListAudit(50)
	found := false
	for _, a := range audits {
		found = found || a.Action == "integration.gcp.import"
	}
	if !found {
		t.Fatalf("要有匯入稽核:%v", audits)
	}
}
