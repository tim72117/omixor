// Package redact 遮蔽看起來像機密的片段(token、密碼、連線網址、Authorization 標頭…)。
// 給 MCP 的 report_problem 與 service 的 commits 回報共用(service 不能 import mcp,所以放在這個小套件)。
package redact

import (
	"regexp"
	"strings"
	"unicode"

	"omixor-core/model"
)

// Masked 被遮蔽的片段換成這個字串
const Masked = "[masked]"

var (
	reAuthHeader = regexp.MustCompile(`(?i)\bauthorization\s*:[^\r\n]*`)
	reBearer     = regexp.MustCompile(`(?i)\bbearer\s+[^\s"'<>]+`)
	reDBURL      = regexp.MustCompile(`(?i)\b(?:postgres(?:ql)?|mysql|mariadb|mongodb(?:\+srv)?|redis|amqp)://[^\s"'<>]+`)
	reOmxToken   = tokenRegexp(model.SecretTokenPrefixes)
	reCookie     = regexp.MustCompile(`(?i)\b(set-cookie|cookie)\s*:[^\r\n]*`)
	rePrefixTok  = regexp.MustCompile(`\b(?:eyJ[A-Za-z0-9_\-]{5,}\.[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}|(?:gh[pous]_|github_pat_|sk_live_|sk_test_)[A-Za-z0-9_]{8,}|sk-[A-Za-z0-9_\-]{16,}|AKIA[0-9A-Z]{16}|AIza[A-Za-z0-9_\-]{35}|xox[abprs]-[A-Za-z0-9\-]{8,})`)
	reLongBlob   = regexp.MustCompile(`[A-Za-z0-9+/=_\-]{40,}`)
	// reGitOID 獨立的 40 或 64 位小寫十六進位字串(git 物件 id:sha-1、sha-256),前後不是字母數字
	reGitOID = regexp.MustCompile(`(?:^|[^A-Za-z0-9+/=_\-])([0-9a-f]{40}|[0-9a-f]{64})(?:$|[^A-Za-z0-9+/=_\-])`)
)

// tokenRegexp 由 token 前綴清單(omx_ / omo_ / omr_ / omc_)組出遮蔽用的正規式
func tokenRegexp(prefixes []string) *regexp.Regexp {
	q := make([]string, len(prefixes))
	for i, p := range prefixes {
		q[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile(`\b(?:` + strings.Join(q, "|") + `)[A-Za-z0-9_\-.]+`)
}

// rePEM 整段 PEM 區塊(私鑰、憑證);沒有結尾標記(被截斷)就遮到最後
var rePEM = regexp.MustCompile(`-----BEGIN [A-Z ]+-----[\s\S]*?(?:-----END [A-Z ]+-----|$)`)

// reSecretEnvName 名稱像金鑰的環境變數
var reSecretEnvName = regexp.MustCompile(`(?i)(KEY|TOKEN|SECRET|PASSWORD|PASSWD|CREDENTIAL)`)

// EnvValues 環境變數(os.Environ 的格式)裡名稱像金鑰、至少 8 字的值:這些值沒有固定樣式,只能照值遮。
// 給在使用者電腦上跑子行程的程式用(voice-agent、runner)
func EnvValues(env []string) []string {
	var out []string
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && len(v) >= 8 && reSecretEnvName.MatchString(k) {
			out = append(out, v)
		}
	}
	return out
}

// Secrets 遮蔽看起來像機密的片段:整段 PEM 區塊、Authorization 標頭整行、Bearer <...>、資料庫連線網址(postgres:// 等)、omx_ / omo_ / omr_ / omc_ 開頭的 token(前綴清單在 model.SecretTokenPrefixes)、
// Cookie / Set-Cookie 標頭整行、password / token / secret 等 key=value(鍵名可帶前後綴;只遮值,保留 key;見 keyvalue.go)、常見 token 前綴(ghp_、sk-、AKIA、AIza、xox、JWT 等)、
// 40 字元以上的 base64 / 十六進位長字串。oc_ 開頭的 client id 保留
func Secrets(s string) string {
	s = rePEM.ReplaceAllString(s, Masked)
	s = reAuthHeader.ReplaceAllString(s, "Authorization: "+Masked)
	s = reBearer.ReplaceAllString(s, "Bearer "+Masked)
	s = reDBURL.ReplaceAllString(s, Masked)
	s = reOmxToken.ReplaceAllString(s, Masked)
	s = reCookie.ReplaceAllString(s, "${1}: "+Masked)
	s = maskKeyValues(s)
	s = rePrefixTok.ReplaceAllString(s, Masked)
	s = reLongBlob.ReplaceAllString(s, Masked)
	return s
}

// SecretsKeepGitIDs 同 Secrets,但獨立出現的 git 物件 id(40 或 64 位小寫十六進位,例如 "This reverts commit <sha>")原樣保留,
// 不會被「40 字元以上長字串」規則遮掉。其餘規則完全一樣(key=value、token 前綴、Authorization 等照遮)
func SecretsKeepGitIDs(s string) string {
	var held []string
	var b strings.Builder
	last := 0
	for _, m := range reGitOID.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(s[last:m[2]])
		b.WriteString("\x00" + string(rune('A'+len(held)%26)) + itoa(len(held)) + "\x00")
		held = append(held, s[m[2]:m[3]])
		last = m[3]
	}
	if len(held) == 0 {
		return Secrets(s)
	}
	b.WriteString(s[last:])
	out := Secrets(b.String())
	for i, h := range held {
		out = strings.Replace(out, "\x00"+string(rune('A'+i%26))+itoa(i)+"\x00", h, 1)
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for ; n > 0; n /= 10 {
		d = append([]byte{byte('0' + n%10)}, d...)
	}
	return string(d)
}

// Path 檔案路徑裡像機密的部分:逐段遮蔽(整串套 Secrets 的話,長路徑會被「40 字元以上長字串」規則整個遮掉)
func Path(p string) string {
	parts := strings.Split(StripControl(p, false), "/")
	for i, seg := range parts {
		parts[i] = Secrets(seg)
	}
	return strings.Join(parts, "/")
}

// StripControl 移除控制字元與無效 UTF-8;multiline = true 時保留換行與 tab(\r 去掉),否則所有空白(含換行)壓成單一空格。
// 單一欄位原文超過 100000 位元組先截斷再處理(避免巨大輸入)
func StripControl(s string, multiline bool) string {
	const rawMax = 100000
	if len(s) > rawMax {
		s = s[:rawMax]
	}
	s = strings.ToValidUTF8(s, "")
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			if multiline {
				b.WriteRune(r)
			} else {
				b.WriteRune(' ')
			}
		case unicode.IsControl(r) || r == '\u00a0' || r == '\u200b' || r == '\ufeff':
			// 丟掉
		default:
			b.WriteRune(r)
		}
	}
	out := b.String()
	if !multiline {
		out = strings.Join(strings.Fields(out), " ")
	}
	return strings.TrimSpace(out)
}

// Cap 限制長度(以字元計)
func Cap(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n]))
	}
	return s
}
