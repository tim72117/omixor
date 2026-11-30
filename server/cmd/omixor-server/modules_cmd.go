package main

import (
	"context"
	"fmt"
	"os"

	"omixor-core/config"
	"omixor-core/store"
	"omixor-server"
)

// modules 子命令(列出編進來與脫離的模組、清除脫離模組的資料):
//
//	omixor-server modules list
//	omixor-server modules purge <id> --confirm
//
// 實作在 server.RunModulesCommand;最小發行組合也有(它不 import 任何模組)
func init() { subcommands["modules"] = runModules }

func runModules(args []string) int {
	cfg := config.MustLoad(config.Server)
	st, err := store.NewPG(cfg.Str(config.DatabaseURL))
	if err != nil {
		fmt.Fprintln(os.Stderr, "PostgreSQL:", cfg.Redact(err.Error()))
		return 2
	}
	defer st.Close()
	return server.RunModulesCommand(context.Background(), args, st, os.Stdout, os.Stderr)
}
