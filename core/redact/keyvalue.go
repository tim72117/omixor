package redact

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// key=value 的遮蔽。鍵名可以帶前後綴(DB_PASSWORD、dbPassword、STRIPE_SECRET_KEY、"db_password": "x"),
// 所以先找出所有「名稱 + : 或 =」,再依名稱拆出的字判斷是不是機密;token_count、max_tokens、primary_key 這類不算。

var (
	reKeySep = regexp.MustCompile(`([A-Za-z0-9_\-]+)["']?[ \t]*[:=][ \t]*`)
	reValue  = regexp.MustCompile(`^(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s&"',;]+)`)
)

var (
	// secretEndings 名稱裡的字以這些結尾就是機密(涵蓋黏在一起的 PGPASSWORD、authtoken、apikey)
	secretEndings = []string{"password", "passwd", "secret", "token", "apikey", "secretkey", "privatekey", "accesskey"}
	// keyKinds 「<這些> key」才是機密(單獨的 key、primary_key、cache_key 不算)
	keyKinds = []string{"api", "private", "secret", "access", "signing", "encryption", "master", "client", "app", "auth"}
	// weakNames 太常見的字:只有整個名稱就是它(或 x-auth 這種 - 前綴)才算
	weakNames = []string{"auth", "session", "sessionid", "signature"}
	// qualifiers 可以接在機密名稱後面、不改變意思的字(SECRET_KEY_BASE、TOKEN_PROD、password_hash)
	qualifiers = []string{"base", "base64", "b64", "hex", "raw", "plain", "plaintext", "value", "val", "hash", "prod", "production", "dev", "staging", "test", "live", "old", "new"}
)

// maskKeyValues 把機密名稱後面的值換成 Masked(保留名稱與引號)
func maskKeyValues(s string) string {
	var b strings.Builder
	last := 0
	for _, m := range reKeySep.FindAllStringSubmatchIndex(s, -1) {
		start := m[1]
		if start < last || !secretName(s[m[2]:m[3]]) {
			continue
		}
		v := reValue.FindString(s[start:])
		if v == "" {
			continue
		}
		q := ""
		if v[0] == '"' || v[0] == '\'' {
			q = v[:1]
		}
		b.WriteString(s[last:start])
		b.WriteString(q + Masked + q)
		last = start + len(v)
	}
	b.WriteString(s[last:])
	return b.String()
}

// secretName 這個名稱的值是不是機密
func secretName(name string) bool {
	lower := strings.ToLower(strings.TrimLeft(name, "-"))
	for _, w := range weakNames {
		if lower == w || strings.HasSuffix(lower, "-"+w) {
			return true
		}
	}
	words := nameWords(name)
	for len(words) > 1 && isQualifier(words[len(words)-1]) {
		words = words[:len(words)-1]
	}
	n := len(words)
	if n == 0 {
		return false
	}
	end := words[n-1]
	if end == "pwd" || end == "key" && n > 1 && slices.Contains(keyKinds, words[n-2]) {
		return true
	}
	return slices.ContainsFunc(secretEndings, func(e string) bool { return strings.HasSuffix(end, e) })
}

func isQualifier(w string) bool {
	return slices.Contains(qualifiers, w) || strings.Trim(w, "0123456789") == ""
}

// nameWords 依 _、-、大小寫交界拆字並轉小寫:dbPassword → db password、APIKey → api key
func nameWords(name string) []string {
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	r := []rune(name)
	for i, c := range r {
		if c == '_' || c == '-' {
			flush()
			continue
		}
		if i > 0 && unicode.IsUpper(c) && (unicode.IsLower(r[i-1]) || unicode.IsUpper(r[i-1]) && i+1 < len(r) && unicode.IsLower(r[i+1])) {
			flush()
		}
		cur = append(cur, c)
	}
	flush()
	return words
}
