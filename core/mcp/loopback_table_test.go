package mcp

import "testing"

// IsLocalOrigin(GENERAL:Origin 標頭是不是本機網頁;統一後 *.localhost、127.0.0.0/8、尾端的點也算)與
// HostAllowed(Host 標頭白名單,刻意維持 STRICT 的舊規則)的判定表。origin 欄位是 "http://" + 欄位值。
func TestIsLocalOriginTable(t *testing.T) {
	for _, c := range []struct {
		host string
		want bool
	}{
		{"localhost", true}, {"LOCALHOST", true}, {"foo.localhost", true},
		{"127.0.0.1", true}, {"127.0.0.2", true}, {"127.255.255.255", true},
		{"[::1]", true}, {"::1", false}, {"0.0.0.0", false}, {"localhost.", true},
		{"127.example.com", false}, {"10.0.0.1", false}, {"", false},
		{"localhost:8080", true}, {"127.0.0.1:8080", true}, {"[::1]:8080", true},
	} {
		if got := IsLocalOrigin("http://" + c.host); got != c.want {
			t.Errorf("IsLocalOrigin(http://%s) = %v, want %v", c.host, got, c.want)
		}
	}
	if IsLocalOrigin("null") || IsLocalOrigin("") {
		t.Error("null / 空的 Origin 不是本機")
	}
}

func TestHostAllowedStrictTable(t *testing.T) {
	for _, c := range []struct {
		host string
		want bool
	}{
		{"localhost", true}, {"LOCALHOST", true}, {"foo.localhost", false},
		{"127.0.0.1", true}, {"127.0.0.2", false}, {"127.255.255.255", false},
		{"[::1]", true}, {"::1", true}, {"0.0.0.0", false}, {"localhost.", true},
		{"127.example.com", false}, {"10.0.0.1", false}, {"", false},
		{"localhost:8080", true}, {"127.0.0.1:8080", true}, {"[::1]:8080", true},
	} {
		if got := HostAllowed(c.host, ""); got != c.want {
			t.Errorf("HostAllowed(%q) = %v, want %v", c.host, got, c.want)
		}
	}
}
