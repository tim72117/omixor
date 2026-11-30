// Package egress 外掛與整合共用的對外 HTTP 層(GitHub / GitLab / GCP / Jira 等都走這裡),不依賴任何模組。
//
// 保證:
//   - 預設只允許 https(Options.AllowHTTP 才放行 http),https 不能被轉址降成 http;
//   - SSRF 防護在連線當下檢查實際 IP(迴圈、私有、link-local、CGNAT、雲端 metadata 位址),
//     連 metadata 主機名稱(metadata.google.internal 等)也擋;不是先解析再連,避免 DNS rebinding;
//   - 轉址只准到同一主機或 Options.RedirectHosts,換主機一律拿掉憑證類標頭,最多 5 次;
//   - 回應 body 有大小上限(預設 16 MiB,Options.MaxBody),整個請求有時限(預設 30 秒,Options.Timeout);
//   - 錯誤不夾帶機密與網址 query(PublicError / StatusError 只給固定句子),可用 errors.Is 辨認種類;
//   - 另附 ETag 快取、速率限制標頭解析(RateLimit)。
//
// 設定選項(Options):Timeout、MaxBody、AllowHTTP、AllowedHosts(可解析到內網的主機,
// 由呼叫端從 OMIXOR_INTEGRATION_ALLOWED_HOSTS 帶入)、RedirectHosts、CAFile(自訂 CA)、
// Transport 與 LookupHost(測試注入)。go test 中沒給 Transport 時一律拒絕連外;
// 需要在測試裡走真的 transport 用 NewRealClient。
package egress

import (
	"container/list"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"omixor-core/httperr"
	"omixor-core/redact"
)

// 預設值
const (
	defaultTimeout  = 30 * time.Second
	defaultMaxBody  = 16 << 20
	maxRedirects    = 5
	defaultETagKeep = 500
)

// 對外錯誤的種類(用 errors.Is 辨認);訊息原文不對外,見 PublicError
var (
	ErrBlockedAddress  = errors.New("blocked address")
	ErrRedirectBlocked = errors.New("redirect blocked")
	ErrTooLarge        = errors.New("response too large")
	ErrInsecureScheme  = errors.New("insecure scheme")
	ErrUpstreamTLS     = errors.New("upstream tls verification failed")
	ErrUpstreamTimeout = fmt.Errorf("upstream timeout: %w", context.DeadlineExceeded)
	ErrUpstream        = errors.New("upstream unreachable")
)

// Doer 能送出請求的東西(*http.Client 就是)
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

// Options 整合用 HTTP client 的設定;零值是安全的預設(只允許 https、不連內網、30 秒、16 MiB)
type Options struct {
	Timeout   time.Duration // 整個請求(含轉址、讀 body)的時限;0 = 30 秒
	MaxBody   int64         // 回應 body 上限(位元組);0 = 16 MiB
	AllowHTTP bool          // 允許 http://;預設只有 https
	// AllowedHosts 可以解析到內網位址的主機名稱(維運者設定,之後由 OMIXOR_INTEGRATION_ALLOWED_HOSTS 帶入);
	// 列在這裡的主機略過 SSRF 檢查,其他主機一律只能連公開位址
	AllowedHosts []string
	// RedirectHosts 除了「跟原請求同一個主機」之外,額外允許轉址過去的主機;換主機時一律拿掉憑證標頭
	RedirectHosts []string
	CAFile        string // 自訂 CA 憑證檔(PEM,加進系統憑證池);沒有「略過憑證驗證」的選項
	// Transport 測試或特殊情況注入;有設時不建立自己的 transport(SSRF 防護、CAFile 不生效,但 https 限制、大小上限、轉址守門仍有)
	Transport http.RoundTripper
	// LookupHost 注入名稱解析(測試用);nil = 系統解析
	LookupHost func(ctx context.Context, host string) ([]string, error)
}

// NewClient 建立整合用的 client。go test 中沒給 Transport 時一律拒絕連外。
func NewClient(o Options) (*http.Client, error) {
	rt := o.Transport
	if rt == nil {
		if testing.Testing() {
			rt = refuseTransport{}
		} else {
			return NewRealClient(o)
		}
	}
	return assembleClient(o, rt), nil
}

