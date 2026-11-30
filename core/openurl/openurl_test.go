package openurl

import (
	"strings"
	"testing"
)

func TestCommandFor(t *testing.T) {
	const u = "https://x.test/a?b=1&c=2"
	for goos, want := range map[string]string{
		"darwin":  "open " + u,
		"windows": "rundll32 url.dll,FileProtocolHandler " + u,
		"linux":   "xdg-open " + u,
	} {
		if got := strings.Join(commandFor(goos, u).Args, " "); got != want {
			t.Errorf("%s:%q,要 %q", goos, got, want)
		}
	}
}
