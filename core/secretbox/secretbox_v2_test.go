package secretbox

import (
	"errors"
	"strings"
	"testing"
)

const ctxA = "org:o1/kind:github/v1"

func mustSealWith(t *testing.T, b Box, plain, ctx string) string {
	t.Helper()
	s, err := b.SealWith([]byte(plain), ctx)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestV2RoundTripAndFormat(t *testing.T) {
	b := mustAES(t, key(1))
	for _, in := range []string{"", "ghp_secret", "含中文 : ::", strings.Repeat("x", 5000)} {
		s := mustSealWith(t, b, in, ctxA)
		if !strings.HasPrefix(s, "v2:"+KeyID(key(1))+":") || (in != "" && strings.Contains(s, in)) {
			t.Fatalf("格式不對或洩漏明文:%q", s)
		}
		if got, err := b.OpenWith(s, ctxA); err != nil || string(got) != in {
			t.Errorf("%q -> %q, %v", in, got, err)
		}
	}
	if mustSealWith(t, b, "x", ctxA) == mustSealWith(t, b, "x", ctxA) {
		t.Error("nonce 沒有每次重新產生")
	}
}

func TestV2WrongContextFails(t *testing.T) {
	b := mustAES(t, key(1))
	s := mustSealWith(t, b, "tok", ctxA)
	for _, c := range []string{"org:o2/kind:github/v1", "org:o1/kind:gitlab/v1", "org:o1/kind:github/v2", ""} {
		if _, err := b.OpenWith(s, c); !errors.Is(err, errAuth) {
			t.Errorf("context %q 應該解不開:%v", c, err)
		}
	}
}

func TestV2TamperAndKeyID(t *testing.T) {
	b := mustAES(t, key(1))
	s := mustSealWith(t, b, "tok", ctxA)
	// 改密文
	parts := strings.SplitN(s, ":", 3)
	body := []byte(parts[2])
	if body[10] == 'A' {
		body[10] = 'B'
	} else {
		body[10] = 'A'
	}
	if _, err := b.OpenWith(parts[0]+":"+parts[1]+":"+string(body), ctxA); err == nil {
		t.Error("改過的密文不該解得開")
	}
	// 改標頭的 keyid(換成另一把金鑰的 id):找不到金鑰或認證失敗
	other := mustAES(t, key(1), key(2))
	if _, err := other.OpenWith("v2:"+KeyID(key(2))+":"+parts[2], ctxA); err == nil {
		t.Error("改 keyid 不該解得開")
	}
	// 另一把金鑰解不開
	if _, err := mustAES(t, key(2)).OpenWith(s, ctxA); err == nil {
		t.Error("錯的金鑰不該解得開")
	}
}

func TestV2NoDowngradeAndV1Unchanged(t *testing.T) {
	b := mustAES(t, key(1))
	v1 := mustSeal(t, b, "legacy")
	v2 := mustSealWith(t, b, "tok", ctxA)
	if !strings.HasPrefix(v1, "v1:") {
		t.Fatalf("v1 格式變了:%q", v1)
	}
	if got, err := b.Open(v1); err != nil || string(got) != "legacy" {
		t.Errorf("v1 讀不回來:%q %v", got, err)
	}
	if _, err := b.OpenWith(v1, ctxA); err == nil { // v1 不能當 v2 讀(AAD 不同,也不接受)
		t.Error("OpenWith 不該接受 v1")
	}
	if _, err := b.OpenWith(mustSeal(t, NewPlain(), "p"), ctxA); err == nil {
		t.Error("OpenWith 不該接受 v0")
	}
	if _, err := b.Open(v2); err == nil { // 沒有 context 的 Open 打不開 v2
		t.Error("Open 不該打開 v2")
	}
	if _, err := NewPlain().Open(v2); err == nil {
		t.Error("明文箱子不該打開 v2")
	}
}

func TestV2NoKey(t *testing.T) {
	p := NewPlain()
	if _, err := p.SealWith([]byte("x"), ctxA); !errors.Is(err, ErrNoKey) {
		t.Errorf("沒有金鑰要 ErrNoKey:%v", err)
	}
	if _, err := p.OpenWith("v2:abcd:xxxx", ctxA); !errors.Is(err, ErrNoKey) {
		t.Errorf("%v", err)
	}
	if b, err := Keyed(cfgOf(nil)); b != nil || err != nil {
		t.Errorf("沒設金鑰 Keyed 要 (nil, nil):%v %v", b, err)
	}
	if b, err := Keyed(cfgOf(map[string]string{"OMIXOR_SECRET_KEY": "bad"})); b != nil || err == nil {
		t.Errorf("壞金鑰要錯誤:%v", err)
	}
}

func TestResealWith(t *testing.T) {
	oldBox := mustAES(t, key(1))
	s := mustSealWith(t, oldBox, "tok", ctxA)
	rot := mustAES(t, key(2), key(1))
	out, changed, err := ResealWith(rot, s, ctxA)
	if err != nil || !changed || !strings.HasPrefix(out, "v2:"+KeyID(key(2))+":") {
		t.Fatalf("%q %v %v", out, changed, err)
	}
	if got, err := mustAES(t, key(2)).OpenWith(out, ctxA); err != nil || string(got) != "tok" {
		t.Errorf("換金鑰後只用新金鑰也要讀得回來:%q %v", got, err)
	}
	if again, changed, err := ResealWith(rot, out, ctxA); err != nil || changed || again != out {
		t.Errorf("已是 active 不該再換:%v %v", changed, err)
	}
	if _, _, err := ResealWith(rot, s, "org:o2/kind:github/v1"); err == nil {
		t.Error("context 不對不該重新加密")
	}
	if _, _, err := ResealWith(rot, mustSeal(t, oldBox, "v1"), ctxA); err == nil {
		t.Error("ResealWith 不處理 v1")
	}
}