// NewRealClient 一律用真的 transport(含 SSRF 守門與 CA 設定),不理會 go test 的拒絕連外預設與 Options.Transport;
// 給需要在測試中實際走 TLS / 撥號守門的情境用(搭配 Options.LookupHost 指到本機測試伺服器)
func NewRealClient(o Options) (*http.Client, error) {
	rt, err := buildTransport(o, newGuard(o))
	if err != nil {
		return nil, err
	}
	return assembleClient(o, rt), nil
}

type refuseTransport struct{}

func (refuseTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("測試中不能連外:%s", r.URL.Host)
}

// assembleClient 把守門(https 限制、大小上限)包在 rt 外面,再接上時限與轉址規則
func assembleClient(o Options, rt http.RoundTripper) *http.Client {
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	maxBody := o.MaxBody
	if maxBody <= 0 {
		maxBody = defaultMaxBody
	}
	return &http.Client{
		Transport:     &guardTransport{next: rt, allowHTTP: o.AllowHTTP, maxBody: maxBody},
		Timeout:       timeout,
		CheckRedirect: redirectPolicy(o),
	}
}

// ---- 轉址 ----

// credentialHeaders 換主機時要拿掉的憑證類標頭(GitHub / GitLab / GCP 會用到的)
var credentialHeaders = []string{"Authorization", "Proxy-Authorization", "Cookie", "Private-Token", "X-Api-Key", "X-Goog-Api-Key"}

// redirectPolicy 只准轉到同一個主機或 RedirectHosts;換主機一律拿掉憑證;https 不能降成 http
func redirectPolicy(o Options) func(*http.Request, []*http.Request) error {
	extra := hostSet(o.RedirectHosts)
	return func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return fmt.Errorf("%w: too many redirects", ErrRedirectBlocked)
		}
		first := via[0].URL
		if req.URL.Scheme == "http" && !o.AllowHTTP {
			return fmt.Errorf("%w: downgrade to http", ErrRedirectBlocked)
		}
		if SameHost(first, req.URL) {
			return nil
		}
		if !extra[normHost(req.URL.Hostname())] {
			return fmt.Errorf("%w: other host", ErrRedirectBlocked)
		}
		for _, h := range credentialHeaders {
			req.Header.Del(h)
		}
		return nil
	}
}

// SameHost 主機(不分大小寫、去尾點)與埠都相同
func SameHost(a, b *url.URL) bool {
	return normHost(a.Hostname()) == normHost(b.Hostname()) && a.Port() == b.Port()
}

func normHost(h string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".") }

func hostSet(hosts []string) map[string]bool {
	m := make(map[string]bool, len(hosts))
	for _, h := range hosts {
		if h = normHost(h); h != "" {
			m[h] = true
		}
	}
	return m
}

// ---- https 限制與大小上限 ----

type guardTransport struct {
	next      http.RoundTripper
	allowHTTP bool
	maxBody   int64
}

func (g *guardTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" && !(g.allowHTTP && r.URL.Scheme == "http") {
		return nil, fmt.Errorf("%w: %s", ErrInsecureScheme, r.URL.Scheme)
	}
	resp, err := g.next.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	if resp.ContentLength > g.maxBody {
		resp.Body.Close()
		return nil, ErrTooLarge
	}
	resp.Body = &cappedBody{rc: resp.Body, left: g.maxBody}
	return resp, nil
}

// cappedBody 讀超過上限時回 ErrTooLarge(不論有沒有 Content-Length)
type cappedBody struct {
	rc   io.ReadCloser
	left int64
	err  error
}

func (b *cappedBody) Read(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	if int64(len(p)) > b.left+1 {
		p = p[:b.left+1]
	}
	n, err := b.rc.Read(p)
	b.left -= int64(n)
	if b.left < 0 {
		b.err = ErrTooLarge
		return n + int(b.left), b.err
	}
	return n, err
}

func (b *cappedBody) Close() error { return b.rc.Close() }

// ---- SSRF 防護 ----

// 標準庫沒涵蓋的保留區段
var blockedPrefixes = mustPrefixes(
	"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4", "64:ff9b::/96",
)

