// Package moduledb 是模組(core/module)存取資料庫的最小介面;核心的 store 實作它,模組只看這個介面。
package moduledb

import "context"

type Rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
}

type Row interface{ Scan(dest ...any) error }

type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (int64, error)
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) Row
	Tx(ctx context.Context, fn func(DB) error) error
}
