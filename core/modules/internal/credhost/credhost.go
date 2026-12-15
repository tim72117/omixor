// Package credhost 是「組織憑證跟著網站主機走」的共用規則:憑證是對某一台主機驗證過的,
// 組織把網址改到別台時要先刪掉,否則下一次讀取就會把舊 token 送到新主機。
package credhost

import (
	"errors"
	"net/url"
	"strings"

	"omixor-core/model"
	"omixor-core/orgcreds"
	"omixor-core/service"
	"omixor-core/store"
)

// SameOrigin 兩個網址是不是同一個 origin(scheme、主機、port)。大小寫、路徑、結尾斜線、預設 port 不算差別;
// 空字串只等於空字串,解析不出來的只等於一模一樣的字串
func SameOrigin(a, b string) bool {
	return origin(a) == origin(b)
}

func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return raw
	}
	scheme, port := strings.ToLower(u.Scheme), u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	return scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

// DropIfMoved 網址從 from 改到 to 換了主機,就刪掉組織的 kind 憑證(走 orgcreds:撤銷瀏覽器授權、記稽核);
// 回傳有沒有刪到。要在新網址存好之後呼叫(用 SaveThenDrop):先刪再存的話,存失敗會留下舊網址卻沒有 token
func DropIfMoved(s *service.Service, p *model.Principal, org, kind, from, to string) (bool, error) {
	if SameOrigin(from, to) {
		return false, nil
	}
	_, err := orgcreds.New(s).DeleteCredential(p, org, kind)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// SaveThenDrop 先存設定、存成功才刪憑證(drop 通常是 DropIfMoved):存失敗時憑證原封不動、設定也維持原樣,
// 不會留下「舊網址、沒有 token」。回傳 drop 的結果(有沒有刪到)
func SaveThenDrop(save func() error, drop func() (bool, error)) (bool, error) {
	if err := save(); err != nil {
		return false, err
	}
	return drop()
}
