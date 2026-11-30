package model_test

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"testing"

	"omixor-core/model"
)

// web/src/featureFlags.ts 在還沒讀到功能清單時用自己寫死的保守預設,要和 features.go 一致。
// 注意:web/ 在 core 模組之外,只改 web 的話 go test 可能拿快取的結果,要確認時加 -count=1。

const webFlagsFile = "../../web/src/featureFlags.ts"

// webSet 讀 featureFlags.ts 裡 `const <name> = new Set<string>([ … ])` 的字串
func webSet(t *testing.T, src, name string) []string {
	t.Helper()
	m := regexp.MustCompile(`(?s)const ` + name + ` = new Set<string>\(\[(.*?)\]\)`).FindStringSubmatch(src)
	if m == nil {
		t.Fatalf("%s 找不到 %s(改了寫法就要一起改這個測試)", webFlagsFile, name)
	}
	var out []string
	for _, q := range regexp.MustCompile(`"([^"]*)"`).FindAllStringSubmatch(m[1], -1) {
		out = append(out, q[1])
	}
	slices.Sort(out)
	return out
}

func TestWebFeatureFlagsMatch(t *testing.T) {
	if _, err := os.Stat("../../web"); errors.Is(err, fs.ErrNotExist) {
		t.Skip("沒有 web/(只拿了 core 的原始碼),不比對 featureFlags.ts")
	}
	b, err := os.ReadFile(webFlagsFile)
	if err != nil {
		t.Fatal(err)
	}
	var experimental, required []string
	for _, f := range model.Features {
		if f.Experimental {
			experimental = append(experimental, f.Key)
		}
		if f.Required {
			required = append(required, f.Key)
		}
	}
	slices.Sort(experimental)
	if got := webSet(t, string(b), "EXPERIMENTAL_FALLBACK"); !slices.Equal(got, experimental) {
		t.Errorf("EXPERIMENTAL_FALLBACK 要等於 features.go 的實驗功能:\nweb:  %v\ncore: %v", got, experimental)
	}
	for _, k := range webSet(t, string(b), "ALWAYS_ON") {
		if !slices.Contains(required, k) {
			t.Errorf("ALWAYS_ON 的 %q 在 features.go 不是必要功能", k)
		}
	}
}
