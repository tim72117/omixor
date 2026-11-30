package module

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"

	"omixor-core/moduledb"
	"omixor-core/service"
)

// LeaseFunc 取得具名租約(多副本部署時讓背景工作只在一個副本跑)。
// ok=false 表示別的副本持有;ok=true 時用完要呼叫 release
type LeaseFunc func(ctx context.Context, name string) (release func(), ok bool, err error)

// Runtime 模組背景工作(Start)拿到的執行環境
type Runtime struct {
	Svc *service.Service
	// DB 模組存取資料庫的介面;伺服器接好之前是 nil
	DB    moduledb.DB
	Lease LeaseFunc
}

// StartAll 在 ConfigureAll 之後呼叫:依模組 id 順序呼叫每個模組的 Start(沒有的略過);
// 某個模組 panic 只記 log 並繼續。回傳的函式依相反順序停掉已啟動的模組(可重複呼叫,只會停一次)
func StartAll(ctx context.Context, rt Runtime) (stopAll func()) {
	type started struct {
		id   string
		stop func()
	}
	var running []started
	for _, m := range All() {
		if m.Start == nil {
			continue
		}
		if stop, ok := safeStart(ctx, m, rt); ok {
			running = append(running, started{m.ID, stop})
		}
	}
	done := false
	return func() {
		if done {
			return
		}
		done = true
		for i := len(running) - 1; i >= 0; i-- {
			if running[i].stop != nil {
				safeStop(running[i].id, running[i].stop)
			}
		}
	}
}

func safeStart(ctx context.Context, m Module, rt Runtime) (stop func(), ok bool) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("模組 %s 啟動時 panic,略過:%v", m.ID, r)
			stop, ok = nil, false
		}
	}()
	return m.Start(ctx, rt), true
}

func safeStop(id string, stop func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("模組 %s 停止時 panic:%v", id, r)
		}
	}()
	stop()
}

// RejectSingleProcess 雲端發行(distribution == "cloud")不能掛載宣告 SingleProcess 的模組
// (它們只能在單一行程裡正確運作);有就回錯誤並列出模組 id,伺服器啟動時呼叫。其他發行版一律放行
func RejectSingleProcess(distribution string) error {
	if distribution != "cloud" {
		return nil
	}
	var bad []string
	for _, m := range All() {
		if m.SingleProcess {
			bad = append(bad, m.ID)
		}
	}
	if len(bad) == 0 {
		return nil
	}
	sort.Strings(bad)
	return fmt.Errorf("雲端伺服器不能掛載單行程模組:%s", strings.Join(bad, "、"))
}
