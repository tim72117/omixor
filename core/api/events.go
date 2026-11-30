package api

// 即時更新(Server-Sent Events):GET /api/orgs/{org}/events
//
//	retry: <毫秒>
//	event: ready | change | end     id: <版本戳記的雜湊>     data: {}
//
// 事件不帶任何內容:收到 change 的畫面用平常的 API 重讀,看得到什麼照那些 API 的權限。
//   - 版本戳記從資料庫讀(service.OrgChangeStamp),所以多個實例(Cloud Run)也看得到彼此的變更
//   - 每一輪都重新驗證身分與組織成員資格,不通過就送 end 並關閉
//   - 一條連線最多 Lifetime(要短於前面代理的請求逾時;Cloud Run 預設 300 秒),時間到就關,瀏覽器自己重連;
//     重連帶 Last-Event-ID,斷線期間有變更就先送 change
//   - 同一個使用者、整個實例各有連線上限(429);連不上的畫面照舊定期重讀

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// EventTiming 即時更新的節奏(零值用預設;測試縮短用)
type EventTiming struct {
	Interval  time.Duration // 多久比一次版本戳記
	Heartbeat time.Duration // 沒有變更時多久送一次註解(代理不會當成閒置)
	Lifetime  time.Duration // 一條連線最多開多久
}

func (t EventTiming) withDefaults() EventTiming {
	if t.Interval <= 0 {
		t.Interval = 4 * time.Second
	}
	if t.Heartbeat <= 0 {
		t.Heartbeat = 20 * time.Second
	}
	if t.Lifetime <= 0 {
		t.Lifetime = 4 * time.Minute
	}
	return t
}

const (
	eventRetry          = 3 * time.Second
	eventStreamsPerUser = 6
	eventStreamsTotal   = 200
)

// streamHub 這個實例開著的事件連線:計數與結束時一起關掉
type streamHub struct {
	mu      sync.Mutex
	perUser map[string]int
	total   int
	closing chan struct{}
}

var liveStreams = &streamHub{perUser: map[string]int{}, closing: make(chan struct{})}

// open 佔一個名額;ok = false 表示滿了。closing 關掉時這條連線要結束
func (h *streamHub) open(user string) (release func(), closing <-chan struct{}, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.total >= eventStreamsTotal || h.perUser[user] >= eventStreamsPerUser {
		return nil, nil, false
	}
	h.total++
	h.perUser[user]++
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.total--
		if h.perUser[user]--; h.perUser[user] <= 0 {
			delete(h.perUser, user)
		}
	}, h.closing, true
}

// CloseEventStreams 關掉開著的事件連線(宿主用 http.Server.RegisterOnShutdown 登記,不然優雅關閉會等它們到逾時)
func CloseEventStreams() {
	liveStreams.mu.Lock()
	defer liveStreams.mu.Unlock()
	close(liveStreams.closing)
	liveStreams.closing = make(chan struct{})
}

// eventKey 事件 id 的金鑰(每個程序一把)
var eventKey = func() []byte {
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	return k
}()

// eventID 版本戳記 → 送給瀏覽器的不透明值:戳記本身含全伺服器的稽核流水號、頻道(包含看不到的)最後訊息的時間與數量,不能給出去。
// 重連到別的實例時值不同,只會多重讀一次
func eventID(stamp string) string {
	m := hmac.New(sha256.New, eventKey)
	m.Write([]byte(stamp))
	return hex.EncodeToString(m.Sum(nil)[:12])
}

func writeEvent(w io.Writer, event, stamp string) error {
	_, err := fmt.Fprintf(w, "event: %s\nid: %s\ndata: {}\n\n", event, eventID(stamp))
	return err
}

func (a *API) events(w http.ResponseWriter, r *http.Request) {
	p, stamp, err := a.orgStamp(r)
	if err != nil {
		reply(w, nil, err)
		return
	}
	release, closing, ok := liveStreams.open(p.User.ID)
	if !ok {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "即時更新的連線太多"})
		return
	}
	defer release()

	t := a.EventTiming.withDefaults()
	out := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-store, no-transform")
	h.Set("X-Accel-Buffering", "no")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	// send 寫一段並馬上送出;失敗(對方斷線、包裝的 ResponseWriter 不能 flush)回 false
	send := func(write func() error) bool { return write() == nil && out.Flush() == nil }

	first := "ready"
	if last := r.Header.Get("Last-Event-ID"); last != "" && last != eventID(stamp) {
		first = "change"
	}
	if !send(func() error {
		if _, err := fmt.Fprintf(w, "retry: %d\n", eventRetry.Milliseconds()); err != nil {
			return err
		}
		return writeEvent(w, first, stamp)
	}) {
		return
	}

	tick := time.NewTicker(t.Interval)
	defer tick.Stop()
	end := time.NewTimer(t.Lifetime)
	defer end.Stop()
	sent := time.Now()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-closing:
			return
		case <-end.C:
			return
		case <-tick.C:
		}
		_, now, err := a.orgStamp(r)
		if err != nil { // 不能看了,或暫時讀不到:關掉;重連時照一般請求回狀態碼
			send(func() error { return writeEvent(w, "end", stamp) })
			return
		}
		var write func() error
		switch {
		case now != stamp:
			stamp = now
			write = func() error { return writeEvent(w, "change", stamp) }
		case time.Since(sent) >= t.Heartbeat:
			write = func() error { _, err := io.WriteString(w, ": ping\n\n"); return err }
		default:
			continue
		}
		if !send(write) {
			return
		}
		sent = time.Now()
	}
}
