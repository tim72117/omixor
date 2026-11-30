package facebook

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"omixor-core/orgcreds"
	"omixor-core/service"
)

// 這個模組的憑證種類 facebook:各專頁的 Page access token(另一個種類 facebook_app 在 appcred.go)。機制(加密、write-only、權限、稽核、路由)在 core/orgcreds;
// 這裡只有「怎麼檢查輸入、怎麼驗證」。
//
// 秘密是 JSON {"pages":[{"id":"…","token":"…"}, …]}(最多 50 個專頁、整份不超過 16 KiB);
// 畫面用通用憑證卡片的 serviceAccountJson 欄位貼上(也接受 token 欄位放同一份 JSON 字串)。
// 提示(hint)是「3 pages」,驗證成功的帳號也是「3 pages」;權杖本身不回傳、不寫 log、錯誤訊息不回顯輸入。

// CredKind 憑證的種類(對應 store 的 omixor_org_secrets.kind)
const CredKind = "facebook"

// methodPageTokens 貼上各專頁的 Page access token
const methodPageTokens = "page_tokens"

const (
	maxPages       = 50
	maxSecretBytes = 16 << 10
	maxTokenBytes  = 1024
	verifyParallel = 5
)

var pageIDRe = regexp.MustCompile(`^[0-9]{1,30}$`)

func init() {
	orgcreds.RegisterKind(orgcreds.Kind{ID: CredKind, Label: "Facebook Pages", Methods: []string{methodPageTokens}, Parse: parseSecretInput, Verify: verify})
}

// credPage 憑證裡的一個專頁
type credPage struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

type credSecret struct {
	Pages []credPage `json:"pages"`
}

func pagesHint(n int) string {
	if n == 1 {
		return "1 page"
	}
	return strconv.Itoa(n) + " pages"
}

// parseSecretInput 檢查輸入格式並正規化成緊湊的 JSON;錯誤只講哪裡不對,不回顯內容
func parseSecretInput(_ string, in orgcreds.CredentialInput) (secret, hint string, err error) {
	raw, err := orgcreds.JSONInput(in)
	if err != nil {
		return "", "", err
	}
	pages, err := parseSecret(raw)
	if err != nil {
		return "", "", err
	}
	b, _ := json.Marshal(credSecret{Pages: pages})
	return string(b), pagesHint(len(pages)), nil
}

// parseSecret 解出專頁清單並檢查:1 到 50 個、id 是數字、不重複、權杖不含空白與控制字元;不認得的欄位算錯
func parseSecret(raw string) ([]credPage, error) {
	bad := func(why string) error {
		return service.Fail(400, `the credential must be JSON like {"pages":[{"id":"123456789","token":"…"}]} (%s)`, why)
	}
	if raw == "" || len(raw) > maxSecretBytes {
		return nil, bad("required and at most 16 KiB")
	}
	var s credSecret
	if !orgcreds.DecodeStrict(raw, &s) {
		return nil, bad("not valid JSON of that shape")
	}
	if len(s.Pages) == 0 || len(s.Pages) > maxPages {
		return nil, bad("1 to 50 pages")
	}
	seen := map[string]bool{}
	for i := range s.Pages {
		p := &s.Pages[i]
		p.ID, p.Token = strings.TrimSpace(p.ID), strings.TrimSpace(p.Token)
		switch {
		case !pageIDRe.MatchString(p.ID):
			return nil, bad("each page id must be numeric")
		case seen[p.ID]:
			return nil, bad("duplicate page id")
		case p.Token == "" || len(p.Token) > maxTokenBytes:
			return nil, bad("each page needs a token of at most 1024 characters")
		case strings.IndexFunc(p.Token, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0:
			return nil, bad("a token must not contain whitespace or control characters")
		}
		seen[p.ID] = true
	}
	return s.Pages, nil
}

// verify 向 Graph 逐一確認每個專頁的權杖(GET /<頁面 id>?fields=id,name,最多 5 個同時):任何一個被拒就整份不存。
// 帳號顯示「N pages」。注意:Page token 讀得到別的公開專頁,所以這裡確認的是權杖有效,不保證它屬於那個專頁
func verify(ctx context.Context, env orgcreds.VerifyEnv, c orgcreds.Cred) (orgcreds.Identity, error) {
	pages, err := parseSecret(c.Secret)
	if err != nil {
		return orgcreds.Identity{}, err
	}
	version, now := "", time.Now
	if env.Svc != nil {
		set, err := docs{svc: env.Svc}.load(env.Org)
		if err != nil {
			return orgcreds.Identity{}, err
		}
		version = set.version()
		now = func() time.Time { return env.Svc.NowTime().Time }
	}
	g := newGraph(version, now).withSecrets(pages)
	if env.Doer != nil {
		g.doer = env.Doer
	}
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		first error
	)
	sem := make(chan struct{}, verifyParallel)
	for _, p := range pages {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			cctx, cancel := context.WithTimeout(ctx, upstreamLimit)
			defer cancel()
			_, err := g.get(cctx, p.Token, "/"+url.PathEscape(p.ID), url.Values{"fields": {"id,name"}})
			if err == nil {
				return
			}
			mu.Lock()
			if first == nil {
				first = verifyError(p.ID, err)
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if first != nil {
		return orgcreds.Identity{}, first
	}
	return orgcreds.Identity{Account: pagesHint(len(pages))}, nil
}

// verifyError 權杖被拒(401、403、code 190 / 102、沒權限)用 Rejected(固定句子,只帶專頁 id);其他(連不上、限流…)是對外安全的原錯誤
func verifyError(pageID string, err error) error {
	if ge, ok := asGraph(err); ok && (ge.tokenProblem() || ge.Status == 403 || ge.Code == 10 || ge.Code == 200) {
		why := "HTTP " + strconv.Itoa(ge.Status)
		return orgcreds.Rejected(platformName, "page "+pageID+", "+why)
	}
	return err
}
