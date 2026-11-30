package integrations

import "testing"

func TestSharedLogHelpers(t *testing.T) {
	if got := tailLines("a\r\nb\nc\n\n", 2); got != "b\nc" {
		t.Fatalf("%q", got)
	}
	if got := tailLines("only", 5); got != "only" {
		t.Fatalf("%q", got)
	}
	if got := maskLog("x tok-123 y", "tok-123"); got != "x [masked] y" {
		t.Fatalf("%q", got)
	}
	if got := maskLog("plain", ""); got != "plain" {
		t.Fatalf("%q", got)
	}
	for _, c := range []struct{ n, want int }{{0, 7}, {-1, 7}, {1, 3}, {5, 5}, {99, 9}} {
		if got := clampOr(c.n, 7, 3, 9); got != c.want {
			t.Fatalf("clampOr(%d)=%d want %d", c.n, got, c.want)
		}
	}
}
