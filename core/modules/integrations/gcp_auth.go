package integrations

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"omixor-core/egress"
	"omixor-core/orgcreds"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"omixor-core/service"
)

// GCP 的 access token 怎麼來(兩種,都只讀範圍 cloud-platform.read-only):
//
//	ADC:伺服器在 Cloud Run 上,向 metadata 伺服器要執行身分的 token(整台伺服器共用同一個身分,所以專案要過伺服器的允許清單)
//	組織自己的服務帳戶金鑰(P1 加密存放,kind = gcp):用 RS256 簽 JWT,拿去 token 端點換 token
//
// token 只存在記憶體(快取到快過期),不寫 log、不進回應、不進錯誤訊息。

const (
	// GCPReadOnlyScope 唯讀範圍(Cloud Run、Logging、Monitoring 都夠用)
	GCPReadOnlyScope = "https://www.googleapis.com/auth/cloud-platform.read-only"

	gcpMetadataPath   = "/computeMetadata/v1/instance/service-accounts/default/token"
	gcpTokenSkew      = time.Minute // 快過期前就換新的
	gcpMetadataLimit  = 64 << 10
	gcpMetadataTimout = 3 * time.Second
)

type gcpAccessToken struct {
	Value  string
	Expiry time.Time
}

func (t gcpAccessToken) fresh(now time.Time) bool {
	return t.Value != "" && now.Add(gcpTokenSkew).Before(t.Expiry)
}

// gcpTokenReply token 端點與 metadata 伺服器共同的回應格式
type gcpTokenReply struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
	Error       string `json:"error"`
}

func (r gcpTokenReply) token(now time.Time) (gcpAccessToken, bool) {
	if r.AccessToken == "" || r.ExpiresIn <= 0 {
		return gcpAccessToken{}, false
	}
	return gcpAccessToken{Value: r.AccessToken, Expiry: now.Add(time.Duration(r.ExpiresIn) * time.Second)}, true
}

// ---- metadata 伺服器(專用 client) ----

// gcpMetadata 只能連 metadata 主機的專用 client。
// core 的對外 client 擋掉內網與 metadata(SSRF 防護),這裡必須能連,所以另外做一個「只能連這一個主機」的:
// 主機寫死(base 只有測試能換)、路徑寫死、不跟轉址、不看 proxy 環境變數、逾時很短、回應有大小上限。
type gcpMetadata struct {
	base string
	hc   *http.Client
}

func newGCPMetadata(base string) *gcpMetadata {
	if base == "" {
		base = gcpMetadataBase
	}
	base = strings.TrimSuffix(base, "/")
	host := ""
	if u, err := url.Parse(base); err == nil {
		host = u.Host
	}
	tr := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: gcpMetadataTimout}).DialContext, DisableKeepAlives: true}
	return &gcpMetadata{base: base, hc: &http.Client{
		Transport:     hostLock{host: host, next: tr},
		Timeout:       gcpMetadataTimout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// hostLock 請求的主機不是指定的就拒絕(多一道保險:就算有人改了網址也連不到別處)
type hostLock struct {
	host string
	next http.RoundTripper
}

func (h hostLock) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != h.host {
		return nil, errors.New("metadata client: host not allowed")
	}
	return h.next.RoundTrip(r)
}

var errGCPNoADC = service.Fail(502, "Google Cloud runtime credentials are not available on this server; the operator must run it on Cloud Run, or an organization admin can set a service account key")

// Token 向 metadata 伺服器要執行身分的 token
func (m *gcpMetadata) Token(ctx context.Context, now time.Time) (gcpAccessToken, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.base+gcpMetadataPath, nil)
	if err != nil {
		return gcpAccessToken{}, errGCPNoADC
	}
	req.Header.Set("Metadata-Flavor", "Google")
	resp, err := m.hc.Do(req)
	if err != nil {
		return gcpAccessToken{}, errGCPNoADC
	}
	defer resp.Body.Close()
	var r gcpTokenReply
	body, _ := io.ReadAll(io.LimitReader(resp.Body, gcpMetadataLimit))
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &r) != nil {
		return gcpAccessToken{}, errGCPNoADC
	}
	t, ok := r.token(now)
	if !ok {
		return gcpAccessToken{}, errGCPNoADC
	}
	return t, nil
}

