package docsgen

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"omixor-core/config"
)

// docs/configuration.md 由設定定義(內建 + 外掛登記)產生;定義改了、文件沒重產,這個測試就失敗。
// 重產:UPDATE_CONFIG_DOC=1 go test ./docsgen -run TestDocFresh(在 core/ 底下)
func TestDocFresh(t *testing.T) {
	path := filepath.Join("..", "..", "docs", "configuration.md")
	want := config.Markdown()
	if os.Getenv("UPDATE_CONFIG_DOC") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("讀不到 %s(%v)。請執行 UPDATE_CONFIG_DOC=1 go test ./docsgen -run TestDocFresh 產生", path, err)
	}
	if got := strings.ReplaceAll(string(b), "\r\n", "\n"); got != want {
		t.Fatalf("%s 與設定定義不一致。請執行 UPDATE_CONFIG_DOC=1 go test ./docsgen -run TestDocFresh 重新產生", path)
	}
}

// 有呼叫 config.Register / RegisterRule 的套件一定要在 imports.go blank import,否則文件少列那些變數
func TestRegisteredPackagesImported(t *testing.T) {
	imported := importedPaths(t)
	var missing []string
	err := filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		if rel, _ := filepath.Rel("..", p); strings.HasPrefix(rel, "config"+string(filepath.Separator)) || strings.HasPrefix(rel, "docsgen"+string(filepath.Separator)) {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if err != nil {
			return err
		}
		if !callsRegister(f) {
			return nil
		}
		rel, _ := filepath.Rel("..", filepath.Dir(p))
		pkg := "omixor-core/" + filepath.ToSlash(rel)
		if !imported[pkg] {
			missing = append(missing, pkg)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range missing {
		t.Errorf("%s 有 config.Register,但沒在 core/docsgen/imports.go blank import", m)
	}
}

func callsRegister(f *ast.File) bool {
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "config" && (sel.Sel.Name == "Register" || sel.Sel.Name == "RegisterRule") {
				found = true
			}
		}
		return !found
	})
	return found
}

func importedPaths(t *testing.T) map[string]bool {
	f, err := parser.ParseFile(token.NewFileSet(), "imports.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]bool{}
	for _, im := range f.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		m[p] = true
	}
	return m
}
