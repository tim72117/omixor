package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"omixor-core/moduledb"
)

// pg_module.go 給模組(core/module)用的資料庫存取:moduledb.DB 的 PG 實作,與跨實例的租約(Lease)。

// ModuleDB 模組存取資料庫的介面(moduledb.DB):在核心的連線池上執行,逾時與取消跟著傳入的 context。
// QueryRow 沒有列時 Scan 回 ErrNotFound(模組不必認得 pgx);Tx 是真正的資料庫交易(在 Batch 裡則是 savepoint)
func (p *PG) ModuleDB() moduledb.DB { return moduleDB{p.pool} }

type moduleDB struct{ q pgConn }

func (m moduleDB) Exec(c context.Context, sql string, args ...any) (int64, error) {
	tag, err := m.q.Exec(c, sql, args...)
	return tag.RowsAffected(), err
}

// pgx.Rows 的方法集合就是 moduledb.Rows(Next、Scan、Err、Close)
func (m moduleDB) Query(c context.Context, sql string, args ...any) (moduledb.Rows, error) {
	rows, err := m.q.Query(c, sql, args...)
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func (m moduleDB) QueryRow(c context.Context, sql string, args ...any) moduledb.Row {
	return moduleRow{m.q.QueryRow(c, sql, args...)}
}

// Tx 開交易執行 fn:fn 回錯誤或 panic 就 rollback,否則 commit
func (m moduleDB) Tx(c context.Context, fn func(moduledb.DB) error) error {
	tx, err := m.q.Begin(c)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(c) }() // commit 之後是 no-op
	if err := fn(moduleDB{txConn{tx}}); err != nil {
		return err
	}
	return tx.Commit(c)
}

type moduleRow struct{ pgx.Row }

func (r moduleRow) Scan(dest ...any) error { return notFound(r.Row.Scan(dest...)) }

// Lease 取得名為 name 的租約(跨實例互斥,例如「只有一個實例跑這個模組的背景工作」):
// 用專屬的一條連線與 session 層級的 pg_try_advisory_lock(hashtext('omixor-module:' || name))。
// ok = false 表示別人持有(不是錯誤,release 是 nil)。release 解鎖並把連線還給連線池,可重複呼叫;
// 連線斷掉(程序當掉、網路中斷)時 PostgreSQL 自動釋放鎖。租約佔用連線池的一條連線,持有期間別的查詢少一條可用
func (p *PG) Lease(c context.Context, name string) (release func(), ok bool, err error) {
	if p.root == nil {
		return nil, false, errors.New("Lease 不能在批次(Batch)裡呼叫")
	}
	if name == "" {
		return nil, false, errors.New("租約名稱不能空")
	}
	conn, err := p.root.Acquire(c)
	if err != nil {
		return nil, false, fmt.Errorf("取得租約連線失敗:%w", err)
	}
	const lockKey = `hashtext('omixor-module:' || $1::text)`
	var got bool
	if err := conn.QueryRow(c, `select pg_try_advisory_lock(`+lockKey+`)`, name).Scan(&got); err != nil {
		// 狀態不明(可能鎖已取得但回覆沒收到):丟掉這條連線,伺服器結束連線時鎖自動釋放
		closeConn(conn.Hijack())
		return nil, false, fmt.Errorf("取租約 %s 失敗:%w", name, err)
	}
	if !got {
		conn.Release()
		return nil, false, nil
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			uc, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var unlocked bool
			if err := conn.QueryRow(uc, `select pg_advisory_unlock(`+lockKey+`)`, name).Scan(&unlocked); err != nil || !unlocked {
				closeConn(conn.Hijack()) // 解鎖失敗:不能把還持有鎖的連線放回池裡,關掉讓鎖隨連線釋放
				return
			}
			conn.Release()
		})
	}, true, nil
}

func closeConn(c *pgx.Conn) {
	cc, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = c.Close(cc)
}