func mustPrefixes(s ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(s))
	for i, p := range s {
		out[i] = netip.MustParsePrefix(p)
	}
	return out
}

// 一定擋的主機名稱(雲端中繼資料服務)
var blockedNames = map[string]bool{"metadata.google.internal": true, "metadata": true}

// checkIP 實際連線的 IP 不是公開位址就回 ErrBlockedAddress
func checkIP(ip netip.Addr) error {
	ip = ip.Unmap() // ::ffff:10.0.0.1 當 10.0.0.1 看
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || !ip.IsValid() {
		return fmt.Errorf("%w: %s", ErrBlockedAddress, ip)
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return fmt.Errorf("%w: %s", ErrBlockedAddress, ip)
		}
	}
	return nil
}

// controlFunc net.Dialer.Control:在 connect 之前檢查「真正要連的」ip:port;DNS 重新綁定(解析一次公開、連線時變內網)也擋得住
func controlFunc(network, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBlockedAddress, err)
	}
	return checkIP(ap.Addr())
}

type controlType = func(network, address string, c syscall.RawConn) error

// guard 帶名稱解析與撥號;dial 可由測試換掉
type guard struct {
	allowed map[string]bool
	lookup  func(ctx context.Context, host string) ([]string, error)
	dial    func(ctx context.Context, network, addr string, ctl controlType) (net.Conn, error)
}

func newGuard(o Options) *guard {
	g := &guard{allowed: hostSet(o.AllowedHosts), lookup: o.LookupHost, dial: netDial}
	if g.lookup == nil {
		g.lookup = net.DefaultResolver.LookupHost
	}
	return g
}

func netDial(ctx context.Context, network, addr string, ctl controlType) (net.Conn, error) {
	d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: ctl}
	return d.DialContext(ctx, network, addr)
}

// DialContext 解析主機名稱後逐一撥號;非 AllowedHosts 的主機每個位址都過 controlFunc
func (g *guard) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	host = normHost(host)
	allowed := g.allowed[host]
	if blockedNames[host] && !allowed {
		return nil, fmt.Errorf("%w: %s", ErrBlockedAddress, host)
	}
	ips, err := g.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	var ctl controlType = controlFunc
	if allowed {
		ctl = nil
	}
	var first error
	for _, ip := range ips {
		c, err := g.dial(ctx, network, net.JoinHostPort(ip, port), ctl)
		if err == nil {
			return c, nil
		}
		if first == nil {
			first = err
		}
	}
	if first == nil {
		first = fmt.Errorf("no address for %s", host)
	}
	return nil, first
}

// buildTransport 不走環境的 proxy(proxy 會讓 SSRF 檢查失效)
func buildTransport(o Options, g *guard) (*http.Transport, error) {
	tc := &tls.Config{MinVersion: tls.VersionTLS12}
	if o.CAFile != "" {
		pool, err := LoadCAPool(o.CAFile)
		if err != nil {
			return nil, err
		}
		tc.RootCAs = pool
	}
	return &http.Transport{
		DialContext:           g.DialContext,
		TLSClientConfig:       tc,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		MaxIdleConns:          20,
		IdleConnTimeout:       60 * time.Second,
	}, nil
}

// LoadCAPool 系統憑證池加上 path 裡的 PEM 憑證;檔案讀不到或沒有有效憑證就失敗
func LoadCAPool(path string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, httperr.Human(err, "cannot read the CA certificate file")
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, httperr.Human(errors.New("no certificate in CA file"), "the CA certificate file has no valid PEM certificate")
	}
	return pool, nil
}

// ---- 請求與錯誤 ----

// Response 讀完 body 的回應
type Response struct {
	Status int
	Header http.Header
	Body   []byte
	Cached bool // 304,內容取自 ETag 快取
}

// OK 狀態碼 2xx
func (r *Response) OK() bool { return r.Status >= 200 && r.Status < 300 }

