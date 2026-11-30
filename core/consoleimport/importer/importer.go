// Package importer 舊 console 匯入的流程:挑出可以匯入的組織 → 各模組匯入自己的資料 → 組織鏈與頻道 → 附件 → 回報沒有匯入的東西。
package importer

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"sort"

	"omixor-core/consoleimport"
	"omixor-core/model"
	"omixor-core/module"
	"omixor-core/moduledb"
	"omixor-core/service"
	"omixor-core/store"
)

// Options 匯入的範圍
type Options struct {
	// Org 只匯入這個組織(空 = 資料裡的全部)
	Org string
	// VoiceOrg 舊 console 整台共用的旁白工作與設定要匯入到哪個組織(空 = 不匯入)
	VoiceOrg string
	DryRun   bool
}

// Import 執行匯入。可以重跑:已經匯入或 server 上已經設定過的不覆蓋。
// 回傳的錯誤是整個匯入中止(資料庫錯誤等);回傳的報告在中止時是做到一半的內容
func Import(ctx context.Context, svc *service.Service, db moduledb.DB, p *model.Principal, data *consoleimport.Data, opt Options) (*consoleimport.Report, error) {
	rep := &consoleimport.Report{DryRun: opt.DryRun}
	r := &consoleimport.Run{Ctx: ctx, Svc: svc, DB: db, P: p, Data: data, DryRun: opt.DryRun, Report: rep}
	if err := selectOrgs(r, opt); err != nil {
		return rep, err
	}
	for _, m := range module.All() {
		if m.ImportConsole == nil {
			continue
		}
		if err := m.ImportConsole(r); err != nil {
			return rep, err
		}
	}
	for _, core := range []func(*consoleimport.Run) error{orgChain, orgChannels} {
		if err := core(r); err != nil {
			return rep, err
		}
	}
	if err := attachments(r); err != nil {
		return rep, err
	}
	leftovers(r, opt)
	notMigrated(r)
	return rep, nil
}

// selectOrgs 資料裡的組織要 server 上有、執行者是管理員才匯入(不自動建立組織);-voice-org 指定的一定要可以匯入
func selectOrgs(r *consoleimport.Run, opt Options) error {
	if opt.Org != "" {
		if err := r.Svc.RequireOrgAdmin(r.P, opt.Org); err != nil {
			return err
		}
	}
	if opt.VoiceOrg != "" {
		if err := r.Svc.RequireOrgAdmin(r.P, opt.VoiceOrg); err != nil {
			return err
		}
		r.VoiceOrg = opt.VoiceOrg
	}
	for _, org := range r.Data.OrgIDs() {
		if opt.Org != "" && org != opt.Org {
			continue
		}
		err := r.Svc.RequireOrgAdmin(r.P, org)
		switch code := service.Code(err); {
		case err == nil:
			r.Orgs = append(r.Orgs, org)
		case code == 404 || code == 400:
			r.Skipped(org, "orgs/"+org, "no such organization on this server; create it, then run the import again")
		case code == 403:
			r.Skipped(org, "orgs/"+org, "you are not an admin of this organization")
		default:
			return err
		}
	}
	return nil
}

