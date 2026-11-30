package integrations

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"
)

// 各平台測試共用的假東西:可調時鐘、假的 HTTP 回應。

// testClock 可調的時鐘
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func newTestClock(t time.Time) *testClock { return &testClock{t: t} }

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// fakeResp 假的上游回應(h 是回應標頭)
func fakeResp(status int, h map[string]string, body []byte) *http.Response {
	resp := &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body))}
	for k, v := range h {
		resp.Header.Set(k, v)
	}
	return resp
}

// fakeJSONResp 假的 JSON 回應
func fakeJSONResp(status int, h map[string]string, v any) *http.Response {
	b, _ := json.Marshal(v)
	return fakeResp(status, h, b)
}
