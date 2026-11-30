// omixor-runner:角色自動執行(獨立軟體)。在這台電腦上替開了「自動執行」的虛擬角色領取任務、
// 啟動本機的 Claude Code(claude -p)處理並回報。用法見 runner/README.md 或 omixor-runner help。
package main

import (
	"fmt"
	"os"

	"omixor-runner/internal/app"
)

func main() {
	if err := app.Run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "錯誤:", err)
		os.Exit(1)
	}
}
