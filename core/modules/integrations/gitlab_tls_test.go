package integrations

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"omixor-core/egress"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 真的 TLS 與撥號檢查(不注入 Transport):自簽憑證的自架 GitLab、CA 檔、內網位址與維運者名單

// glSelfSigned 自簽憑證(自己就是 CA),回傳憑證與 PEM 檔路徑(同 console 的 selfSigned)
func glSelfSigned(t *testing.T, hosts ...string) (tls.Certificate, string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: hosts[0]},
		DNSNames: hosts, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	kb, _ := x509.MarshalECPrivateKey(key)
	cert, err := tls.X509KeyPair(certPEM, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "corp-ca.pem")
	if err := os.WriteFile(path, certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	return cert, path
}

// glRealClient 真的 transport + 守門,名稱解析一律指到 127.0.0.1(模擬 gitlab.corp.test 解析到內網)
func glRealClient(o egress.Options) (*http.Client, error) {
	o.LookupHost = func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil }
	return egress.NewRealClient(o)
}

// tlsGitLab 起一台自簽憑證的假 GitLab,回 reader 用的環境(網址 https://gitlab.corp.test:PORT)
func tlsGitLab(t *testing.T, mutate func(*gitlabDeps)) (*glEnv, string) {
	t.Helper()
	cert, caPath := glSelfSigned(t, glTestHost)
	e := newGLEnv(t)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+glTestToken {
			w.WriteHeader(401)
			return
		}
		_, _ = w.Write([]byte(`{"id":7,"name":"shop","path_with_namespace":"web/shop"}`))
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	base := "https://" + glTestHost + ":" + port
	e.settings["acme"] = GitLabSettings{BaseURL: base, Projects: []string{"web/shop"}, Saved: true}
	e.deps.Transport, e.deps.NewClient, e.deps.CAFile = nil, glRealClient, caPath
	if mutate != nil {
		mutate(&e.deps)
	}
	e.r = newGitLabReader(e.deps)
	return e, caPath
}

func glProbe(e *glEnv) error {
	_, err := e.r.Jobs(context.Background(), glUser("acme"), "acme", "web/shop", 1) // 只要連得上就好
	return err
}

// glConnected 連上了:假伺服器對任何路徑都回專案物件,jobs 清單解不出陣列 → 固定的格式錯誤
func glConnected(err error) bool { return errors.Is(err, errGLFormat) }

// 內網位址(這裡是 loopback)預設被擋;維運者列在 AllowedHosts 才連得上
func TestGitLabPrivateBaseURLBlockedUnlessAllowed(t *testing.T) {
	e, _ := tlsGitLab(t, nil)
	if err := glProbe(e); !errors.Is(err, egress.ErrBlockedAddress) {
		t.Fatalf("內網位址要擋:%v", err)
	}
	e, _ = tlsGitLab(t, func(d *gitlabDeps) { d.AllowedHosts = []string{glTestHost} })
	if err := glProbe(e); !glConnected(err) {
		t.Fatalf("列入名單要連得上:%v", err)
	}
}

// 自簽憑證:沒指定 CA 要失敗;指定 CA 檔連得上;別的 CA 還是失敗;沒有略過驗證的選項(Options 沒有這個欄位)
func TestGitLabCAFile(t *testing.T) {
	allow := func(d *gitlabDeps) { d.AllowedHosts = []string{glTestHost} }
	e, _ := tlsGitLab(t, func(d *gitlabDeps) { allow(d); d.CAFile = "" })
	if err := glProbe(e); !errors.Is(err, egress.ErrUpstreamTLS) {
		t.Fatalf("自簽憑證沒指定 CA 要失敗:%v", err)
	}
	_, other := glSelfSigned(t, "other.test")
	e, _ = tlsGitLab(t, func(d *gitlabDeps) { allow(d); d.CAFile = other })
	if err := glProbe(e); !errors.Is(err, egress.ErrUpstreamTLS) {
		t.Fatalf("別的 CA 要失敗:%v", err)
	}
	e, _ = tlsGitLab(t, allow)
	if err := glProbe(e); !glConnected(err) {
		t.Fatalf("指定 CA 檔要連得上:%v", err)
	}
	// CA 檔壞掉:建立 client 失敗,錯誤不帶檔案內容
	bad := filepath.Join(t.TempDir(), "x.pem")
	_ = os.WriteFile(bad, []byte("not pem"), 0o644)
	e, _ = tlsGitLab(t, func(d *gitlabDeps) { allow(d); d.CAFile = bad })
	if err := glProbe(e); err == nil {
		t.Fatal("壞的 CA 檔要失敗")
	}
}