// ---- 服務帳戶金鑰 → JWT → token ----

// gcpSAKey 服務帳戶金鑰裡用得到的部分(token_uri 刻意不讀:換 token 的網址由伺服器決定,不能被金鑰檔指到別處)
type gcpSAKey struct {
	email string
	kid   string
	key   *rsa.PrivateKey
}

var errGCPBadKey = service.Fail(502, "the organization's stored service account key is not usable; set the credential again")

func parseGCPSAKey(secret string) (gcpSAKey, error) {
	var f struct {
		ClientEmail  string `json:"client_email"`
		PrivateKey   string `json:"private_key"`
		PrivateKeyID string `json:"private_key_id"`
	}
	if json.Unmarshal([]byte(secret), &f) != nil || f.ClientEmail == "" {
		return gcpSAKey{}, errGCPBadKey
	}
	block, _ := pem.Decode([]byte(f.PrivateKey))
	if block == nil {
		return gcpSAKey{}, errGCPBadKey
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		k, err = x509.ParsePKCS1PrivateKey(block.Bytes)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if err != nil || !ok {
		return gcpSAKey{}, errGCPBadKey
	}
	return gcpSAKey{email: f.ClientEmail, kid: f.PrivateKeyID, key: rk}, nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// signJWT RS256 的 JWT(OAuth 2.0 jwt-bearer 的 assertion)
func (k gcpSAKey) signJWT(aud string, now time.Time) (string, error) {
	hdr := map[string]string{"alg": "RS256", "typ": "JWT"}
	if k.kid != "" {
		hdr["kid"] = k.kid
	}
	claims := map[string]any{"iss": k.email, "scope": GCPReadOnlyScope, "aud": aud, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()}
	h, _ := json.Marshal(hdr)
	c, _ := json.Marshal(claims)
	signing := b64(h) + "." + b64(c)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, k.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", errGCPBadKey
	}
	return signing + "." + b64(sig), nil
}

// gcpKeyRejected token 端點拒絕了金鑰(被刪除、停用、簽章不對…)。Code 是 Google 的錯誤代碼(已限制成小寫英文與底線)
type gcpKeyRejected struct{ Code string }

func (e *gcpKeyRejected) Error() string { return "google rejected the service account key: " + e.Code }

var reErrCode = regexp.MustCompile(`^[a-z_]{1,40}$`)

func rejectCode(body []byte) string {
	var r gcpTokenReply
	if json.Unmarshal(body, &r) == nil && reErrCode.MatchString(r.Error) {
		return r.Error
	}
	return "unknown"
}

// ---- 取 token(含快取) ----

// gcpTokens 取某組織讀 GCP 用的 access token
type gcpTokens struct {
	deps   gcpDeps
	meta   *gcpMetadata
	mu     sync.Mutex
	cache  map[string]gcpAccessToken
	flight singleflight.Group
}

func newGCPTokens(d gcpDeps) *gcpTokens {
	return &gcpTokens{deps: d, meta: newGCPMetadata(d.MetadataBase), cache: map[string]gcpAccessToken{}}
}

// resolve 這個組織用哪種憑證:有存金鑰用金鑰;沒有(或伺服器沒設加密金鑰、根本不能存)用 ADC
func (t *gcpTokens) resolve(ctx context.Context, org string) (c Cred, adc bool, err error) {
	if t.deps.Tokens == nil {
		return Cred{}, true, nil
	}
	c, err = t.deps.Tokens.Token(ctx, org, CredGCP)
	if errors.Is(err, ErrNoCredential) || errors.Is(err, orgcreds.ErrNoKey) {
		return Cred{}, true, nil
	}
	return c, false, err
}

// Access 回傳 token 與是不是用 ADC(ADC 才要過專案允許清單)
func (t *gcpTokens) Access(ctx context.Context, org string) (string, bool, error) {
	c, adc, err := t.resolve(ctx, org)
	if err != nil {
		return "", false, err
	}
	tok, err := t.accessFor(ctx, c, adc)
	return tok, adc, err
}

// accessFor 用已決定的憑證種類取 token(快取到快過期;同時多個請求只換一次)
func (t *gcpTokens) accessFor(ctx context.Context, c Cred, adc bool) (string, error) {
	if !adc && c.Method == orgcreds.MethodOAuth { // 瀏覽器授權:憑證來源給的就是 access token(換新在那裡)
		return c.Secret, nil
	}
	key := "adc"
	if !adc {
		key = "sa:" + egress.Fingerprint(c.Secret)
	}
	if tok, ok := t.cached(key); ok {
		return tok.Value, nil
	}
	v, err, _ := t.flight.Do(key, func() (any, error) {
		tok, err := t.fetch(ctx, c, adc)
		if err == nil {
			t.store(key, tok)
		}
		return tok, err
	})
	if err != nil {
		return "", err
	}
	return v.(gcpAccessToken).Value, nil
}

func (t *gcpTokens) cached(key string) (gcpAccessToken, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tok, ok := t.cache[key]
	return tok, ok && tok.fresh(t.deps.now())
}

func (t *gcpTokens) store(key string, tok gcpAccessToken) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.deps.now()
	for k, v := range t.cache { // 順便清掉過期的(金鑰換過的舊項目)
		if !v.fresh(now) {
			delete(t.cache, k)
		}
	}
	t.cache[key] = tok
}