// Fetch 送出請求、讀完 body。失敗回 PublicError(不含標頭、token、query);非 2xx 不算失敗(由呼叫端看 Status、用 StatusError)
func Fetch(d Doer, req *http.Request) (*Response, error) {
	resp, err := d.Do(req)
	if err != nil {
		return nil, PublicError(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, PublicError(err)
	}
	return &Response{Status: resp.StatusCode, Header: resp.Header, Body: body}, nil
}

// safeCause 給 log 的內部原文:已去掉 query、userinfo 與機密;Unwrap 只回錯誤種類(固定的哨兵錯誤,不回原錯誤,免得原文經 errors.Unwrap 外流)
type safeCause struct {
	kind error
	text string
}

func (s *safeCause) Error() string { return s.text }
func (s *safeCause) Unwrap() error { return s.kind }

// PublicError 把 client 的錯誤換成對外安全的錯誤:訊息是固定句子(英文,給 LLM 與人看),
// 內部原文經 scrub 後只留在 cause(進 log)。用 errors.Is 對 ErrBlockedAddress 等辨認種類。
func PublicError(err error) error {
	if err == nil {
		return nil
	}
	kind, msg := classifyUpstream(err)
	return httperr.Human(&safeCause{kind: kind, text: scrub(err)}, msg)
}

func classifyUpstream(err error) (kind error, msg string) {
	var (
		unknownCA x509.UnknownAuthorityError
		hostErr   x509.HostnameError
		invalid   x509.CertificateInvalidError
		verifyErr *tls.CertificateVerificationError
		ne        net.Error
	)
	switch {
	case errors.Is(err, ErrBlockedAddress):
		return ErrBlockedAddress, "the host resolves to a non-public address and is blocked; ask the server operator to allow it"
	case errors.Is(err, ErrRedirectBlocked):
		return ErrRedirectBlocked, "the upstream service redirected to a host that is not allowed"
	case errors.Is(err, ErrTooLarge):
		return ErrTooLarge, "the upstream response is too large"
	case errors.Is(err, ErrInsecureScheme):
		return ErrInsecureScheme, "only https upstream URLs are allowed"
	case errors.As(err, &unknownCA), errors.As(err, &hostErr), errors.As(err, &invalid), errors.As(err, &verifyErr):
		return ErrUpstreamTLS, "the upstream TLS certificate could not be verified"
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()):
		return ErrUpstreamTimeout, "the upstream service timed out"
	}
	return ErrUpstream, "could not reach the upstream service"
}

// StatusError 上游回非 2xx 時對外的錯誤(固定句子,不帶上游回應內容);service 是「GitHub」之類的名稱
func StatusError(service string, status int) error {
	base := fmt.Errorf("%s returned HTTP %d", service, status)
	switch {
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return httperr.Human(base, service+" rejected the credential or the permission is missing")
	case status == http.StatusNotFound:
		return httperr.Human(base, service+" resource not found (check the name and the credential's access)")
	case status == http.StatusTooManyRequests:
		return httperr.Human(base, service+" rate limit reached; retry later")
	}
	return httperr.Human(base, service+" returned an error; retry later")
}

var (
	reQuery    = regexp.MustCompile(`(https?://[^\s?#"'<>]*)[?#][^\s"'<>]*`)
	reUserinfo = regexp.MustCompile(`(https?://)[^\s/@"'<>]+@`)
)

// scrub 錯誤文字去掉 URL 的 query / fragment / userinfo,再遮機密
func scrub(err error) string {
	s := err.Error()
	var ue *url.Error
	if errors.As(err, &ue) {
		s = ue.Op + " " + ue.URL + ": " + ue.Err.Error()
	}
	s = reUserinfo.ReplaceAllString(s, "${1}")
	s = reQuery.ReplaceAllString(s, "${1}")
	return redact.Secrets(s)
}

// ---- ETag 快取 ----

// ETagCache 條件請求快取:有大小上限(滿了丟最舊的)、可並行使用。
// key 由呼叫端決定,應含憑證指紋(Fingerprint),換憑證就不會拿到舊憑證看過的內容。
type ETagCache struct {
	mu  sync.Mutex
	max int
	ll  *list.List // 最舊的在前
	m   map[string]*list.Element
}

type etagEntry struct {
	key, etag string
	body      []byte
}

// NewETagCache max <= 0 用 500
func NewETagCache(max int) *ETagCache {
	if max <= 0 {
		max = defaultETagKeep
	}
	return &ETagCache{max: max, ll: list.New(), m: map[string]*list.Element{}}
}

