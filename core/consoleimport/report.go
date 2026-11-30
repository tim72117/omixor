package consoleimport

import (
	"fmt"
	"io"
)

// 匯入報告:匯入了什麼、略過什麼與原因、什麼要人另外處理。輸出給操作者看,一律英文

// Status 一筆報告的分類
type Status string

const (
	// Imported 寫進 server 了(試跑:會寫進去)
	Imported Status = "imported"
	// Manual 這個指令不匯入,要人另外處理(重新輸入、用別的匯入)
	Manual Status = "manual"
	// Skipped 沒有匯入(已經有、資料不合格、沒有對應的地方)
	Skipped Status = "skipped"
)

// Entry 一筆;Org 空 = 不屬於某個組織
type Entry struct {
	Status      Status
	Org, Source string
	Detail      string
}

// Report 整次匯入的結果
type Report struct {
	DryRun  bool
	Entries []Entry
}

// Count 某一類的筆數
func (r *Report) Count(s Status) int {
	n := 0
	for _, e := range r.Entries {
		if e.Status == s {
			n++
		}
	}
	return n
}

// Write 依分類印出
func (r *Report) Write(w io.Writer) {
	title := map[Status]string{Imported: "Imported", Manual: "Needs your action (not imported)", Skipped: "Skipped"}
	if r.DryRun {
		title[Imported] = "Would import"
		fmt.Fprintln(w, "DRY RUN: nothing was imported.")
	}
	for _, s := range []Status{Imported, Manual, Skipped} {
		fmt.Fprintf(w, "\n%s: %d\n", title[s], r.Count(s))
		for _, e := range r.Entries {
			if e.Status != s {
				continue
			}
			where := e.Source
			if e.Org != "" {
				where = "[" + e.Org + "] " + where
			}
			fmt.Fprintf(w, "  %s: %s\n", where, e.Detail)
		}
	}
}
