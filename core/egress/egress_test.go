package egress

import (
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"omixor-core/httperr"
)

func TestCheckIPBlocksNonPublic(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "100.127.255.255",
		"0.0.0.0", "0.1.2.3", "224.0.0.1", "240.0.0.1", "198.18.0.1",
		"::1", "::", "fc00::1", "fd12:3456::1", "fe80::1", "ff02::1",
		"::ffff:10.0.0.1", "::ffff:127.0.0.1", "::ffff:169.254.169.254", "64:ff9b::a00:1",
	}
	for _, s := range blocked {
		if err := checkIP(netip.MustParseAddr(s)); !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("%s 應該被擋,得到 %v", s, err)
		}
	}
	for _, s := range []string{"8.8.8.8", "140.82.112.3", "192.0.2.1", "2606:4700::1111", "100.63.255.255"} {
		if err := checkIP(netip.MustParseAddr(s)); err != nil {
			t.Errorf("%s 是公開位址,卻被擋:%v", s, err)
		}
	}
}

func TestControlFuncChecksActualAddress(t *testing.T) {
	if err := controlFunc("tcp4", "10.0.0.1:443", nil); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("got %v", err)
	}
	if err := controlFunc("tcp6", "[::1]:443", nil); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("got %v", err)
	}
	if err := controlFunc("tcp4", "not-an-addr", nil); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("unparsable must be blocked, got %v", err)
	}
	if err := controlFunc("tcp4", "8.8.8.8:443", nil); err != nil {
		t.Fatalf("got %v", err)
	}
}

// fakeGuard 名稱解析用 table(可逐次變);撥號只過 Control,不真的連線
func fakeGuard(o Options, lookup func(host string, call int) []string) (*guard, *[]string) {
	g := newGuard(o)
	var mu sync.Mutex
	calls := map[string]int{}
	dialed := &[]string{}
	g.lookup = func(_ context.Context, host string) ([]string, error) {
		mu.Lock()
		defer mu.Unlock()
		calls[host]++
		return lookup(host, calls[host]), nil
	}
	g.dial = func(_ context.Context, network, addr string, ctl controlType) (net.Conn, error) {
		if ctl != nil {
			if err := ctl(network, addr, nil); err != nil {
				return nil, err
			}
		}
		mu.Lock()
		*dialed = append(*dialed, addr)
		mu.Unlock()
		c, _ := net.Pipe()
		return c, nil
	}
	return g, dialed
}

func TestGuardBlocksHostnameResolvingToPrivate(t *testing.T) {
	g, dialed := fakeGuard(Options{}, func(string, int) []string { return []string{"10.0.0.7"} })
	_, err := g.DialContext(context.Background(), "tcp", "internal.example.com:443")
	if !errors.Is(err, ErrBlockedAddress) || len(*dialed) != 0 {
		t.Fatalf("err=%v dialed=%v", err, *dialed)
	}
}

func TestGuardRebindingFirstPublicThenPrivate(t *testing.T) {
	g, dialed := fakeGuard(Options{}, func(_ string, call int) []string {
		if call == 1 {
			return []string{"140.82.112.3"}
		}
		return []string{"169.254.169.254"}
	})
	c, err := g.DialContext(context.Background(), "tcp", "rebind.example.com:443")
	if err != nil {
		t.Fatalf("first lookup is public: %v", err)
	}
	c.Close()
	// 第二次解析成內網:連線當下檢查實際 IP,擋下
	if _, err := g.DialContext(context.Background(), "tcp", "rebind.example.com:443"); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("rebinding must be blocked, got %v", err)
	}
	if len(*dialed) != 1 {
		t.Fatalf("dialed %v", *dialed)
	}
}

func TestGuardSkipsPrivateAddressesButTriesPublic(t *testing.T) {
	g, dialed := fakeGuard(Options{}, func(string, int) []string { return []string{"10.0.0.1", "8.8.8.8"} })
	c, err := g.DialContext(context.Background(), "tcp", "mixed.example.com:443")
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if len(*dialed) != 1 || (*dialed)[0] != "8.8.8.8:443" {
		t.Fatalf("dialed %v", *dialed)
	}
}

func TestGuardBlocksMetadataName(t *testing.T) {
	g, _ := fakeGuard(Options{}, func(string, int) []string { return []string{"8.8.8.8"} })
	_, err := g.DialContext(context.Background(), "tcp", "Metadata.Google.Internal.:80")
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("got %v", err)
	}
}

