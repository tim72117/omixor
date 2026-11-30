package config

// 本機位址判斷:全 repo 只有這兩個實作(core/mcp、core/service、server 都用它們,不要各寫一份)。
// 兩種語意不能混用,選錯的後果不同:
//
//	STRICT  IsLoopbackHost:只認 localhost、127.0.0.1、::1(不分大小寫、容忍中括號,不收連接埠、不收尾端的點、不收 *.localhost、
//	        不收 127.0.0.0/8 的其他位址)。用在「信任這個網址 / 用戶端、允許用 http 送憑證」的地方:OMIXOR_PUBLIC_URL、
//	        MCP 網址與 OAuth 流程(server/internal/mcpauth)、GitLab 設定與診斷(core/oauth)。拿到 code、token 的是誰由主機名稱決定,
//	        所以名單要短、要固定;放寬它等於放寬憑證的收件者,要改請先改 loopback_test.go 的判定表並說明理由。
//	        OAuth 註冊的 redirect_uri(service.OAuthRedirectAllowed,不收 ::1)與 CLI 登入的導回網址(service.LoopbackRedirectAllowed,
//	        主機名稱區分大小寫)各有更窄的名單,是刻意的,不用這個函式。
//	        mcp.HostAllowed(Host 標頭白名單,防 DNS rebinding)也維持自己的規則(尾端的點、外加對外網址主機)。
//	GENERAL IsLoopbackGeneral:「這個請求 / 來源 / 監聽位址是不是本機」的一般判斷,不決定要不要給憑證:
//	        localhost 與 *.localhost(RFC 6761)、IPv4 127.0.0.0/8、IPv6 ::1(含 IPv4 對映的 127.x);不分大小寫、容忍中括號、
//	        連接埠與尾端的點;空字串、0.0.0.0、::、非本機的位址(含 IPv4 對映的非 127.x)一律不是。
//	        用在 Origin 檢查(mcp.IsLocalOrigin)、統一入口的環境判斷、本機守護服務的監聽位址(server.loopbackAddr)。
//
// STRICT 的名單永遠是 GENERAL 的子集(loopback_test.go 檢查)。
// 測試用的資料庫守門(core/storetest/testdb/guard.go)是另一件事(連到哪個資料庫都可能是本機),不在這裡。

import (
	"net"
	"strings"
)

// IsLoopbackHost STRICT:host(不含連接埠)是不是 localhost、127.0.0.1、::1(說明見檔頭)
func IsLoopbackHost(host string) bool {
	switch strings.ToLower(strings.Trim(host, "[]")) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// IsLoopbackGeneral GENERAL:host 可以帶中括號、連接埠(「localhost:8080」「[::1]:8080」)與尾端的點,是不是本機名稱或位址(說明見檔頭)
func IsLoopbackGeneral(host string) bool {
	h := host
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = hh
	} else if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	if h == "localhost" || (strings.HasSuffix(h, ".localhost") && len(h) > len(".localhost")) {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
