package main

import (
	"fmt"
	"os"

	"omixor-core/config"
	"omixor-core/orgcreds"
	"omixor-core/secretbox"
	"omixor-core/service"
	"omixor-core/store"
)

// secrets 子命令:
//
//	omixor-server secrets reseal
//
// 金鑰輪替的做法:把新金鑰設成 OMIXOR_SECRET_KEY、舊金鑰放進 OMIXOR_SECRET_KEYS_OLD(伺服器兩把都讀得到),
// 跑一次 reseal 把所有組織憑證(與網頁存的 LDAP 服務帳號密碼)換成新金鑰,確認沒有失敗後,才把舊金鑰從 OMIXOR_SECRET_KEYS_OLD 拿掉。
// 不看憑證種類有沒有登記(核心的 orgcreds 處理所有列,最小發行版也有這個命令)。不印任何憑證與金鑰;失敗只列「組織/種類」。結束碼:0 全部成功(或沒有要換的)、1 有失敗、2 用法或設定錯誤。
func init() { subcommands["secrets"] = runSecrets }

func runSecrets(args []string) int {
	if len(args) != 1 || args[0] != "reseal" {
		fmt.Fprintln(os.Stderr, "usage: omixor-server secrets reseal")
		return 2
	}
	cfg := config.MustLoad(config.Server)
	box, err := secretbox.Keyed(cfg)
	if err != nil || box == nil {
		fmt.Fprintln(os.Stderr, "OMIXOR_SECRET_KEY must be set (and valid) to reseal credentials")
		return 2
	}
	st, err := store.NewPG(cfg.Str(config.DatabaseURL))
	if err != nil {
		fmt.Fprintln(os.Stderr, "PostgreSQL:", cfg.Redact(err.Error()))
		return 2
	}
	defer st.Close()
	stats, err := orgcreds.ResealSecrets(st, box)
	if err != nil {
		fmt.Fprintln(os.Stderr, "reseal failed:", cfg.Redact(err.Error()))
		return 2
	}
	fmt.Printf("credentials: %d total, %d resealed with the current key, %d failed\n", stats.Total, stats.Resealed, len(stats.Failed))
	for _, f := range stats.Failed {
		fmt.Printf("  failed: %s (is the old key still in OMIXOR_SECRET_KEYS_OLD?)\n", f)
	}
	failed := len(stats.Failed) > 0
	found, changed, err := service.ResealLDAPPassword(st, box)
	switch {
	case err != nil:
		failed = true
		fmt.Println("LDAP bind password: failed (is the old key still in OMIXOR_SECRET_KEYS_OLD?)")
	case changed:
		fmt.Println("LDAP bind password: resealed with the current key")
	case found:
		fmt.Println("LDAP bind password: already uses the current key")
	}
	if failed {
		return 1
	}
	return 0
}