func TestGuardAllowListPermitsPrivateHost(t *testing.T) {
	g, dialed := fakeGuard(Options{AllowedHosts: []string{"GitLab.Corp.Local"}},
		func(string, int) []string { return []string{"10.0.0.9"} })
	c, err := g.DialContext(context.Background(), "tcp", "gitlab.corp.local:443")
	if err != nil {
		t.Fatalf("allow-listed host: %v", err)
	}
	c.Close()
	if len(*dialed) != 1 {
		t.Fatalf("dialed %v", *dialed)
	}
	// 沒列在名單的還是擋
	if _, err := g.DialContext(context.Background(), "tcp", "other.corp.local:443"); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("got %v", err)
	}
}

// 真的 net.Dialer + Control:連本機被擋(不會真的 connect),列入名單才連得上
func TestRealTransportBlocksLoopbackUnlessAllowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") }))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	hostname, _, _ := net.SplitHostPort(host)

	blocked := Options{AllowHTTP: true}
	rt, err := buildTransport(blocked, newGuard(blocked))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Fetch(assembleClient(blocked, rt), mustReq(t, srv.URL))
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("loopback must be blocked, got %v", err)
	}

	allowed := Options{AllowHTTP: true, AllowedHosts: []string{hostname}}
	rt, _ = buildTransport(allowed, newGuard(allowed))
	r, err := Fetch(assembleClient(allowed, rt), mustReq(t, srv.URL))
	if err != nil || string(r.Body) != "ok" {
		t.Fatalf("allowed: %v %v", r, err)
	}
}

func mustReq(t *testing.T, u string) *http.Request {
	t.Helper()
	r, err := http.NewRequest("GET", u, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func plainClient(t *testing.T, o Options) *http.Client {
	t.Helper()
	o.AllowHTTP = true
	o.Transport = &http.Transport{}
	c, err := NewClient(o)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestHTTPSOnlyByDefault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	c, _ := NewClient(Options{Transport: &http.Transport{}})
	_, err := Fetch(c, mustReq(t, srv.URL))
	if !errors.Is(err, ErrInsecureScheme) {
		t.Fatalf("got %v", err)
	}
}

func TestDefaultClientRefusesNetworkInTests(t *testing.T) {
	c, err := NewClient(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Fetch(c, mustReq(t, "https://api.github.com/")); err == nil {
		t.Fatal("測試中預設應拒絕連外")
	}
}

func TestRedirectToOtherHostDropsCredentials(t *testing.T) {
	var gotAuth, gotKey string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotKey = r.Header.Get("Authorization"), r.Header.Get("Private-Token")
		fmt.Fprint(w, "dl")
	}))
	defer target.Close()
	// 兩個 httptest 都在 127.0.0.1,用 localhost 與 127.0.0.1 區分成「不同主機」
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:"+portOf(target.URL)+"/file", http.StatusFound)
	}))
	defer origin.Close()
	originURL := "http://localhost:" + portOf(origin.URL) + "/x"

	req := mustReq(t, originURL)
	req.Header.Set("Authorization", "Bearer tok")
	req.Header.Set("Private-Token", "tok")

	// 沒列入 RedirectHosts:擋
	if _, err := Fetch(plainClient(t, Options{}), req.Clone(context.Background())); !errors.Is(err, ErrRedirectBlocked) {
		t.Fatalf("got %v", err)
	}
	// 列入:放行,且憑證標頭被拿掉
	r, err := Fetch(plainClient(t, Options{RedirectHosts: []string{"127.0.0.1"}}), req)
	if err != nil || string(r.Body) != "dl" {
		t.Fatalf("%v %v", r, err)
	}
	if gotAuth != "" || gotKey != "" {
		t.Fatalf("憑證被帶到別的主機:%q %q", gotAuth, gotKey)
	}
}

func TestRedirectSameHostKeepsAuthorization(t *testing.T) {
	var gotAuth string
	mux := http.NewServeMux()
	mux.HandleFunc("/a", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/b", http.StatusFound) })
	mux.HandleFunc("/b", func(w http.ResponseWriter, r *http.Request) { gotAuth = r.Header.Get("Authorization") })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	req := mustReq(t, srv.URL+"/a")
	req.Header.Set("Authorization", "Bearer tok")
	if _, err := Fetch(plainClient(t, Options{}), req); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer tok" {
		t.Fatalf("同主機轉址應保留 Authorization,got %q", gotAuth)
	}
}

