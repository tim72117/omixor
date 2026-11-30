// omixor-voice-agent:旁白生成代理(獨立軟體)。在放著 shuttle 專案的這台電腦上,向 omixor server 領旁白工作,
// 本機跑 npm run voice(--batch / --collect),把結果上傳給雲端旁白外掛審閱與發佈。用法見 voice-agent/README.md 或 omixor-voice-agent help。
package main

import (
	"fmt"
	"os"

	"omixor-voice-agent/internal/app"
)

func main() {
	if err := app.Run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "錯誤:", err)
		os.Exit(1)
	}
}
