package module

import (
	"fmt"
	"regexp"
	"strings"
)

// Migration 模組宣告的一個資料庫遷移(只是宣告;執行由 core/store 負責,這個套件沒有任何資料庫程式)。
// Version 從 1 起嚴格遞增;SQL 只能動 Tables 宣告的表;Tables 的名稱要是 omixor_<模組代號>_ 開頭
// (模組代號把非英數字元換成 _、轉小寫,見 TablePrefix)
type Migration struct {
	Version int
	Name    string
	SQL     string
	Tables  []string
}

// ModuleMigrations 一個模組的全部遷移(給 store / server 依序執行)
type ModuleMigrations struct {
	Module     string
	Migrations []Migration
}

var tableNameRe = regexp.MustCompile(`^[a-z0-9_]+$`)

// TablePrefix 模組的資料表名稱前綴:omixor_<代號>_(代號非英數 → _、轉小寫)
func TablePrefix(id string) string {
	b := []byte(strings.ToLower(id))
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			b[i] = '_'
		}
	}
	return "omixor_" + string(b) + "_"
}

// checkMigrations 遷移宣告錯誤在啟動時就 panic:版本沒從 1 嚴格遞增、SQL 或名稱空白、建表卻沒宣告表、表名不合前綴(只改既有表的遷移不用宣告)
func checkMigrations(m Module) {
	prefix := TablePrefix(m.ID)
	for i, mg := range m.Migrations {
		where := fmt.Sprintf("模組 %s 的遷移 #%d", m.ID, mg.Version)
		switch {
		case mg.Version != i+1:
			panic(fmt.Sprintf("%s 版本要從 1 嚴格遞增(第 %d 筆應為 %d)", where, i+1, i+1))
		case strings.TrimSpace(mg.Name) == "":
			panic(where + " 名稱空白")
		case strings.TrimSpace(mg.SQL) == "":
			panic(where + " SQL 空白")
		case len(mg.Tables) == 0 && strings.Contains(strings.ToLower(mg.SQL), "create table"):
			panic(where + " 沒宣告 Tables")
		}
		for _, tb := range mg.Tables {
			if !strings.HasPrefix(tb, prefix) || len(tb) == len(prefix) || !tableNameRe.MatchString(tb) {
				panic(fmt.Sprintf("%s 的表名 %q 要是 %s 開頭的小寫英數底線", where, tb, prefix+"*"))
			}
		}
	}
}

// Migrations 已註冊模組宣告的遷移(只含有遷移的模組,依模組 id 排序);store 啟動時依序執行
func Migrations() []ModuleMigrations {
	var out []ModuleMigrations
	for _, m := range All() {
		if len(m.Migrations) > 0 {
			out = append(out, ModuleMigrations{Module: m.ID, Migrations: append([]Migration{}, m.Migrations...)})
		}
	}
	return out
}