func TestRedirectToPrivateIPBlocked(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://10.0.0.5/secret", http.StatusFound)
	}))
	defer origin.Close()
	hostname, _, _ := net.SplitHostPort(strings.TrimPrefix(origin.URL, "http://"))

	// 就算 10.0.0.5 被列入 RedirectHosts,撥號層仍然擋(不在 AllowedHosts)
	o := Options{AllowHTTP: true, AllowedHosts: []string{hostname}, RedirectHosts: []string{"10.0.0.5"}}
	rt, _ := buildTransport(o, newGuard(o))
	_, err := Fetch(assembleClient(o, rt), mustReq(t, origin.URL))
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("got %v", err)
	}
}

func TestRedirectHTTPSDowngradeBlocked(t *testing.T) {
	o := Options{}
	err := redirectPolicy(o)(mustReq(t, "http://example.com/"), []*http.Request{mustReq(t, "https://example.com/")})
	if !errors.Is(err, ErrRedirectBlocked) {
		t.Fatalf("got %v", err)
	}
}

func TestResponseSizeCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/chunked" {
			w.(http.Flusher).Flush() // 不帶 Content-Length
		}
		fmt.Fprint(w, strings.Repeat("x", 2000))
	}))
	defer srv.Close()
	c := plainClient(t, Options{MaxBody: 1000})
	for _, p := range []string{"/known", "/chunked"} {
		if _, err := Fetch(c, mustReq(t, srv.URL+p)); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("%s: got %v", p, err)
		}
	}
	ok := plainClient(t, Options{MaxBody: 2000})
	r, err := Fetch(ok, mustReq(t, srv.URL+"/known"))
	if err != nil || len(r.Body) != 2000 {
		t.Fatalf("剛好等於上限應通過:%v %v", r, err)
	}
}

func TestETagCacheHitAndKeys(t *testing.T) {
	var hits, conds int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.Header.Get("If-None-Match") == `"v1"` {
			conds++
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		fmt.Fprint(w, "body-"+r.URL.Path)
	}))
	defer srv.Close()
	c := plainClient(t, Options{})
	cache := NewETagCache(10)

	get := func(path, key string) *Response {
		r, err := cache.Do(c, mustReq(t, srv.URL+path), key)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a1 := get("/a", "k-a")
	a2 := get("/a", "k-a")
	if a1.Cached || !a2.Cached || a2.Status != 200 || string(a2.Body) != "body-/a" {
		t.Fatalf("a1=%+v a2=%+v", a1, a2)
	}
	// 另一個 key 不會拿到 /a 的快取內容
	b := get("/b", "k-b")
	if b.Cached || string(b.Body) != "body-/b" {
		t.Fatalf("b=%+v", b)
	}
	// 換憑證(指紋不同)= 不同 key:不帶 If-None-Match
	before := conds
	if r := get("/a", "k-a|"+Fingerprint("token-2")); r.Cached || conds != before {
		t.Fatalf("不同憑證不應命中:%+v", r)
	}
	if Fingerprint("token-1") == Fingerprint("token-2") || strings.Contains(Fingerprint("token-1"), "token") {
		t.Fatal("fingerprint")
	}
}

func TestETagCacheBoundedAndConcurrent(t *testing.T) {
	c := NewETagCache(3)
	for i := 0; i < 10; i++ {
		c.put(fmt.Sprint("k", i), "e", nil)
	}
	if c.Len() != 3 {
		t.Fatalf("len=%d", c.Len())
	}
	if _, ok := c.get("k0"); ok {
		t.Fatal("最舊的應被丟掉")
	}
	if _, ok := c.get("k9"); !ok {
		t.Fatal("最新的應保留")
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			k := fmt.Sprint("c", i%5)
			c.put(k, "e", []byte("b"))
			c.get(k)
			c.drop(k)
		}(i)
	}
	wg.Wait()
}

