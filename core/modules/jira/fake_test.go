package jira_test

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// 假的 Jira(Cloud 與 Server/DC)與假的對外網路:依主機分派,記錄每個主機收到的 Authorization,
// 用來證明憑證只送到 Jira 那一台、別的主機(附件網址、轉址目的地)沒有拿到憑證

const (
	cloudHost = "acme.atlassian.net"
	dcHost    = "jira.corp.test"
	mediaHost = "api.media.atlassian.com"
	evilHost  = "evil.example"

	cloudEmail = "boss@acme.test"
	cloudToken = "ATATT3xFfGF0SecretCloudTokenValue0123456789"
	dcToken    = "NjE2NDQ5SecretDcPersonalToken0123456789"
)

var cloudBasic = "Basic " + base64.StdEncoding.EncodeToString([]byte(cloudEmail+":"+cloudToken))

// 最小的 PNG 檔頭(看內容判斷類型用)
var fakePNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01")

type reply struct {
	status int
	header map[string]string
	body   []byte
}

func jsonReply(status int, v any) reply {
	b, _ := json.Marshal(v)
	return reply{status: status, header: map[string]string{"Content-Type": "application/json"}, body: b}
}

// fakeJira 一台假 Jira
type fakeJira struct {
	mu       sync.Mutex
	host     string
	cloud    bool   // true:有 /search/jql(nextPageToken);false:只有舊的 /search(startAt)
	auth     string // 期待的 Authorization
	issues   []map[string]any
	comments map[string][]any // 留言的另外讀取(分頁)用:key → 全部留言
	hits     map[string]int
	jqls     []string
	prefix   string // 網址的 context path(例如 /jira)
	failKey  string // 這個 key 的留言端點回 500
	slowKey  string // 這個 key 的留言端點一直卡住(測時限)
}

func (f *fakeJira) hit(path string) int { f.mu.Lock(); defer f.mu.Unlock(); return f.hits[path] }

func (f *fakeJira) lastJQL() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.jqls) == 0 {
		return ""
	}
	return f.jqls[len(f.jqls)-1]
}

func filterDone(all []map[string]any, jql string) []map[string]any {
	if !strings.Contains(jql, "statusCategory != Done") {
		return all
	}
	var out []map[string]any
	for _, it := range all {
		cat := it["fields"].(map[string]any)["status"].(map[string]any)["statusCategory"].(map[string]any)["key"]
		if cat != "done" {
			out = append(out, it)
		}
	}
	return out
}

func (f *fakeJira) serve(r *http.Request) reply {
	f.mu.Lock()
	f.hits[r.URL.Path]++
	f.mu.Unlock()
	if r.Header.Get("Authorization") != f.auth {
		return jsonReply(401, map[string]any{"errorMessages": []string{"bad auth"}})
	}
	q := r.URL.Query()
	switch p := strings.TrimPrefix(r.URL.Path, f.prefix); {
	case p == "/rest/api/2/myself":
		return jsonReply(200, map[string]any{"displayName": "Boss", "emailAddress": cloudEmail})
	case p == "/rest/api/2/project":
		return jsonReply(200, []any{map[string]any{"key": "EDU", "name": "教評"}, map[string]any{"key": "ABC", "name": "其他"}})
	case p == "/rest/api/2/search/jql" && f.cloud:
		return f.search(q, true)
	case p == "/rest/api/2/search/jql":
		return jsonReply(404, map[string]any{"errorMessages": []string{"not found"}})
	case p == "/rest/api/2/search" && !f.cloud:
		return f.search(q, false)
	case p == "/rest/api/2/attachment/content/900":
		return reply{status: 200, body: fakePNG}
	case p == "/rest/api/2/attachment/content/902": // Cloud:轉址到 media 主機取檔
		return reply{status: 303, header: map[string]string{"Location": "https://" + mediaHost + "/file/xyz?token=MEDIASECRET"}}
	case strings.HasPrefix(p, "/rest/api/2/issue/") && strings.HasSuffix(p, "/comment"):
		key := strings.TrimSuffix(strings.TrimPrefix(p, "/rest/api/2/issue/"), "/comment")
		if key == f.failKey {
			return jsonReply(500, map[string]any{"errorMessages": []string{"boom " + cloudToken}})
		}
		if key == f.slowKey {
			<-r.Context().Done()
			return reply{status: 504}
		}
		all := f.comments[key]
		start, _ := strconv.Atoi(q.Get("startAt"))
		n, _ := strconv.Atoi(q.Get("maxResults"))
		end := min(len(all), start+n)
		if start > len(all) {
			start = len(all)
		}
		return jsonReply(200, map[string]any{"comments": all[start:end], "total": len(all)})
	}
	return jsonReply(404, map[string]any{"errorMessages": []string{"no route " + r.URL.Path}})
}