// attachments 舊 console 自己存的附件(有資料庫的舊版啟動時已經複製進核心,那些會顯示已經有)。id 不變,內文的連結繼續有效
func attachments(r *consoleimport.Run) error {
	paths := make([]string, 0, len(r.Data.Attachments))
	for p := range r.Data.Attachments {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	added, had := map[string]int{}, map[string]int{}
	for _, p := range paths {
		org, _, ok := consoleimport.OrgPath(p)
		if !ok || !slices.Contains(r.Orgs, org) {
			continue
		}
		id := path.Base(p)
		if !service.ValidAttachmentID(id) {
			r.Skipped(org, p, "not an attachment file name")
			continue
		}
		_, err := r.Svc.Store.GetAttachment(org, id)
		switch {
		case err == nil:
			had[org]++
			continue
		case !errors.Is(err, store.ErrNotFound):
			return err
		}
		if !r.DryRun {
			if err := r.Svc.ImportAttachment(r.P, org, id, r.Data.Attachments[p]); err != nil {
				if err := r.Rejected(org, p, err); err != nil {
					return err
				}
				continue
			}
		} else if service.AttachmentType(r.Data.Attachments[p]) == "" {
			r.Skipped(org, p, "not a supported image")
			continue
		}
		added[org]++
	}
	for _, org := range r.Orgs {
		if added[org] > 0 {
			r.Imported(org, "attachments", "%d image(s)", added[org])
		}
		if had[org] > 0 {
			r.Skipped(org, "attachments", "%d image(s) already on the server", had[org])
		}
	}
	return nil
}

// leftover 沒有模組認領的文件怎麼回報
type leftover struct {
	status consoleimport.Status
	module string // 屬於這個選用模組(這次沒編進來)
	detail string
}

const firstImportOnly = "not imported by this command (first-time import only; refused if the organization already has such data): "

// orgFiles 各組織資料夾裡已知的檔案
var orgFiles = map[string]leftover{
	"facebook.json":         {module: "facebook"},
	"visitors.json":         {module: "visitors"},
	"github.json":           {module: "integrations"},
	"gitlab.json":           {module: "integrations"},
	"gcp.json":              {module: "integrations"},
	"issues.json":           {status: consoleimport.Manual, detail: firstImportOnly + "`omixor issues import --org <org> <file>`"},
	"agents.json":           {status: consoleimport.Manual, detail: firstImportOnly + "`omixor agents import <file> --org <org>`"},
	"cabinet.json":          {status: consoleimport.Manual, detail: firstImportOnly + "POST /api/orgs/{org}/cabinet/import {docs}"},
	"cabinet-layout.json":   {status: consoleimport.Manual, detail: firstImportOnly + "POST /api/orgs/{org}/cabinet/import {layout}"},
	"incidents.json":        {status: consoleimport.Manual, detail: firstImportOnly + "POST /api/orgs/{org}/incidents/import"},
	"connections.json":      {status: consoleimport.Manual, detail: "connections do not exist on the server; enter each integration's URL and credential in the organization's settings (addresses are reused above where they map)"},
	"agent-runner.json":     {status: consoleimport.Skipped, detail: "per-machine auto-run settings; the server does not run agents (set them up where the agents run)"},
	"agent-run-logs.json":   {status: consoleimport.Skipped, detail: "auto-run history of that machine; the server has no place for it"},
	"cabinet-imported.json": {status: consoleimport.Skipped, detail: "marker: the old console already imported its cabinet files"},
}

// rootFiles 資料夾最上層已知的檔案
var rootFiles = map[string]leftover{
	"voice-jobs.json":     {module: "voice"},
	"voice-settings.json": {module: "voice"},
	"orgs.json":           {status: consoleimport.Skipped, detail: "which organization was selected on that console; each user picks one on the server"},
	"auth.json":           {status: consoleimport.Manual, detail: "web sign-in settings; configure sign-in on the server with its environment variables (LDAP, GitLab, evoleap; see docs/configuration.md)"},
	"mode.json":           {status: consoleimport.Skipped, detail: "connection mode of the old console"},
	"servers.json":        {status: consoleimport.Skipped, detail: "server list of the removed remote mode"},
}

// leftovers 沒有人認領的文件;沒有要匯入的組織已經回報過一次,它的檔案不再逐一列
func leftovers(r *consoleimport.Run, opt Options) {
	paths := make([]string, 0, len(r.Data.Docs))
	for p := range r.Data.Docs {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if r.Claimed(p) {
			continue
		}
		org, name, isOrg := consoleimport.OrgPath(p)
		known := rootFiles
		if isOrg {
			if !slices.Contains(r.Orgs, org) {
				continue
			}
			known = orgFiles
		} else {
			name = p
		}
		l, ok := known[name]
		switch {
		case !ok:
			r.Skipped(org, p, "not recognized")
		case l.module != "" && !module.Has(l.module):
			r.Skipped(org, p, "this build does not include the %s module", l.module)
		case l.module != "": // 模組在但沒認領
			r.Skipped(org, p, "nothing to import")
		default:
			r.Add(l.status, org, p, "%s", l.detail)
		}
	}
	for _, p := range r.Data.Unread {
		r.Skipped("", p, "not read (too large or not a regular file)")
	}
}

// notMigrated 固定要讓操作者知道的:機密與登入不搬;舊動態牆與範例資料的變更不匯入
func notMigrated(r *consoleimport.Run) {
	stored := ""
	if n := r.Data.Rows["omixor_secrets"]; n > 0 {
		stored = fmt.Sprintf(" (%d stored in omixor_secrets)", n)
	}
	r.Manual("", "secrets", "tokens, passwords and client secrets are never migrated%s: re-enter integration credentials in each organization's settings", stored)
	r.Manual("", "sessions", "sign-in sessions are not migrated: everyone signs in again")
	if n := r.Data.Rows["omixor_activity"]; n > 0 {
		r.Skipped("", "omixor_activity", "%d activity item(s): not imported (the server's activity feed is built from its own audit log); the table is left untouched", n)
	}
	if n := r.Data.Rows["omixor_state"]; n > 0 {
		r.Skipped("", "omixor_state", "%d saved state collection(s): no equivalent on the server yet; the table is left untouched", n)
	}
}
