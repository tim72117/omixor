package integrations

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// ADC(metadata 伺服器)、服務帳戶金鑰(JWT)、token 快取、驗證

func TestGCPADCTokenFetchCacheAndRefresh(t *testing.T) {
	e := newGCPEnv(t)
	var flavor string
	e.g.set("/computeMetadata/v1/instance/service-accounts/default/token", func(w http.ResponseWriter, r *http.Request) {
		flavor = r.Header.Get("Metadata-Flavor")
		e.g.reply(w, 200, `{"access_token":"`+adcToken+`","expires_in":3600,"token_type":"Bearer"}`)
	})
	const path = "/computeMetadata/v1/instance/service-accounts/default/token"
	tok, adc, err := e.r.tokens.Access(context.Background(), "o1")
	if err != nil || !adc || tok != adcToken || flavor != "Google" {
		t.Fatalf("%q %v %v flavor=%q", tok, adc, err, flavor)
	}
	e.r.tokens.Access(context.Background(), "o1")
	e.r.tokens.Access(context.Background(), "o2x") // 另一個沒金鑰的組織共用同一個 ADC token
	if n := e.g.hit(path); n != 1 {
		t.Fatalf("快取內不重打 metadata:%d 次", n)
	}
	e.clock.Advance(58 * time.Minute) // 還差 2 分鐘過期:超過 1 分鐘的緩衝,仍有效
	e.r.tokens.Access(context.Background(), "o1")
	if n := e.g.hit(path); n != 1 {
		t.Fatalf("快過期前仍用快取:%d", n)
	}
	e.clock.Advance(90 * time.Second) // 剩不到 1 分鐘:換新的
	e.r.tokens.Access(context.Background(), "o1")
	if n := e.g.hit(path); n != 2 {
		t.Fatalf("快過期要換新的:%d", n)
	}
}

func TestGCPADCUnavailableIsPublicError(t *testing.T) {
	e := newGCPEnv(t)
	for name, h := range map[string]func(http.ResponseWriter, *http.Request){
		"500":      func(w http.ResponseWriter, r *http.Request) { e.g.reply(w, 500, `internal SECRET`) },
		"壞 JSON":   func(w http.ResponseWriter, r *http.Request) { e.g.reply(w, 200, `not json`) },
		"沒有 token": func(w http.ResponseWriter, r *http.Request) { e.g.reply(w, 200, `{"expires_in":3600}`) },
	} {
		e.g.set("/computeMetadata/v1/instance/service-accounts/default/token", h)
		_, _, err := newGCPTokens(e.deps).Access(context.Background(), "o1")
		if !errors.Is(err, errGCPNoADC) || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: %v", name, err)
		}
	}
	dead := e.deps
	dead.MetadataBase = "http://127.0.0.1:1" // 連不上
	if _, _, err := newGCPTokens(dead).Access(context.Background(), "o1"); !errors.Is(err, errGCPNoADC) {
		t.Fatal(err)
	}
}

// metadata client 不能被導到別處:轉址不跟、請求的主機不是指定的就拒絕
func TestGCPMetadataClientCannotBeRedirected(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("不該連到別的主機:%s %v", r.URL, r.Header)
		w.Write([]byte(`{"access_token":"x","expires_in":3600}`))
	}))
	defer other.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	}))
	defer redirector.Close()

	m := newGCPMetadata(redirector.URL)
	if _, err := m.Token(context.Background(), time.Now()); !errors.Is(err, errGCPNoADC) {
		t.Fatalf("轉址要當失敗:%v", err)
	}
	if _, err := m.hc.Get(other.URL + "/direct"); err == nil || !strings.Contains(err.Error(), "host not allowed") {
		t.Fatalf("別的主機要被拒絕:%v", err)
	}
	if def := newGCPMetadata(""); def.base != "http://metadata.google.internal" {
		t.Fatal("預設主機寫死:", def.base)
	}
	if m.hc.Timeout <= 0 || m.hc.Timeout > 5*time.Second {
		t.Fatal("逾時要短", m.hc.Timeout)
	}
}

// 解出 JWT 並驗簽(用測試的公鑰)
func decodeJWT(t *testing.T, jwt string, pub *rsa.PublicKey) (hdr, claims map[string]any) {
	t.Helper()
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT 要三段:%q", jwt)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
		t.Fatalf("簽章驗不過:%v", err)
	}
	for i, dst := range []*map[string]any{&hdr, &claims} {
		b, _ := base64.RawURLEncoding.DecodeString(parts[i])
		if json.Unmarshal(b, dst) != nil {
			t.Fatal("JWT 內容不是 JSON")
		}
	}
	return hdr, claims
}

