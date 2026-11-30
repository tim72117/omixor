package rnd

import (
	"regexp"
	"testing"
)

func TestURLSafe(t *testing.T) {
	re := regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		s, err := URLSafe(32)
		if err != nil {
			t.Fatal(err)
		}
		if len(s) != 43 || !re.MatchString(s) || seen[s] {
			t.Fatalf("bad or duplicate value %q", s)
		}
		seen[s] = true
	}
}
