package visitors

import "omixor-core/consoleimport"

// 匯入舊 console 的網站訪客設定:各組織的 visitors.json 只記選了哪條連線,網址與名稱在該組織的 connections.json。
// 管理員 token 不搬。組織已經設定過就不動

const consoleFile = "visitors.json"

type consoleSettings struct {
	Connection string `json:"connection"`
}

func importConsole(r *consoleimport.Run) error {
	return consoleimport.EachOrgDoc(r, consoleFile, func(org, source string, old consoleSettings) error {
		c, ok := r.Connection(org, old.Connection)
		if !ok {
			r.Manual(org, source, "the chosen connection %q is not among this organization's old connections: set the website address in the visitor settings", consoleimport.Clip(old.Connection, 60))
			return nil
		}
		url, err := normalizeBaseURL(c.BaseURL)
		if err != nil || url == "" {
			r.Skipped(org, source, "the address of connection %q is not an https URL", consoleimport.Clip(c.ID, 60))
			return nil
		}
		name, err := cleanName(consoleimport.Clip(c.Name, maxNameLen))
		if err != nil {
			name = ""
		}
		d := docs{r.Svc}
		cur, err := d.load(org)
		if err != nil {
			return err
		}
		if cur.Saved {
			r.Skipped(org, source, "the organization already has visitor settings")
			return nil
		}
		if !r.DryRun {
			if _, err := d.Save(r.P, org, SettingsInput{BaseURL: &url, Name: &name}); err != nil {
				return r.Rejected(org, source, err)
			}
		}
		r.Imported(org, source, "website visitor settings (%s); the admin token is not migrated", url)
		return nil
	})
}
