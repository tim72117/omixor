package integrations

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omixor-core/config"
	"omixor-core/orgcreds"
	"omixor-core/service"
)

// testCAPEM 一份有效的 CA 憑證(PEM;借 httptest 的測試憑證)
func testCAPEM(t *testing.T) string {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
}

func testConfig(env map[string]string) *config.Config {
	return config.LoadFrom(func(k string) string { return env[k] }, config.Server)
}

func TestConfigFromDefaults(t *testing.T) {
	c, err := ConfigFrom(testConfig(nil))
	if err != nil || len(c.GCPProjects) != 0 || len(c.AllowedHosts) != 0 || c.GitLabCAFile != "" {
		t.Fatalf("沒設定要是最嚴格的預設:%+v %v", c, err)
	}
}

func TestConfigFromValues(t *testing.T) {
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, []byte(testCAPEM(t)), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := ConfigFrom(testConfig(map[string]string{
		"OMIXOR_GCP_PROJECTS":              "acme=acme-prod,acme-stg;beta=beta-prod",
		"OMIXOR_INTEGRATION_ALLOWED_HOSTS": " Git.Corp.Test , other.corp.test,git.corp.test,",
		"OMIXOR_GITLAB_URL":                "https://GitLab.Corp.Test/sub",
		"OMIXOR_GITLAB_CA_FILE":            ca,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !c.GCPProjects.Allows("acme", "acme-stg") || c.GCPProjects.Allows("beta", "acme-prod") {
		t.Fatalf("GCP 清單:%v", c.GCPProjects)
	}
	want := []string{"git.corp.test", "other.corp.test", "gitlab.corp.test"} // 轉小寫、去重,OMIXOR_GITLAB_URL 的主機自動加入
	if strings.Join(c.AllowedHosts, ",") != strings.Join(want, ",") {
		t.Fatalf("主機:%v", c.AllowedHosts)
	}
	if c.GitLabCAFile != ca {
		t.Fatal(c.GitLabCAFile)
	}
}

// 格式不對一律回錯誤(伺服器據此拒絕啟動),而且訊息是中文、不含整串設定值
func TestConfigFromRejectsMalformed(t *testing.T) {
	notPEM := filepath.Join(t.TempDir(), "bad.pem")
	_ = os.WriteFile(notPEM, []byte("not a certificate"), 0o600)
	for name, env := range map[string]map[string]string{
		"GCP 缺 =":    {"OMIXOR_GCP_PROJECTS": "acme"},
		"GCP 專案格式":   {"OMIXOR_GCP_PROJECTS": "acme=Bad_Project"},
		"GCP 組織重複":   {"OMIXOR_GCP_PROJECTS": "acme=acme-prod;acme=acme-stg"},
		"主機帶 scheme": {"OMIXOR_INTEGRATION_ALLOWED_HOSTS": "https://git.corp.test"},
		"主機帶連接埠":     {"OMIXOR_INTEGRATION_ALLOWED_HOSTS": "git.corp.test:8443"},
		"CA 檔不存在":    {"OMIXOR_GITLAB_CA_FILE": "/nonexistent/ca.pem"},
		"CA 檔不是 PEM": {"OMIXOR_GITLAB_CA_FILE": notPEM},
	} {
		_, err := ConfigFrom(testConfig(env))
		if err == nil {
			t.Errorf("%s:要拒絕", name)
			continue
		}
		if v := env["OMIXOR_GCP_PROJECTS"]; v != "" && strings.Contains(err.Error(), v) && strings.Contains(v, ";") {
			t.Errorf("%s:訊息不該含整串設定值:%v", name, err)
		}
		if !strings.Contains(err.Error(), "OMIXOR_") {
			t.Errorf("%s:訊息要指出是哪個環境變數:%v", name, err)
		}
	}
}

// 設定接到各平台:GitLab 的連線選項帶主機例外與 CA,GCP 帶允許清單;三種憑證種類都登記了
func TestServiceWiring(t *testing.T) {
	s := &Service{Svc: &service.Service{}, conf: Config{GCPProjects: GCPAllowList{"o1": {"proj-one"}}, AllowedHosts: []string{"git.corp.test"}, GitLabCAFile: "/x/ca.pem"}}
	if d := s.gitlabDeps(); len(d.AllowedHosts) != 1 || d.CAFile != "/x/ca.pem" {
		t.Fatalf("%+v", d)
	}
	if o := s.httpOptions(); len(o.AllowedHosts) != 0 || o.CAFile != "" {
		t.Fatalf("GitHub、GCP 不放行內網主機也不換 CA:%+v", o)
	}
	if !s.gcpDeps().Allow.Allows("o1", "proj-one") {
		t.Fatal("GCP 允許清單沒接上")
	}
	for _, k := range []string{CredGitHub, CredGitLab, CredGCP} { // 憑證驗證在 kinds.go 登記,三種都有真的實作
		if kd, ok := orgcreds.KindByID(k); !ok || kd.Verify == nil || kd.Parse == nil {
			t.Fatalf("%s 沒有登記憑證種類", k)
		}
	}
}