func (f *fakeJira) search(q map[string][]string, cloud bool) reply {
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	jql := get("jql")
	f.mu.Lock()
	f.jqls = append(f.jqls, jql)
	f.mu.Unlock()
	if strings.Contains(jql, "(((") {
		return jsonReply(400, map[string]any{"errorMessages": []string{"Error in the JQL Query: unbalanced parentheses"}})
	}
	if !strings.Contains(jql, "project in (") {
		return jsonReply(400, map[string]any{"errorMessages": []string{"bad jql"}})
	}
	all := filterDone(f.issues, jql)
	n, _ := strconv.Atoi(get("maxResults"))
	if cloud {
		i, _ := strconv.Atoi(get("nextPageToken"))
		end := min(len(all), i+n)
		out := map[string]any{"issues": all[min(i, len(all)):end], "isLast": end >= len(all)}
		if end < len(all) {
			out["nextPageToken"] = strconv.Itoa(end)
		}
		return jsonReply(200, out)
	}
	start, _ := strconv.Atoi(get("startAt"))
	end := min(len(all), start+n)
	return jsonReply(200, map[string]any{"issues": all[min(start, len(all)):end], "startAt": start, "total": len(all)})
}

// net 假的對外網路
type net struct {
	mu    sync.Mutex
	sites map[string]*fakeJira
	auths map[string][]string // 主機 → 收到的 Authorization
	hosts []string
}

func newNet(sites ...*fakeJira) *net {
	n := &net{sites: map[string]*fakeJira{}, auths: map[string][]string{}}
	for _, s := range sites {
		n.sites[s.host] = s
	}
	return n
}

func (n *net) RoundTrip(r *http.Request) (*http.Response, error) {
	h := r.URL.Hostname()
	n.mu.Lock()
	n.auths[h] = append(n.auths[h], r.Header.Get("Authorization"))
	n.hosts = append(n.hosts, h)
	n.mu.Unlock()
	var rep reply
	switch {
	case n.sites[h] != nil:
		rep = n.sites[h].serve(r)
	case h == mediaHost:
		if r.Header.Get("Authorization") != "" {
			rep = reply{status: 403, body: []byte("credential leaked to the media host")}
		} else {
			rep = reply{status: 200, body: fakePNG}
		}
	default:
		rep = jsonReply(404, map[string]any{"message": "unexpected host " + h})
	}
	resp := &http.Response{StatusCode: rep.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(rep.body))), ContentLength: int64(len(rep.body)), Request: r}
	for k, v := range rep.header {
		resp.Header.Set(k, v)
	}
	return resp, nil
}

func (n *net) contacted(host string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, h := range n.hosts {
		if h == host {
			return true
		}
	}
	return false
}

func (n *net) sawAuth(host, sub string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, a := range n.auths[host] {
		if a != "" && strings.Contains(a, sub) {
			return true
		}
	}
	return false
}

// ---- 資料 ----

func user(name, email string) map[string]any {
	return map[string]any{"displayName": name, "emailAddress": email}
}

func comment(id, text string) map[string]any {
	return map[string]any{"id": id, "body": text, "created": "2024-03-0" + id[len(id)-1:] + "T10:00:00.000+0800", "author": user("Mei", "")}
}

func newIssue(key, summary, cat string, extra map[string]any) map[string]any {
	f := map[string]any{
		"summary": summary, "description": nil, "labels": []any{},
		"status":   map[string]any{"name": cat, "statusCategory": map[string]any{"key": cat}},
		"priority": map[string]any{"name": "Medium"}, "issuetype": map[string]any{"name": "Task"},
		"created": "2024-03-01T09:00:00.000+0800", "updated": "2024-03-05T09:00:00.000+0800",
		"comment": map[string]any{"comments": []any{}, "total": 0},
	}
	for k, v := range extra {
		f[k] = v
	}
	return map[string]any{"key": key, "fields": f}
}

// fixtureIssues EDU-1(附件、留言要另外分頁讀)、EDU-2(已完成)、EDU-3(普通)
func fixtureIssues(host string) []map[string]any {
	content := func(id string) string { return "https://" + host + "/rest/api/2/attachment/content/" + id }
	return []map[string]any{
		newIssue("EDU-1", "登入頁跑版", "indeterminate", map[string]any{
			"description": "說明 !shot.png|thumbnail! 與 !media.png! 結束\n", "labels": []any{"ui"},
			"priority": map[string]any{"name": "High"}, "issuetype": map[string]any{"name": "Bug"},
			"reporter": user("Yuting", "yuting@acme.test"),
			"attachment": []any{
				map[string]any{"id": "900", "filename": "shot.png", "mimeType": "image/png", "size": 20, "content": content("900")},
				map[string]any{"id": "901", "filename": "spec.pdf", "mimeType": "application/pdf", "size": 20, "content": content("901")},
				map[string]any{"id": "902", "filename": "media.png", "mimeType": "image/png", "size": 20, "content": content("902")},
				map[string]any{"id": "903", "filename": "evil.png", "mimeType": "image/png", "size": 20, "content": "https://" + evilHost + "/x.png"},
			},
			"comment": map[string]any{"comments": []any{comment("11", "第一則")}, "total": 3},
		}),
		newIssue("EDU-2", "已完成的", "done", map[string]any{
			"priority": map[string]any{"name": "Lowest"}, "resolutiondate": "2024-02-02T09:00:00.000+0800",
		}),
		newIssue("EDU-3", "普通的", "new", nil),
	}
}

func (f *fakeJira) reset(issues []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.issues = issues
}

func newFake(host string, cloud bool, auth string) *fakeJira {
	f := &fakeJira{host: host, cloud: cloud, auth: auth, hits: map[string]int{}, comments: map[string][]any{}}
	f.issues = fixtureIssues(host)
	f.comments["EDU-1"] = []any{comment("11", "第一則"), comment("12", "第二則"), comment("13", "第三則")}
	return f
}
