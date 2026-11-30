package server

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"strings"

	"omixor-core/config"
	"omixor-core/consoleimport"
	"omixor-core/consoleimport/importer"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/secretbox"
	"omixor-core/service"
	"omixor-core/store"
)

// ImportConsoleUsage omixor-server import-console 的用法
const ImportConsoleUsage = `usage:
  omixor-server import-console -as <email> (-from-db | -from-dir <folder>) [-dry-run] [-org <org>] [-voice-org <org>]

Imports data stored by the old omixor console into this server (the database in OMIXOR_DATABASE_URL).
Run it with -dry-run first. It can be run again: items already imported and settings already saved are left alone.
The source is only read.
Import the virtual agents and issues first (omixor agents import / omixor issues import): the organization
chain and the message channels refer to them, and are not imported again once the organization has them.

  -as <email>        existing server user to import as; must be an admin of the organizations
                     (a server admin keeps the original authors of the records)
  -from-db           the console used a database: read its omixor_documents and omixor_files tables
                     from the same database
  -from-dir <folder> the console used files: its data folder (on macOS
                     ~/Library/Application Support/omixor-console, or wherever the console's
                     OMIXOR_CONSOLE_DATA_DIR pointed)
  -dry-run           only report what would happen
  -org <org>         only this organization
  -voice-org <org>   organization that receives the narration jobs and settings (the console kept one set
                     for the whole installation); without it they are not imported`

type importConsoleArgs struct {
	as, fromDir string
	fromDB      bool
	opt         importer.Options
}

func parseImportConsoleArgs(args []string) (importConsoleArgs, error) {
	var a importConsoleArgs
	fs := flag.NewFlagSet("import-console", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&a.as, "as", "", "")
	fs.StringVar(&a.fromDir, "from-dir", "", "")
	fs.BoolVar(&a.fromDB, "from-db", false, "")
	fs.BoolVar(&a.opt.DryRun, "dry-run", false, "")
	fs.StringVar(&a.opt.Org, "org", "", "")
	fs.StringVar(&a.opt.VoiceOrg, "voice-org", "", "")
	if err := fs.Parse(args); err != nil {
		return a, err
	}
	switch {
	case fs.NArg() > 0:
		return a, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	case strings.TrimSpace(a.as) == "":
		return a, errors.New("-as <email> is required")
	case a.fromDB == (a.fromDir != ""):
		return a, errors.New("give exactly one of -from-db or -from-dir")
	}
	return a, nil
}

// RunImportConsoleCommand omixor-server import-console 的實作(st 由呼叫端開好、結束後自己關)。
// 試跑不寫匯入的資料,但和啟動伺服器一樣會先套用資料庫遷移。
// 結束碼:0 完成(有略過的項目也是 0,看報告)、1 執行失敗、2 用法錯誤。輸出給操作者看,一律英文
func RunImportConsoleCommand(ctx context.Context, args []string, cfg *config.Config, st *store.PG, out, errw io.Writer) int {
	a, err := parseImportConsoleArgs(args)
	if err != nil {
		fmt.Fprintf(errw, "%v\n%s\n", err, ImportConsoleUsage)
		return 2
	}
	if err := importConsole(ctx, a, cfg, st, out); err != nil {
		fmt.Fprintln(errw, "import failed:", cfg.Redact(err.Error()))
		return 1
	}
	return 0
}

func importConsole(ctx context.Context, a importConsoleArgs, cfg *config.Config, st *store.PG, out io.Writer) error {
	if err := module.ConfigureAll(cfg); err != nil { // 模組的匯入要照維運設定檢查(例如 OMIXOR_GCP_PROJECTS)
		return err
	}
	if err := module.Migrate(ctx, st, log.Printf); err != nil {
		return err
	}
	box, err := secretbox.Keyed(cfg) // 只用來認得組織已經存了哪種憑證;匯入不寫任何憑證
	if err != nil {
		return err
	}
	svc := &service.Service{Store: st, Secrets: box}
	p, err := operator(svc, a.as)
	if err != nil {
		return err
	}
	db := st.ModuleDB()
	var data *consoleimport.Data
	if a.fromDB {
		data, err = consoleimport.LoadDB(ctx, db)
	} else {
		data, err = consoleimport.LoadDir(a.fromDir)
	}
	if err != nil {
		return err
	}
	if data.Empty() {
		return errors.New("no old console data found in this source")
	}
	rep, err := importer.Import(ctx, svc, db, p, data, a.opt)
	rep.Write(out) // 中途失敗也要讓操作者看到已經做了什麼
	return err
}

// operator 用 -as 指定的既有使用者當匯入者(能做什麼照他的權限)
func operator(svc *service.Service, email string) (*model.Principal, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	u, err := svc.Store.UserByEmail(email)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("no user %q on this server (sign in once first)", email)
	}
	if err != nil {
		return nil, err
	}
	if u.Disabled {
		return nil, fmt.Errorf("user %q is disabled", email)
	}
	p := &model.Principal{User: *u, Via: model.ViaLocal}
	if p.Actor, err = svc.SelfActor(p); err != nil {
		return nil, err
	}
	return p, nil
}