// Fingerprint 憑證的短指紋(sha256 前 12 個十六進位字),放進快取 key;不可逆,不會洩漏憑證
func Fingerprint(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])[:12]
}

func (c *ETagCache) get(key string) (etagEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[key]; ok {
		return *e.Value.(*etagEntry), true
	}
	return etagEntry{}, false
}

func (c *ETagCache) put(key, etag string, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[key]; ok {
		c.ll.Remove(e)
		delete(c.m, key)
	}
	for c.ll.Len() >= c.max {
		old := c.ll.Front()
		c.ll.Remove(old)
		delete(c.m, old.Value.(*etagEntry).key)
	}
	c.m[key] = c.ll.PushBack(&etagEntry{key: key, etag: etag, body: body})
}

func (c *ETagCache) drop(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[key]; ok {
		c.ll.Remove(e)
		delete(c.m, key)
	}
}

// Len 目前筆數
func (c *ETagCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

// Do 送出請求(有快取就帶 If-None-Match):304 回快取的內容(Status 200、Cached = true);
// 200 帶 ETag 就存起來,200 沒 ETag 就清掉舊的;其他狀態碼照回、不動快取。
func (c *ETagCache) Do(d Doer, req *http.Request, key string) (*Response, error) {
	cached, hit := c.get(key)
	if hit {
		req.Header.Set("If-None-Match", cached.etag)
	}
	r, err := Fetch(d, req)
	if err != nil {
		return nil, err
	}
	switch {
	case r.Status == http.StatusNotModified && hit:
		r.Status, r.Body, r.Cached = http.StatusOK, cached.body, true
	case r.Status == http.StatusOK:
		if etag := r.Header.Get("ETag"); etag != "" {
			c.put(key, etag, r.Body)
		} else {
			c.drop(key)
		}
	}
	return r, nil
}

// ---- 速率限制 ----

// RateLimit 上游速率限制狀態;Remaining < 0 表示標頭沒給
type RateLimit struct {
	Remaining  int
	Reset      time.Time     // 額度重置時間;零值 = 沒給
	RetryAfter time.Duration // Retry-After;0 = 沒給
	Limited    bool          // 被限流(429,或 403 且額度為 0 / 有 Retry-After:GitHub 用 403 表示限流)
}

// ParseRateLimit 讀 GitHub(X-RateLimit-*)與 GitLab(RateLimit-*、Retry-After)的標頭;now 用來解析 HTTP 日期格式的 Retry-After
func ParseRateLimit(status int, h http.Header, now time.Time) RateLimit {
	rl := RateLimit{Remaining: -1}
	if n, ok := HeaderInt(h, "X-RateLimit-Remaining", "RateLimit-Remaining"); ok {
		rl.Remaining = n
	}
	if n, ok := HeaderInt(h, "X-RateLimit-Reset", "RateLimit-Reset"); ok {
		rl.Reset = time.Unix(int64(n), 0)
	}
	rl.RetryAfter = parseRetryAfter(h.Get("Retry-After"), now)
	rl.Limited = status == http.StatusTooManyRequests ||
		(status == http.StatusForbidden && (rl.Remaining == 0 || rl.RetryAfter > 0))
	return rl
}

// Wait 被限流時該等多久(Retry-After 優先,其次到重置時間);沒被限流或不知道是 0
func (r RateLimit) Wait(now time.Time) time.Duration {
	if !r.Limited {
		return 0
	}
	if r.RetryAfter > 0 {
		return r.RetryAfter
	}
	if d := r.Reset.Sub(now); !r.Reset.IsZero() && d > 0 {
		return d
	}
	return 0
}

// HeaderInt 依序找第一個能解析成整數的標頭
func HeaderInt(h http.Header, names ...string) (int, bool) {
	for _, n := range names {
		if v := strings.TrimSpace(h.Get(n)); v != "" {
			if i, err := strconv.Atoi(v); err == nil {
				return i, true
			}
		}
	}
	return 0, false
}

func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if s, err := strconv.Atoi(v); err == nil {
		return time.Duration(max(s, 0)) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(now), 0)
	}
	return 0
}
