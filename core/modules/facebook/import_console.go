package facebook

import (
	"errors"
	"strings"
	"unicode/utf8"

	"omixor-core/consoleimport"
	"omixor-core/model"
)

// 匯入舊 console 的 orgs/<組織>/facebook.json:
//
//	設定  Graph 版本(和預設不同才寫)與「要管理」的專頁;組織已經設定過就不動
//	草稿  含已排程、已發佈的紀錄;id 由舊資料算出,重跑認得出匯入過的。圖片不搬(舊的是本機路徑或外部網址),會列出來
//
// 專頁權杖不搬,所以匯入不檢查專頁在不在憑證裡(之後重新輸入憑證)。
// 排程中的貼文是 Facebook 自己在時間到時發佈,匯入只留紀錄,不會重發。

const consoleFile = "facebook.json"

type consolePage struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Managed bool   `json:"managed"`
}

type consoleDraft struct {
	ID           string      `json:"id"` // FD-<n>
	Author       string      `json:"author"`
	Message      string      `json:"message"`
	Link         string      `json:"link"`
	ImageURL     string      `json:"imageURL"`
	LocalImage   string      `json:"localImage"`
	PageID       string      `json:"pageId"`
	Source       string      `json:"source"`
	Status       string      `json:"status"`
	PostID       string      `json:"postId"`
	ProposedTime *model.Time `json:"proposedTime"`
	ScheduledFor *model.Time `json:"scheduledFor"`
	PublishedAt  *model.Time `json:"publishedAt"`
	PublishedBy  string      `json:"publishedBy"`
	CreatedAt    model.Time  `json:"createdAt"`
	UpdatedAt    model.Time  `json:"updatedAt"`
}

type consoleData struct {
	APIVersion string         `json:"apiVersion"`
	Pages      []consolePage  `json:"pages"`
	Drafts     []consoleDraft `json:"drafts"`
}

func importConsole(r *consoleimport.Run) error {
	return consoleimport.EachOrgDoc(r, consoleFile, func(org, source string, old consoleData) error {
		if err := importConsoleSettings(r, org, source, old); err != nil {
			return err
		}
		return importConsoleDrafts(r, org, source, old.Drafts)
	})
}

// consoleSettingsInput 舊設定裡可以沿用的部分;沒有任何東西回 false
func consoleSettingsInput(old consoleData) (SettingsInput, bool) {
	var in SettingsInput
	if v := old.APIVersion; v != defaultAPIVersion && validVersion(v) {
		in.APIVersion = &v
	}
	pages, seen := []PageRef{}, map[string]bool{}
	for _, p := range old.Pages {
		if !p.Managed || !pageIDRe.MatchString(p.ID) || seen[p.ID] || len(pages) >= maxPages {
			continue
		}
		seen[p.ID] = true
		name, err := cleanName(consoleimport.Clip(p.Name, maxNameLen))
		if err != nil {
			name = ""
		}
		pages = append(pages, PageRef{ID: p.ID, Name: name})
	}
	if len(pages) > 0 {
		in.Pages = &pages
	}
	return in, in.APIVersion != nil || in.Pages != nil
}

func importConsoleSettings(r *consoleimport.Run, org, source string, old consoleData) error {
	in, ok := consoleSettingsInput(old)
	if !ok {
		return nil
	}
	d := docs{r.Svc}
	cur, err := d.load(org)
	if err != nil {
		return err
	}
	if cur.Saved {
		r.Skipped(org, source, "the organization already has Facebook settings")
		return nil
	}
	if !r.DryRun {
		if _, err := d.Save(r.P, org, in); err != nil {
			return r.Rejected(org, source, err)
		}
	}
	n := 0
	if in.Pages != nil {
		n = len(*in.Pages)
	}
	r.Imported(org, source, "Facebook settings (%d managed page(s)); page access tokens are not migrated", n)
	return nil
}

// consoleToDraft 舊草稿 → 要寫入的草稿;note 是沒有帶過來的東西,reason 非空 = 整份不匯入
func consoleToDraft(old consoleDraft) (d Draft, note, reason string) {
	var lost []string
	for _, img := range []string{old.LocalImage, old.ImageURL} {
		if strings.TrimSpace(img) != "" {
			lost = append(lost, "image not migrated, attach it again: "+consoleimport.Clip(img, 200))
		}
	}
	d = Draft{
		Message: old.Message, Link: strings.TrimSpace(old.Link), Source: consoleimport.Clip(old.Source, maxSourceLen),
		State: stateDraft, ScheduledAt: old.ProposedTime, CreatedAt: old.CreatedAt, UpdatedAt: old.UpdatedAt,
	}
	if pageIDRe.MatchString(old.PageID) {
		d.PageID = old.PageID
	}
	if d.UpdatedAt.IsZero() {
		d.UpdatedAt = d.CreatedAt
	}
	switch old.Status {
	case statePublished:
		d.State, d.GraphPostID, d.PublishedAt, d.ScheduledAt = statePublished, old.PostID, old.PublishedAt, old.ScheduledFor
	case stateScheduled:
		if old.PostID != "" && old.ScheduledFor != nil {
			d.State, d.GraphPostID, d.ScheduledAt = stateScheduled, old.PostID, old.ScheduledFor
		} else {
			lost = append(lost, "was marked scheduled without a post id or time, imported as a draft")
		}
	}
	switch {
	case old.ID == "" || old.CreatedAt.IsZero():
		reason = "missing id or creation time"
	case utf8.RuneCountInString(d.Message) > maxMessageRunes || len(d.Link) > maxLinkLen:
		reason = "message or link is too long"
	case d.State == stateDraft && d.empty():
		reason = "nothing to import without its image"
	}
	return d, strings.Join(lost, "; "), reason
}

func importConsoleDrafts(r *consoleimport.Run, org, source string, drafts []consoleDraft) error {
	if len(drafts) == 0 {
		return nil
	}
	if r.DB == nil {
		return consoleimport.ErrNoDB
	}
	st := draftStore{r.DB}
	total, err := st.count(r.Ctx, org)
	if err != nil {
		return err
	}
	imported, existing := 0, 0
	for _, old := range drafts {
		name := source + " " + old.ID
		d, note, reason := consoleToDraft(old)
		if reason != "" {
			if note != "" {
				reason += " (" + note + ")"
			}
			r.Skipped(org, name, "%s", reason)
			continue
		}
		d.ID = consoleimport.StableID("facebook", org, old.ID, old.CreatedAt.String())
		if _, err := st.get(r.Ctx, org, d.ID); err == nil {
			existing++
			continue
		} else if !errors.Is(err, errDraftNotFound) {
			return err
		}
		if total+imported >= maxDrafts {
			r.Skipped(org, name, "the organization already has %d drafts", maxDrafts)
			continue
		}
		if !r.DryRun {
			if d.authorID, err = r.Actor(org, old.Author); err != nil {
				return err
			}
			if d.PublishedBy, err = r.Actor(org, old.PublishedBy); err != nil {
				return err
			}
			if err := st.importDraft(r.Ctx, org, d); err != nil {
				return err
			}
		}
		imported++
		if note != "" {
			r.Manual(org, name, "%s", note)
		}
	}
	if existing > 0 {
		r.Skipped(org, source, "%d draft(s) already imported", existing)
	}
	if imported > 0 {
		r.Imported(org, source, "%d draft(s)", imported)
		if !r.DryRun {
			r.Svc.Audit(r.P, "integration.facebook.import", org, map[string]any{"drafts": imported})
		}
	}
	return nil
}
