package connectflow

import (
	"crypto/sha256"
	"crypto/subtle"
	"sync"
	"time"

	"omixor-core/service"
)

// 進行中的授權交易。只在記憶體(server 只支援單一實例,重開伺服器要重來,同網頁的 evoleap 登入)。
// 每個「組織 + 使用者」只有一筆(重新開始就取代);state 與瀏覽器綁定值只記雜湊;
// 授權碼只收一次、只能取走一次;逾時作廢。state 或綁定值對不上的請求不動任何交易(別人不能弄壞進行中的登入)。

const (
	// TTL 一次授權從開始到完成的期限
	TTL         = 10 * time.Minute
	maxPending  = 1000
	maxCodeSize = 4096
)

type pendingTx[T any] struct {
	org, user           string
	stateHash, bindHash [sha256.Size]byte
	code                string // 回呼收到之前是空的
	expires             time.Time
	data                T
}

// pendingTxs 零值可用
type pendingTxs[T any] struct {
	mu sync.Mutex
	m  map[string]*pendingTx[T]
}

func txKey(org, user string) string { return org + "|" + user }

func hashEqual(want [sha256.Size]byte, raw string) bool {
	got := sha256.Sum256([]byte(raw))
	return subtle.ConstantTimeCompare(want[:], got[:]) == 1
}

// purge 拿掉過期的(拿著鎖呼叫)
func (l *pendingTxs[T]) purge(now time.Time) {
	for k, p := range l.m {
		if !now.Before(p.expires) {
			delete(l.m, k)
		}
	}
}

func (l *pendingTxs[T]) put(now time.Time, p pendingTx[T], label string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string]*pendingTx[T]{}
	}
	l.purge(now)
	key := txKey(p.org, p.user)
	if _, ok := l.m[key]; !ok && len(l.m) >= maxPending {
		return service.Fail(429, "too many %s logins are in progress; try again later", label)
	}
	l.m[key] = &p
	return nil
}

// receive 回呼:state 與綁定值都對上才算。code 空字串 = 使用者拒絕或平台回錯誤,這筆交易作廢
func (l *pendingTxs[T]) receive(now time.Time, state, binding, code string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.purge(now)
	for k, p := range l.m {
		if !hashEqual(p.stateHash, state) || !hashEqual(p.bindHash, binding) || p.code != "" {
			continue
		}
		if code == "" {
			delete(l.m, k)
		} else {
			p.code = code
		}
		return true
	}
	return false
}

// ready 這個人、這個瀏覽器有沒有「已收到授權碼、等著完成」的交易
func (l *pendingTxs[T]) ready(now time.Time, org, user, binding string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.match(now, org, user, binding)
	return ok
}

// take 取走並刪掉(只能完成一次)
func (l *pendingTxs[T]) take(now time.Time, org, user, binding string) (pendingTx[T], bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p, ok := l.match(now, org, user, binding)
	if !ok {
		return pendingTx[T]{}, false
	}
	delete(l.m, txKey(org, user))
	return *p, true
}

func (l *pendingTxs[T]) match(now time.Time, org, user, binding string) (*pendingTx[T], bool) {
	l.purge(now)
	p, ok := l.m[txKey(org, user)]
	if !ok || p.code == "" || !hashEqual(p.bindHash, binding) {
		return nil, false
	}
	return p, true
}
