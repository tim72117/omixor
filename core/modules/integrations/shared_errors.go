package integrations

import (
	"net/http"
	"omixor-core/egress"
	"strings"

	"omixor-core/service"
)

// upstreamStatusError 上游非 2xx 對外的錯誤(GitHub、GitLab 共用):404 與 429 照轉,
// 其他(含 401/403 憑證被拒)都是上游的問題,回 502,不要讓畫面以為使用者登出;文字用 egress 的固定句子
func upstreamStatusError(platform string, status int) error {
	code := http.StatusBadGateway
	if status == http.StatusNotFound || status == http.StatusTooManyRequests {
		code = status
	}
	return service.Fail(code, "%s", egress.StatusError(platform, status).Error())
}

// pickTracked 在組織追蹤清單裡找 key(不分大小寫),回清單裡的寫法
func pickTracked(tracked []string, key string) (string, bool) {
	for _, t := range tracked {
		if strings.EqualFold(t, key) {
			return t, true
		}
	}
	return "", false
}
