package integrations

import (
	"strings"

	"omixor-core/redact"
)

// job log 的共用流程(GitHub 與 GitLab):取最後幾行 → 平台自己的清理 → 遮蔽 secret 與常見機密格式。
// 各平台的清理不同(GitHub 去控制字元;GitLab 去 ANSI、section 標記與 \r 進度列),所以清理留在各自的 reader。

// clampOr 把 n 限制在 [lo, hi];n ≤ 0(沒給)用 def
func clampOr(n, def, lo, hi int) int {
	if n <= 0 {
		return def
	}
	return min(hi, max(lo, n))
}

// tailLines 最後 n 行(先去掉結尾的換行);log 可能很大,所以要先取尾巴再做昂貴的清理
func tailLines(text string, n int) string {
	all := strings.Split(strings.TrimRight(text, "\r\n"), "\n")
	if len(all) > n {
		all = all[len(all)-n:]
	}
	return strings.Join(all, "\n")
}

// maskLog 遮蔽這個組織的 token 本身與常見機密格式(保留 git 的 commit id)
func maskLog(s, secret string) string {
	if secret != "" {
		s = strings.ReplaceAll(s, secret, redact.Masked)
	}
	return redact.SecretsKeepGitIDs(s)
}
