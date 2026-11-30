package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"

	"omixor-core/egress"
	"omixor-core/service"
)

// 對網站後台 API 的呼叫層(發佈用):
//
//	PUT <網址>/api/admin/scripts/<路徑>[?course=&lesson=]  寫進網站(線上立即生效,不用重新部署)
//	GET <網址>/api/scripts/<路徑>                           讀回來比對(同舊 console 的規則)
//
// 管理員 token 放 Authorization(Bearer),只送到設定的那台主機(轉址由 egress 守門:換主機一律拒絕、換主機會拿掉憑證標頭)。
// 錯誤一律是對外安全的(不含 token、query、上游回應內容)。

const platformName = "The website admin API"

// livePrefix 旁白檔在旁白專案裡的資料夾;發佈到網站時網站只認這個資料夾底下的相對路徑
const livePrefix = "web/src/content/live/"

// newStatusErr 上游回非 2xx:對外一律 502(憑證被拒也是上游的問題,不要讓畫面以為使用者登出),句子不含上游回應內容
func newStatusErr(status int) error {
	return service.Fail(http.StatusBadGateway, "%s", egress.StatusError(platformName, status).Error())
}

// siteTarget 發佈的網站:已正規化的網址與管理員 token
type siteTarget struct {
	base, token string
	d           egress.Doer
}

// scriptPath 檔案在網站上的路徑:去掉旁白專案的 web/src/content/live/ 前綴,每一段做 URL 編碼(路徑本來就只有安全字元,保險而已)
func scriptPath(repoPath string) string {
	rel := strings.TrimPrefix(repoPath, livePrefix)
	parts := strings.Split(rel, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

func (t siteTarget) do(ctx context.Context, method, path string, body []byte) (*egress.Response, error) {
	var rd *bytes.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	var req *http.Request
	var err error
	if rd != nil {
		req, err = http.NewRequestWithContext(ctx, method, t.base+path, rd)
	} else {
		req, err = http.NewRequestWithContext(ctx, method, t.base+path, nil)
	}
	if err != nil {
		return nil, service.Fail(400, "invalid website URL")
	}
	req.Header.Set("Authorization", "Bearer "+t.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	r, err := egress.Fetch(t.d, req)
	if err != nil {
		return nil, service.Fail(http.StatusBadGateway, "%s", err.Error()) // egress 的公開句子
	}
	if !r.OK() {
		return nil, newStatusErr(r.Status)
	}
	return r, nil
}

// publishFile 寫一個檔案並讀回比對。回傳的錯誤句子可以直接顯示與記錄
func (t siteTarget) publishFile(ctx context.Context, f File) error {
	if sha256Hex(f.After) != f.SHA256 {
		return service.Fail(409, "the stored content no longer matches its checksum; ask the agent to run the job again")
	}
	q := ""
	if f.Course != "" && f.Lesson != "" {
		q = "?" + url.Values{"course": {f.Course}, "lesson": {f.Lesson}}.Encode()
	}
	if _, err := t.do(ctx, http.MethodPut, "/api/admin/scripts/"+scriptPath(f.Path)+q, []byte(f.After)); err != nil {
		return err
	}
	r, err := t.do(ctx, http.MethodGet, "/api/scripts/"+scriptPath(f.Path), nil)
	if err != nil {
		return err
	}
	return sameContent(f.After, r.Body)
}

// sameContent 讀回來的內容和送出的一樣:兩邊都解成 JSON 比結構(網站可以重新排版);讀回來不是 JSON 就是不一樣
func sameContent(sent string, got []byte) error {
	var a, b any
	if json.Unmarshal([]byte(sent), &a) != nil {
		return service.Fail(409, "the stored content is not valid JSON")
	}
	if json.Unmarshal(got, &b) != nil {
		return service.Fail(502, "the website accepted the write, but reading it back did not return JSON")
	}
	if !reflect.DeepEqual(a, b) {
		return service.Fail(502, "the website accepted the write, but the content read back differs from what was sent")
	}
	return nil
}
