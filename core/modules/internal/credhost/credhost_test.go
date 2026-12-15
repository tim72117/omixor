package credhost

import (
	"errors"
	"testing"
)

func TestSameOrigin(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"", "", true},
		{"https://a.example.com", "HTTPS://A.Example.com/", true},
		{"https://a.example.com", "https://a.example.com:443/sub", true},
		{"http://a.example.com:80", "http://a.example.com", true},
		{"https://a.example.com", "https://b.example.com", false},
		{"https://a.example.com", "http://a.example.com", false},
		{"https://a.example.com", "https://a.example.com:8443", false},
		{"https://a.example.com", "", false},
		{"", "https://a.example.com", false},
		{"not a url", "not a url", true},
		{"not a url", "https://a.example.com", false},
	} {
		if got := SameOrigin(c.a, c.b); got != c.same {
			t.Errorf("SameOrigin(%q, %q) = %v,要 %v", c.a, c.b, got, c.same)
		}
	}
}

// 存失敗就不能動憑證;存成功才刪,並回傳刪的結果
func TestSaveThenDrop(t *testing.T) {
	boom := errors.New("save failed")
	dropped := 0
	drop := func() (bool, error) { dropped++; return true, nil }

	if _, err := SaveThenDrop(func() error { return boom }, drop); !errors.Is(err, boom) || dropped != 0 {
		t.Fatalf("存失敗要回原錯誤且不刪憑證:err=%v dropped=%d", err, dropped)
	}
	if cleared, err := SaveThenDrop(func() error { return nil }, drop); err != nil || !cleared || dropped != 1 {
		t.Fatalf("存成功要刪一次:cleared=%v err=%v dropped=%d", cleared, err, dropped)
	}
}
