package main

import (
	"context"
	"fmt"
	"os"

	"omixor-core/config"
	"omixor-core/store"
	"omixor-server"
)

// import-console 子命令:把舊 console 存下的資料匯入這台 server(用法見 server.ImportConsoleUsage,實作在 server/importconsole.go)
func init() { subcommands["import-console"] = runImportConsole }

func runImportConsole(args []string) int {
	cfg := config.MustLoad(config.Server)
	st, err := store.NewPG(cfg.Str(config.DatabaseURL))
	if err != nil {
		fmt.Fprintln(os.Stderr, "PostgreSQL:", cfg.Redact(err.Error()))
		return 2
	}
	defer st.Close()
	return server.RunImportConsoleCommand(context.Background(), args, cfg, st, os.Stdout, os.Stderr)
}
