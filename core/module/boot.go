package module

import (
	"context"
	"fmt"

	"omixor-core/service"
	"omixor-core/store"
)

// boot.go 伺服器啟動時把已註冊的模組接上資料庫(core/store 的 PG):遷移、登記啟用中的模組、背景工作。
// omixor-server 與 omixor-local 共用,順序見 server/server.go 的 Run。

// IDs 已註冊(這次編譯進來)的全部模組代號(含沒有遷移的),依 id 排序
func IDs() []string {
	var out []string
	for _, m := range All() {
		out = append(out, m.ID)
	}
	return out
}

// storeSets 把模組的遷移宣告轉成 store 要的型別(store 不 import 這個套件)
func storeSets() []store.ModuleMigrationSet {
	var out []store.ModuleMigrationSet
	for _, mm := range Migrations() {
		set := store.ModuleMigrationSet{Module: mm.Module}
		for _, mg := range mm.Migrations {
			set.Migrations = append(set.Migrations, store.ModuleMigration{Version: mg.Version, Name: mg.Name, SQL: mg.SQL, Tables: mg.Tables})
		}
		out = append(out, set)
	}
	return out
}

// Migrate 啟動時跑所有已註冊模組的資料庫遷移(已套用的略過,重跑安全),並把全部已註冊的模組代號登記為啟用中
// (含沒有遷移的模組;沒登記的模組才會被當成「脫離」)。遷移失敗回錯誤(啟動失敗)。
// 資料庫還留著、但這版程式沒編進來的模組只用 logf 警告一行,不算錯誤(要清除用 omixor-server modules purge)
func Migrate(ctx context.Context, pg *store.PG, logf func(format string, args ...any)) error {
	if err := pg.RunModuleMigrations(ctx, storeSets()); err != nil {
		return err
	}
	ids := IDs()
	pg.SetActiveModules(ids)
	det, err := pg.DetachedModules(ctx, ids)
	if err != nil {
		return fmt.Errorf("檢查脫離的模組失敗:%w", err)
	}
	for _, d := range det {
		logf("警告:模組 %s 已不在這版程式裡,資料庫還留著它的 %d 筆遷移記錄與資料表 %v(確定不再使用才用 omixor-server modules purge %s --confirm 清除)", d.Module, d.Migrations, d.Tables, d.Module)
	}
	return nil
}

// Start 啟動所有模組的背景工作(HTTP 處理器準備好之後呼叫);回傳的 stop 要在關閉資料庫之前呼叫
// (租約佔著連線池的連線,PG.Close 會等它放掉)
func Start(ctx context.Context, svc *service.Service, pg *store.PG) (stop func()) {
	return StartAll(ctx, Runtime{Svc: svc, DB: pg.ModuleDB(), Lease: pg.Lease})
}