func TestGCPServiceAccountJWTExchange(t *testing.T) {
	e := newGCPEnv(t)
	never := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("金鑰檔裡的 token_uri 不能被連") }))
	defer never.Close()
	e.deps.Tokens = fakeTokens{"o2": gcpTestSAJSON(t, never.URL)}
	var form url.Values
	e.g.set("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		form = r.PostForm
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Errorf("%s %s", r.Method, r.Header.Get("Content-Type"))
		}
		e.g.reply(w, 200, `{"access_token":"`+saToken+`","expires_in":3600}`)
	})
	tk := newGCPTokens(e.deps)
	tok, adc, err := tk.Access(context.Background(), "o2")
	if err != nil || adc || tok != saToken {
		t.Fatalf("%q %v %v", tok, adc, err)
	}
	if form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		t.Fatal(form)
	}
	hdr, claims := decodeJWT(t, form.Get("assertion"), &gcpTestKey(t).PublicKey)
	now := e.clock.Now().Unix()
	if hdr["alg"] != "RS256" || hdr["typ"] != "JWT" || hdr["kid"] != "kid-1" ||
		claims["iss"] != saEmail || claims["scope"] != GCPReadOnlyScope || claims["aud"] != e.g.srv.URL+"/token" ||
		int64(claims["iat"].(float64)) != now || int64(claims["exp"].(float64)) != now+3600 {
		t.Fatalf("%v %v", hdr, claims)
	}
	tk.Access(context.Background(), "o2")
	if e.g.hit("/token") != 1 {
		t.Fatal("token 要快取")
	}
	e.clock.Advance(61 * time.Minute)
	tk.Access(context.Background(), "o2")
	if e.g.hit("/token") != 2 {
		t.Fatal("過期要重換")
	}
}

func TestGCPServiceAccountErrors(t *testing.T) {
	e := newGCPEnv(t)
	e.g.set("/token", func(w http.ResponseWriter, r *http.Request) {
		e.g.reply(w, 400, `{"error":"invalid_grant","error_description":"Invalid JWT Signature. PRIVATE KEY LEAK"}`)
	})
	_, _, err := newGCPTokens(e.deps).Access(context.Background(), "o2")
	se := asServiceError(err)
	if se == nil || se.Code != 502 || !strings.Contains(se.Msg, "invalid_grant") || strings.Contains(se.Msg, "LEAK") {
		t.Fatalf("只給錯誤代碼,不給上游說明:%v", err)
	}
	e.g.set("/token", func(w http.ResponseWriter, r *http.Request) { e.g.reply(w, 400, `{"error":"Bad<script>"}`) })
	if _, _, err := newGCPTokens(e.deps).Access(context.Background(), "o2"); !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("不合格的代碼用 unknown:%v", err)
	}
	e.deps.Tokens = fakeTokens{"o2": `{"type":"service_account","client_email":"a@b","private_key":"not pem"}`}
	if _, _, err := newGCPTokens(e.deps).Access(context.Background(), "o2"); !errors.Is(err, errGCPBadKey) {
		t.Fatal(err)
	}
}

func TestGCPVerifier(t *testing.T) {
	e := newGCPEnv(t)
	v := newGCPVerifier(e.deps)
	id, err := v.Verify(context.Background(), Cred{Kind: CredGCP, Secret: gcpTestSAJSON(t, "")}, "")
	if err != nil || id.Account != saEmail || len(id.Scopes) != 1 || id.Scopes[0] != GCPReadOnlyScope {
		t.Fatalf("%+v %v", id, err)
	}
	// 拒絕:400,訊息固定、不帶上游內容與金鑰
	e.g.set("/token", func(w http.ResponseWriter, r *http.Request) {
		e.g.reply(w, 400, `{"error":"invalid_grant","error_description":"key was deleted"}`)
	})
	secret := gcpTestSAJSON(t, "")
	_, err = v.Verify(context.Background(), Cred{Kind: CredGCP, Secret: secret}, "")
	se := asServiceError(err)
	if se == nil || se.Code != 400 || !strings.Contains(se.Msg, "invalid_grant") || strings.Contains(se.Msg, "deleted") || strings.Contains(se.Msg, "PRIVATE") {
		t.Fatalf("%v", err)
	}
	// 讀不出私鑰:輸入有問題 400
	_, err = v.Verify(context.Background(), Cred{Secret: `{"client_email":"a@b","private_key":"zzz"}`}, "")
	if se := asServiceError(err); se == nil || se.Code != 400 {
		t.Fatal(err)
	}
	// 上游壞掉:502,不是憑證的錯
	e.g.set("/token", func(w http.ResponseWriter, r *http.Request) { e.g.reply(w, 503, `down`) })
	if _, err = v.Verify(context.Background(), Cred{Secret: secret}, ""); asServiceError(err) == nil || asServiceError(err).Code != 502 {
		t.Fatal(err)
	}
	// 連不上:PublicError(固定句子)
	dead := e.deps
	dead.Endpoints.Token = "http://127.0.0.1:1/token"
	if _, err = newGCPVerifier(dead).Verify(context.Background(), Cred{Secret: secret}, ""); err == nil || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("連不上的錯誤不帶網址:%v", err)
	}
}

// 介面接得上 P1 的 Verifier
func TestGCPVerifierIsVerifier(t *testing.T) {
	var _ Verifier = gcpVerifier{}
	vs := DefaultVerifiers(nil)
	vs[CredGCP] = newGCPVerifier(gcpDeps{})
}
