package oauth

import (
	"strings"
	"testing"
)

// scrub 對四種 token 前綴都要遮(含 omx_),並維持 300 字元上限與 []string 前 10 筆
func TestScrubMasksAllTokenPrefixes(t *testing.T) {
	for _, p := range []string{"omx_", "omo_", "omr_", "omc_"} {
		tok := p + "AbCdEfGh1234-_xyz"
		if got := scrub("grant " + tok + " ok").(string); strings.Contains(got, "AbCdEfGh") {
			t.Errorf("%s 外洩:%q", p, got)
		}
		if got := scrub([]string{tok}).([]string); strings.Contains(got[0], "AbCdEfGh") {
			t.Errorf("%s []string 外洩:%q", p, got)
		}
	}
	if got := scrub(strings.Repeat("a b ", 200)).(string); len([]rune(got)) != 300 {
		t.Errorf("長度上限 %d", len([]rune(got)))
	}
	if got := scrub(make([]string, 20)).([]string); len(got) != 10 {
		t.Errorf("筆數上限 %d", len(got))
	}
}
