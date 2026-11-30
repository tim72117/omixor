// Package openurl 用系統預設瀏覽器開網址的指令(omixor CLI、omixor-mcp、console、evoleap 登入共用,只留這一份)。
package openurl

import (
	"os/exec"
	"runtime"
)

// Command 回傳開網址的指令(還沒啟動)。
// Windows 用 rundll32 而不是 cmd /c start:網址裡的 & 不會被 cmd 拆開。
func Command(u string) *exec.Cmd { return commandFor(runtime.GOOS, u) }

func commandFor(goos, u string) *exec.Cmd {
	switch goos {
	case "darwin":
		return exec.Command("open", u)
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		return exec.Command("xdg-open", u)
	}
}