func TestETagCacheDropsWhenETagGone(t *testing.T) {
	cache := NewETagCache(5)
	cache.put("k", `"old"`, []byte("old"))
	rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: http.NoBody, ContentLength: 0}, nil
	})
	c, _ := NewClient(Options{Transport: rt})
	if _, err := cache.Do(c, mustReq(t, "https://example.com/x"), "k"); err != nil {
		t.Fatal(err)
	}
	if cache.Len() != 0 {
		t.Fatal("200 沒有 ETag 應清掉舊快取")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestParseRateLimit(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	h := func(kv ...string) http.Header {
		out := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			out.Set(kv[i], kv[i+1])
		}
		return out
	}
	gh := ParseRateLimit(200, h("X-RateLimit-Remaining", "42", "X-RateLimit-Reset", "1700000600"), now)
	if gh.Remaining != 42 || !gh.Reset.Equal(time.Unix(1700000600, 0)) || gh.Limited {
		t.Fatalf("%+v", gh)
	}
	ghLimited := ParseRateLimit(403, h("X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "1700000600"), now)
	if !ghLimited.Limited || ghLimited.Wait(now) != 600*time.Second {
		t.Fatalf("%+v wait=%v", ghLimited, ghLimited.Wait(now))
	}
	if forbidden := ParseRateLimit(403, h("X-RateLimit-Remaining", "10"), now); forbidden.Limited {
		t.Fatal("一般 403(權限不足)不是限流")
	}
	gl := ParseRateLimit(429, h("RateLimit-Remaining", "0", "RateLimit-Reset", "1700000030", "Retry-After", "17"), now)
	if !gl.Limited || gl.RetryAfter != 17*time.Second || gl.Wait(now) != 17*time.Second {
		t.Fatalf("%+v", gl)
	}
	date := ParseRateLimit(429, h("Retry-After", now.Add(90*time.Second).UTC().Format(http.TimeFormat)), now)
	if date.RetryAfter != 90*time.Second {
		t.Fatalf("%+v", date)
	}
	none := ParseRateLimit(200, http.Header{}, now)
	if none.Remaining != -1 || !none.Reset.IsZero() || none.Limited || none.Wait(now) != 0 {
		t.Fatalf("%+v", none)
	}
	if bad := ParseRateLimit(200, h("X-RateLimit-Remaining", "abc", "Retry-After", "zzz"), now); bad.Remaining != -1 || bad.RetryAfter != 0 {
		t.Fatalf("%+v", bad)
	}
}

func TestPublicErrorNeverLeaksSecrets(t *testing.T) {
	const tokQuery = "SUPERSECRETQUERY123"
	const tokHeader = "headerSecretXYZ789"
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		// 刻意把標頭與完整網址都夾在底層錯誤裡,驗證對外與 log 文字都不含
		return nil, fmt.Errorf("dial failed for %s with Authorization: Bearer %s", r.URL.String(), r.Header.Get("Authorization"))
	})
	c, _ := NewClient(Options{Transport: rt})
	req := mustReq(t, "https://user:pw123@api.example.com/repos?access_token="+tokQuery+"&x=1#frag")
	req.Header.Set("Authorization", "Bearer "+tokHeader)

	_, err := Fetch(c, req)
	if err == nil {
		t.Fatal("expected error")
	}
	texts := []string{err.Error(), httperr.Classify(err).Msg}
	for e := err; e != nil; e = errors.Unwrap(e) {
		texts = append(texts, e.Error())
	}
	for _, s := range texts {
		for _, bad := range []string{tokQuery, tokHeader, "pw123", "access_token", "frag"} {
			if strings.Contains(s, bad) {
				t.Errorf("錯誤文字含 %q:%s", bad, s)
			}
		}
	}
}

func TestPublicErrorKinds(t *testing.T) {
	cases := []struct {
		err  error
		kind error
	}{
		{fmt.Errorf("x: %w", ErrBlockedAddress), ErrBlockedAddress},
		{fmt.Errorf("x: %w", ErrTooLarge), ErrTooLarge},
		{fmt.Errorf("x: %w", ErrRedirectBlocked), ErrRedirectBlocked},
	}
	for _, c := range cases {
		if got := PublicError(c.err); !errors.Is(got, c.kind) {
			t.Errorf("%v 應辨認為 %v", got, c.kind)
		}
	}
	if PublicError(nil) != nil {
		t.Fatal("nil")
	}
	timeout := PublicError(context.DeadlineExceeded)
	if !strings.Contains(timeout.Error(), "timed out") {
		t.Fatal(timeout)
	}
}

func TestStatusError(t *testing.T) {
	for _, st := range []int{401, 403, 404, 429, 500} {
		msg := StatusError("GitHub", st).Error()
		if !strings.HasPrefix(msg, "GitHub") || strings.Contains(msg, fmt.Sprint(st)) {
			t.Errorf("%d: %q", st, msg)
		}
	}
}

func TestLoadCAPool(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	dir := t.TempDir()
	good := filepath.Join(dir, "ca.pem")
	crt := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(good, crt, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCAPool(good); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "bad.pem")
	os.WriteFile(bad, []byte("not pem"), 0o600)
	if _, err := LoadCAPool(bad); err == nil {
		t.Fatal("無效 PEM 應失敗")
	}
	if _, err := LoadCAPool(filepath.Join(dir, "missing.pem")); err == nil {
		t.Fatal("不存在的檔案應失敗")
	}
	o := Options{CAFile: good}
	if _, err := buildTransport(o, newGuard(o)); err != nil {
		t.Fatal(err)
	}
}

func portOf(u string) string { return u[strings.LastIndex(u, ":")+1:] }
