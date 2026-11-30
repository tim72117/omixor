package jira

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omixor-core/config"
	"omixor-core/module"
)

func testConfig(env map[string]string) *config.Config {
	return config.LoadFrom(func(k string) string { return env[k] }, config.Server)
}

func TestConfigDefaultsAndValues(t *testing.T) {
	if c, err := ConfigFrom(testConfig(nil)); err != nil || len(c.AllowedHosts) != 0 || c.CAFile != "" {
		t.Fatalf("沒設定要是最嚴格的預設:%+v %v", c, err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := ConfigFrom(testConfig(map[string]string{"OMIXOR_JIRA_ALLOWED_HOSTS": " Jira.Corp.Test , other.corp.test,jira.corp.test,", "OMIXOR_JIRA_CA_FILE": ca}))
	if err != nil || strings.Join(c.AllowedHosts, ",") != "jira.corp.test,other.corp.test" || c.CAFile != ca {
		t.Fatalf("%+v %v", c, err)
	}
}

// 格式不對一律回錯誤(伺服器據此拒絕啟動),訊息是中文、不含整串設定值
func TestConfigRejectsMalformed(t *testing.T) {
	notPEM := filepath.Join(t.TempDir(), "bad.pem")
	_ = os.WriteFile(notPEM, []byte("not a certificate"), 0o600)
	for name, env := range map[string]map[string]string{
		"主機帶 scheme": {"OMIXOR_JIRA_ALLOWED_HOSTS": "https://jira.corp.test"},
		"主機帶連接埠":     {"OMIXOR_JIRA_ALLOWED_HOSTS": "jira.corp.test:8443"},
		"主機帶路徑":      {"OMIXOR_JIRA_ALLOWED_HOSTS": "jira.corp.test/jira"},
		"CA 不存在":     {"OMIXOR_JIRA_CA_FILE": filepath.Join(t.TempDir(), "nope.pem")},
		"CA 不是 PEM":  {"OMIXOR_JIRA_CA_FILE": notPEM},
	} {
		_, err := ConfigFrom(testConfig(env))
		if err == nil || !strings.Contains(err.Error(), "OMIXOR_JIRA_") {
			t.Errorf("%s 要拒絕並指出變數:%v", name, err)
		}
	}
}

// 模組的 Configure 接上:通過才生效、不通過不動目前的設定
func TestModuleConfigureWiring(t *testing.T) {
	var m module.Module
	for _, x := range module.All() {
		if x.ID == ModuleID {
			m = x
		}
	}
	if m.Configure == nil {
		t.Fatal("模組要有 Configure")
	}
	prev := current.Load()
	t.Cleanup(func() { current.Store(prev) })
	if err := m.Configure(testConfig(map[string]string{"OMIXOR_JIRA_ALLOWED_HOSTS": "jira.corp.test"})); err != nil || len(loadConfig().AllowedHosts) != 1 {
		t.Fatalf("%v %+v", err, loadConfig())
	}
	if err := m.Configure(testConfig(map[string]string{"OMIXOR_JIRA_ALLOWED_HOSTS": "http://bad"})); err == nil || len(loadConfig().AllowedHosts) != 1 {
		t.Fatalf("不合格不能生效:%v", err)
	}
}
