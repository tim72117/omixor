package integrations

import (
	"strings"

	"omixor-core/consoleimport"
)

// 匯入舊 console 的 github.json、gitlab.json、gcp.json:走既有的「第一次匯入」(Import*Settings:組織存過就不動)。
// 這些檔案只有追蹤清單;GitLab 的網址取自舊連線。權杖與服務帳號金鑰不搬。
// 沒有可匯入的內容(清單空、全部不合格、GCP 專案現在不能用)就整筆不匯入:
// 匯入空設定會讓組織變成「存過」,之後重跑都會被略過

const (
	consoleGitHubFile = "github.json"
	consoleGitLabFile = "gitlab.json"
	consoleGCPFile    = "gcp.json"
)

type consoleRepos struct {
	Connection string   `json:"connection"`
	Repos      []string `json:"repos"`
	Projects   []string `json:"projects"`
}

func importConsole(r *consoleimport.Run) error {
	svc := For(r.Svc)
	if err := consoleimport.EachOrgDoc(r, consoleGitHubFile, func(org, source string, old consoleRepos) error {
		if len(old.Repos) == 0 {
			r.Skipped(org, source, "no tracked repositories")
			return nil
		}
		cur, err := svc.GetGitHubSettings(r.P, org)
		if err != nil {
			return r.Rejected(org, source, err)
		}
		repos, skipped := importList(old.Repos, NormalizeGitHubRepo)
		if len(repos) == 0 {
			r.Skipped(org, source, "no valid repository: %s", strings.Join(skipped, ", "))
			return nil
		}
		if !r.DryRun && !cur.Saved {
			if _, err := svc.ImportGitHubSettings(r.P, org, GitHubImport{Repos: old.Repos}); err != nil {
				return r.Rejected(org, source, err)
			}
		}
		reportConsoleList(r, org, source, cur.Saved, "GitHub repositories", len(repos), skipped)
		return nil
	}); err != nil {
		return err
	}
	if err := consoleimport.EachOrgDoc(r, consoleGitLabFile, func(org, source string, old consoleRepos) error {
		if len(old.Projects) == 0 {
			r.Skipped(org, source, "no tracked projects")
			return nil
		}
		cur, err := svc.GetGitLabSettings(r.P, org)
		if err != nil {
			return r.Rejected(org, source, err)
		}
		conn, _ := r.Connection(org, old.Connection)
		in := GitLabImport{BaseURL: strings.TrimSpace(conn.BaseURL), Projects: old.Projects}
		base, err := normalizeBase(in.BaseURL)
		if err != nil {
			base = ""
		}
		projects, skipped := importList(old.Projects, func(x string) (string, bool) { return NormalizeGitLabProject(x, base) })
		if len(projects) == 0 {
			r.Skipped(org, source, "no valid project: %s", strings.Join(skipped, ", "))
			return nil
		}
		if !r.DryRun && !cur.Saved {
			if _, err := svc.ImportGitLabSettings(r.P, org, in); err != nil {
				return r.Rejected(org, source, err)
			}
		}
		reportConsoleList(r, org, source, cur.Saved, "GitLab projects", len(projects), skipped)
		if base == "" && !cur.Saved {
			r.Manual(org, source, "no usable GitLab address in the old connections: set it in the GitLab settings")
		}
		return nil
	}); err != nil {
		return err
	}
	return importConsoleGCP(r)
}

func importConsoleGCP(r *consoleimport.Run) error {
	gcp := installReaders(r.Svc).gcp
	return consoleimport.EachOrgDoc(r, consoleGCPFile, func(org, source string, old GCPImport) error {
		project := strings.TrimSpace(old.Project)
		if !GCPValidProject(project) {
			r.Skipped(org, source, "no valid GCP project set")
			return nil
		}
		cur, err := gcp.GetSettings(r.Ctx, r.P, org)
		if err != nil {
			return r.Rejected(org, source, err)
		}
		if cur.Saved {
			r.Skipped(org, source, "the organization already has GCP settings")
			return nil
		}
		_, adc, err := gcp.tokens.resolve(r.Ctx, org)
		if err != nil {
			return r.Rejected(org, source, err)
		}
		if gcp.checkProject(org, project, adc) != nil {
			r.Manual(org, source, "GCP project %s is not allowed for the server's own identity: add the organization's service account key (or list the project in OMIXOR_GCP_PROJECTS), then run the import again", project)
			return nil
		}
		if !r.DryRun {
			res, err := gcp.ImportSettings(r.Ctx, r.P, org, old)
			if err != nil {
				return r.Rejected(org, source, err)
			}
			if len(res.Skipped) > 0 {
				r.Skipped(org, source, "invalid entries: %s", strings.Join(res.Skipped, ", "))
			}
		}
		r.Imported(org, source, "GCP project %s and tracked services and jobs; credentials are not migrated", project)
		return nil
	})
}

func reportConsoleList(r *consoleimport.Run, org, source string, saved bool, what string, n int, skipped []string) {
	if saved {
		r.Skipped(org, source, "the organization already has these settings")
		return
	}
	r.Imported(org, source, "%d %s; the token is not migrated", n, what)
	if len(skipped) > 0 {
		r.Skipped(org, source, "invalid entries: %s", strings.Join(skipped, ", "))
	}
}
