// omixor-server:omixor 的線上服務(Cloud Run)。設定見 server/server.go。
//
// 子命令(維運用,同樣用環境變數設定;沒有子命令就是啟動服務):
//
//	omixor-server secrets reseal   把組織整合憑證的密文換成目前的 OMIXOR_SECRET_KEY(金鑰輪替,見 secrets.go)
//	omixor-server modules list                   列出編進來與脫離的模組(資料庫還留著資料、但執行檔沒編進去)
//	omixor-server modules purge <id> --confirm   永久刪除脫離模組的資料表與遷移記錄(見 server/modulescmd.go)
//	omixor-server import-console -as <email> …   匯入舊 console 存下的資料(見 server/importconsole.go)
package main

import (
	"fmt"
	"os"

	"omixor-server"
)

// subcommands 維運子命令(名稱 → 執行,回傳結束碼);各檔在 init 登記,發行組合沒編進的模組就沒有它的子命令
var subcommands = map[string]func(args []string) int{}

func main() {
	if len(os.Args) > 1 {
		if run, ok := subcommands[os.Args[1]]; ok {
			os.Exit(run(os.Args[2:]))
		}
		if os.Args[1] == "secrets" {
			fmt.Fprintln(os.Stderr, "this build does not include the integrations module; there are no secrets to manage")
			os.Exit(2)
		}
	}
	server.Run()
}
