package redact

import (
	"strings"
	"testing"
)

func TestSecretsMasks(t *testing.T) {
	for _, in := range []string{"Authorization: Bearer abc.def", "omx_abc123DEF", "postgres://u:p@h/db", "password=hunter2", "ghp_abcdefgh12345678", "Cookie: a=b", strings.Repeat("A", 40)} {
		if out := Secrets("x " + in + " y"); !strings.Contains(out, Masked) || strings.Contains(out, "hunter2") || strings.Contains(out, "abc123DEF") {
			t.Errorf("%q → %q 沒遮蔽", in, out)
		}
	}
	if out := Secrets("plain text oc_client ISS-12"); out != "plain text oc_client ISS-12" {
		t.Fatal(out)
	}
}

// 獨立的 git 物件 id(40 / 64 位小寫十六進位)保留,其他規則照遮;一般長字串仍被遮
func TestSecretsKeepGitIDs(t *testing.T) {
	sha1 := strings.Repeat("a1", 20)
	sha256 := strings.Repeat("b2", 32)
	in := "This reverts commit " + sha1 + ".\nparent: " + sha256 + "\npassword=hunter2 and " + strings.Repeat("Z", 45)
	out := SecretsKeepGitIDs(in)
	if !strings.Contains(out, sha1) || !strings.Contains(out, sha256) {
		t.Fatalf("git id 要保留:%q", out)
	}
	if strings.Contains(out, "hunter2") || strings.Contains(out, strings.Repeat("Z", 45)) {
		t.Fatalf("其他機密要遮:%q", out)
	}
	if out := Secrets(sha1); out != Masked {
		t.Fatalf("Secrets 本身行為不變(長字串遮蔽):%q", out)
	}
	if out := SecretsKeepGitIDs("x" + sha1 + "y"); strings.Contains(out, sha1) {
		t.Fatalf("黏在別的字元上的長字串不算 git id:%q", out)
	}
	if out := SecretsKeepGitIDs("no ids here"); out != "no ids here" {
		t.Fatal(out)
	}
}

func TestStripControlAndCap(t *testing.T) {
	if got := StripControl("a\x00b\x07c​d\r\ne\tf", true); got != "abcd\ne\tf" {
		t.Fatalf("%q", got)
	}
	if got := StripControl(" a \n b\t c ", false); got != "a b c" {
		t.Fatalf("%q", got)
	}
	if got := StripControl("ok\xffbad", false); got != "okbad" {
		t.Fatalf("%q", got)
	}
	if Cap("你好世界", 2) != "你好" || Cap("ab", 5) != "ab" {
		t.Fatal("cap")
	}
}

// 四種 omixor token 前綴(omx_ / omo_ / omr_ / omc_)都要遮;短的(不到 40 字元,不會被長字串規則順便擋到)也一樣
func TestSecretsMasksAllTokenPrefixes(t *testing.T) {
	for _, p := range []string{"omx_", "omo_", "omr_", "omc_"} {
		for _, body := range []string{
			"AbCdEfGh1234-_xyz",                           // 短
			"k3J9xQ2mZ7vB1nL8cT4wR6yU0pS5dF3hG9aE2iO7uXs", // RandID(32) 的長度(43 字元 base64url)
			"abc.def_ghi-123",                             // 含 . _ -
		} {
			tok := p + body
			out := Secrets("err: bad token " + tok + " (retry)")
			if strings.Contains(out, body) || !strings.Contains(out, Masked) {
				t.Errorf("%s 沒遮蔽:%q", tok, out)
			}
			if !strings.HasSuffix(out, " (retry)") {
				t.Errorf("%s 遮蔽範圍過大:%q", tok, out)
			}
		}
	}
}

// Path 逐段遮蔽:長路徑不會整個不見,像機密的片段照遮
func TestPath(t *testing.T) {
	long := "/srv/projects/customer-portal/services/billing/internal/app"
	if got := Path(long); got != long {
		t.Fatalf("一般路徑原樣:%q", got)
	}
	if got := Path("~/x/ghp_abcdefgh12345678/y"); got != "~/x/"+Masked+"/y" {
		t.Fatalf("機密片段要遮:%q", got)
	}
}

// 鍵名帶前後綴的機密(環境變數、camelCase、JSON、YAML)都要遮;名稱只是提到 token / key 的不遮
func TestSecretsKeyValuePrefixesAndSuffixes(t *testing.T) {
	const v = "hunter2xyz"
	for _, in := range []string{
		"DB_PASSWORD=%s", "STRIPE_SECRET_KEY=%s", "OMIXOR_LDAP_BIND_PASSWORD=%s", "dbPassword=%s", "PGPASSWORD=%s",
		"AWS_SECRET_ACCESS_KEY=%s", "SECRET_KEY_BASE=%s", "export GITHUB_TOKEN_PROD='%s'", "PASSWORD_2=%s", "MYSQL_PWD=%s",
		`{"db_password": "%s"}`, `{"clientSecret":"%s"}`, "db_password: %s", "  apiKey: '%s'", "APIKey=%s",
		"spring.datasource.password=%s", "--password=%s", "error: password=%s", "env=DB_PASSWORD=%s", "?a=1&access_token=%s&b=2", "x-auth: %s",
	} {
		in = strings.Replace(in, "%s", v, 1)
		if out := Secrets(in); strings.Contains(out, v) || !strings.Contains(out, Masked) {
			t.Errorf("%q → %q 沒遮蔽", in, out)
		}
	}
	for _, in := range []string{
		"token_count: 12", "max_tokens=100", `{"maxTokens": 4096, "tokenCount": 3}`, "input_tokens: 5", "primary_key=id", "cache_key: user:1",
		"password_min_length: 8", "TOKEN_TTL=3600", "secretName: web-tls", "PASSWORD_FILE=/run/pw", "author: alice", "oauth: enabled",
	} {
		if out := Secrets(in); out != in {
			t.Errorf("%q 不該遮蔽:%q", in, out)
		}
	}
	if got := Secrets(`{"db_password": "x y", "n": 1}`); got != `{"db_password": "`+Masked+`", "n": 1}` {
		t.Errorf("引號與其他欄位要保留:%q", got)
	}
}
