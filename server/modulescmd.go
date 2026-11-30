package server

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"omixor-core/module"
	"omixor-core/store"
)

// ModulesUsage omixor-server modules 子命令的用法
const ModulesUsage = `usage:
  omixor-server modules list
  omixor-server modules purge <id> --confirm`

// RunModulesCommand omixor-server modules 的實作(st 由呼叫端開好、結束後自己關)。
//
//	list             這個執行檔編進來的模組(含資料庫已套用的遷移數與資料表),以及脫離的模組
//	                 (資料庫還留著它的遷移記錄與資料表、但這個執行檔沒編進去)
//	purge <id>       永久刪除脫離模組的資料表與遷移記錄;不加 --confirm 只列出會刪什麼並拒絕;編進來的模組一律拒絕
//
// 結束碼:0 成功、1 執行失敗、2 用法錯誤或被拒絕。輸出給操作者看,一律英文
func RunModulesCommand(ctx context.Context, args []string, st *store.PG, out, errw io.Writer) int {
	st.SetActiveModules(module.IDs()) // 不跑遷移的指令自己登記啟用中的模組,脫離偵測與 purge 才有依據
	switch {
	case len(args) == 1 && args[0] == "list":
		return listModules(ctx, st, out, errw)
	case len(args) >= 2 && args[0] == "purge":
		return purgeModule(ctx, args[1:], st, out, errw)
	}
	fmt.Fprintln(errw, ModulesUsage)
	return 2
}

func listModules(ctx context.Context, st *store.PG, out, errw io.Writer) int {
	ledger, err := st.DetachedModules(ctx, nil) // active 給空 = 記錄表的全部模組
	if err != nil {
		fmt.Fprintln(errw, "failed to read the module ledger:", err)
		return 1
	}
	byID := map[string]store.DetachedModule{}
	for _, d := range ledger {
		byID[d.Module] = d
	}
	fmt.Fprintln(out, "compiled-in modules:")
	if len(module.All()) == 0 {
		fmt.Fprintln(out, "  (none)")
	}
	for _, m := range module.All() {
		declared := 0
		for _, mm := range module.Migrations() {
			if mm.Module == m.ID {
				declared = len(mm.Migrations)
			}
		}
		fmt.Fprintf(out, "  %s: %d of %d migrations applied%s\n", m.ID, byID[m.ID].Migrations, declared, tablesSuffix(byID[m.ID].Tables))
	}
	fmt.Fprintln(out, "detached modules (data still in the database, module not compiled in):")
	n := 0
	for _, d := range ledger {
		if module.Has(d.Module) {
			continue
		}
		n++
		fmt.Fprintf(out, "  %s: %d migrations, last applied %s%s\n", d.Module, d.Migrations, d.LastAppliedAt.UTC().Format("2006-01-02 15:04 UTC"), tablesSuffix(d.Tables))
	}
	if n == 0 {
		fmt.Fprintln(out, "  (none)")
	} else {
		fmt.Fprintln(out, "to delete a detached module's data permanently: omixor-server modules purge <id> --confirm")
	}
	return 0
}

func tablesSuffix(tables []string) string {
	if len(tables) == 0 {
		return ""
	}
	return " (tables: " + strings.Join(tables, ", ") + ")"
}

func purgeModule(ctx context.Context, args []string, st *store.PG, out, errw io.Writer) int {
	confirm := slices.Contains(args, "--confirm")
	args = slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "--confirm" })
	if len(args) != 1 {
		fmt.Fprintln(errw, ModulesUsage)
		return 2
	}
	id := args[0]
	if module.Has(id) {
		fmt.Fprintf(errw, "module %q is compiled into this build and in use; refusing to purge it\n", id)
		return 2
	}
	det, err := st.DetachedModules(ctx, module.IDs())
	if err != nil {
		fmt.Fprintln(errw, "failed to read the module ledger:", err)
		return 1
	}
	i := slices.IndexFunc(det, func(d store.DetachedModule) bool { return d.Module == id })
	if i < 0 {
		fmt.Fprintf(errw, "no detached module %q in the database; run `omixor-server modules list`\n", id)
		return 2
	}
	d := det[i]
	fmt.Fprintf(out, "module %q: %d migration records and tables [%s] would be dropped permanently (cannot be undone)\n", id, d.Migrations, strings.Join(d.Tables, ", "))
	if !confirm {
		fmt.Fprintln(errw, "refusing without --confirm")
		return 2
	}
	if err := st.PurgeModule(ctx, id, true); err != nil {
		fmt.Fprintln(errw, "purge failed:", err)
		return 1
	}
	fmt.Fprintf(out, "purged module %q\n", id)
	return 0
}
