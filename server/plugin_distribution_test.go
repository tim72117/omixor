package server

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// importedPlugins 某個入口程式目錄裡所有 .go 檔 import 的外掛(omixor-core/modules/<id>),不管 build tag
func importedPlugins(t *testing.T, dir string) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
	var ids []string
	for _, f := range files {
		af, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range af.Imports {
			if p := strings.Trim(im.Path.Value, `"`); strings.HasPrefix(p, "omixor-core/modules/") {
				ids = append(ids, strings.TrimPrefix(p, "omixor-core/modules/"))
			}
		}
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

// 發行組合:雲端 server 不含 office(單行程外掛),本機含全部;兩者的清單變動要刻意改這個測試
func TestDistributionPluginLists(t *testing.T) {
	if got, want := importedPlugins(t, "cmd/omixor-server"), "facebook,integrations,jira,visitors,voice"; got != want {
		t.Fatalf("omixor-server:%s,預期 %s", got, want)
	}
	if got, want := importedPlugins(t, "cmd/omixor-local"), "facebook,integrations,jira,office,visitors,voice"; got != want {
		t.Fatalf("omixor-local:%s,預期 %s", got, want)
	}
}
