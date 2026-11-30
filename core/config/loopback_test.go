package config

import "testing"

// IsLoopbackHost(STRICT)的判定表:這是「要不要信任這個用戶端 / 網址可以用 http」的閘門(OMIXOR_PUBLIC_URL、MCP 網址、GitLab 設定),
// 所以只認 localhost、127.0.0.1、::1(不分大小寫、容忍中括號)。任何放寬都要先改這張表並說明理由。
func TestIsLoopbackHostStrictTable(t *testing.T) {
	for _, c := range []struct {
		host string
		want bool
	}{
		{"localhost", true}, {"LOCALHOST", true}, {"foo.localhost", false},
		{"127.0.0.1", true}, {"127.0.0.2", false}, {"127.255.255.255", false},
		{"[::1]", true}, {"::1", true}, {"0.0.0.0", false}, {"localhost.", false},
		{"127.example.com", false}, {"10.0.0.1", false}, {"", false},
		{"localhost:8080", false}, {"127.0.0.1:8080", false}, {"[::1]:8080", false},
	} {
		if got := IsLoopbackHost(c.host); got != c.want {
			t.Errorf("IsLoopbackHost(%q) = %v, want %v", c.host, got, c.want)
		}
	}
}

var generalTable = []struct {
	host string
	want bool
}{
	{"localhost", true}, {"LOCALHOST", true}, {"foo.localhost", true},
	{"127.0.0.1", true}, {"127.0.0.2", true}, {"127.255.255.255", true},
	{"[::1]", true}, {"::1", true}, {"0.0.0.0", false}, {"localhost.", true},
	{"127.example.com", false}, {"10.0.0.1", false}, {"", false},
	{"localhost:8080", true}, {"127.0.0.1:8080", true}, {"[::1]:8080", true},
	{".localhost", false}, {"::", false}, {"[::]:80", false}, {"::ffff:127.0.0.1", true}, {"::ffff:10.0.0.1", false},
	{"localhost..", false}, {"127.0.0.1.", true}, {"localhost.evil.com", false}, {"notlocalhost", false}, {" localhost", false},
}

// IsLoopbackGeneral(GENERAL)的判定表:localhost、*.localhost、127.0.0.0/8、::1;容忍大小寫、中括號、連接埠、尾端的點
func TestIsLoopbackGeneralTable(t *testing.T) {
	for _, c := range generalTable {
		if got := IsLoopbackGeneral(c.host); got != c.want {
			t.Errorf("IsLoopbackGeneral(%q) = %v, want %v", c.host, got, c.want)
		}
	}
}

// STRICT 的名單是 GENERAL 的子集:凡是 STRICT 信任的,GENERAL 都認得(反過來不成立)
func TestStrictIsSubsetOfGeneral(t *testing.T) {
	for _, h := range []string{"localhost", "LOCALHOST", "127.0.0.1", "::1", "[::1]"} {
		if !IsLoopbackHost(h) || !IsLoopbackGeneral(h) {
			t.Errorf("%q 兩種規則都該認得", h)
		}
	}
	for _, c := range generalTable {
		if IsLoopbackHost(c.host) && !IsLoopbackGeneral(c.host) {
			t.Errorf("%q:STRICT 認得但 GENERAL 不認得", c.host)
		}
	}
}