func (t *gcpTokens) fetch(ctx context.Context, c Cred, adc bool) (gcpAccessToken, error) {
	if adc {
		return t.meta.Token(ctx, t.deps.now())
	}
	tok, err := t.exchangeSA(ctx, c.Secret)
	var rej *gcpKeyRejected
	if errors.As(err, &rej) { // 對外只給代碼,不給上游內容
		return gcpAccessToken{}, service.Fail(502, "Google rejected the organization's service account key (%s); set the credential again", rej.Code)
	}
	return tok, err
}

// exchangeSA 用服務帳戶金鑰向 token 端點換 token(不快取;驗證憑證也用它)
func (t *gcpTokens) exchangeSA(ctx context.Context, secret string) (gcpAccessToken, error) {
	key, err := parseGCPSAKey(secret)
	if err != nil {
		return gcpAccessToken{}, err
	}
	tokenURL := t.deps.endpoints().Token
	now := t.deps.now()
	assertion, err := key.signJWT(tokenURL, now)
	if err != nil {
		return gcpAccessToken{}, err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return gcpAccessToken{}, service.Fail(502, "invalid token endpoint")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r, err := egress.Fetch(t.deps.Doer, req)
	if err != nil {
		return gcpAccessToken{}, err
	}
	if r.Status == http.StatusBadRequest || r.Status == http.StatusUnauthorized {
		return gcpAccessToken{}, &gcpKeyRejected{Code: rejectCode(r.Body)}
	}
	var reply gcpTokenReply
	tok, ok := gcpAccessToken{}, false
	if r.OK() && json.Unmarshal(r.Body, &reply) == nil {
		tok, ok = reply.token(now)
	}
	if !ok {
		return gcpAccessToken{}, service.Fail(502, "Google token endpoint returned an unexpected response (HTTP %d)", r.Status)
	}
	return tok, nil
}

// ---- 存憑證前的驗證(接 P1 的 Verifier) ----

// gcpVerifier 驗證服務帳戶金鑰:能換到 token 就是有效(金鑰被刪除、停用、簽章不對都會被 token 端點拒絕)
type gcpVerifier struct{ tokens *gcpTokens }

var _ Verifier = gcpVerifier{}

// newGCPVerifier 驗證用的相依只需要 Doer、Endpoints.Token、Now
func newGCPVerifier(d gcpDeps) gcpVerifier { return gcpVerifier{tokens: newGCPTokens(d)} }

func (v gcpVerifier) Verify(ctx context.Context, c Cred, _ string) (Identity, error) {
	if _, err := v.tokens.exchangeSA(ctx, c.Secret); err != nil {
		if errors.Is(err, errGCPBadKey) { // 剛送來的金鑰:讀不出私鑰是輸入的問題
			return Identity{}, Rejected("Google", "the private key cannot be parsed")
		}
		var rej *gcpKeyRejected
		if errors.As(err, &rej) {
			return Identity{}, Rejected("Google", fmt.Sprintf("token endpoint answered %s", rej.Code))
		}
		return Identity{}, err
	}
	key, _ := parseGCPSAKey(c.Secret) // exchangeSA 成功代表一定解得開
	return Identity{Account: key.email, Scopes: []string{GCPReadOnlyScope}}, nil
}
