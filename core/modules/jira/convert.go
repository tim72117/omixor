package jira

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"omixor-core/model"
	"omixor-core/service"
)

// Jira Issue → service.ExternalIssue(匯入由 core 的 Service.ImportExternalIssues 做,這裡只轉格式)。
// 對照(同舊 console):
//
//	ExternalLink  <網址>/browse/<KEY>(Issue.Link;完全相同的字串才算同一筆,所以和舊 console 匯入的相容)
//	Source        "Jira <KEY>"
//	狀態          statusCategory = done → closed(ClosedAt = resolutiondate,沒有用 updated),其他 open
//	優先度        Highest/Blocker/Critical → urgent、High/Major → high、Low/Lowest/Minor/Trivial → low、其他 normal
//	標籤          jira、專案代碼、類型、Jira 的標籤(經 model.CleanLabels)
//	作者          reporter(沒有用 creator,再沒有就 "Jira");有 email 優先給 email,核心才對得到組織成員,否則用顯示名稱
//	留言          id = jira-<留言 id>
//	內文          Jira wiki 標記原樣(API v2 回的字串),只把 !檔名! 的圖片換成 Markdown 圖片

// CommentIDPrefix 匯入留言的 id 前綴(重匯入只換 id 帶這個前綴的留言,人在 omixor 裡留的保留)
const CommentIDPrefix = "jira-"

// attachmentsHeading 內文沒引用到的附件列在最後(同舊 console)
const attachmentsHeading = "#### Jira 附件"

// 給 core 的欄位長度要先截好:超過上限整批會被 400,一筆太長不該拖垮整批
const (
	maxBodyBytes    = service.ExternalImportMaxBody - 1024
	maxTitleBytes   = service.ExternalImportMaxTitle
	maxCommentBytes = service.ExternalImportMaxCommentText
)

// clipBytes 截到最多 n 位元組(不切斷 UTF-8 字元),被截掉時加一行說明
func clipBytes(s string, n int, note string) string {
	if len(s) <= n {
		return s
	}
	cut := n - len(note)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + note
}

func issueLink(base, key string) string { return base + "/browse/" + key }

// priorityOf Jira 的優先度名稱 → urgent / high / normal / low
func priorityOf(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "highest", "blocker", "critical", "urgent", "最高", "緊急":
		return "urgent"
	case "high", "major", "高":
		return "high"
	case "low", "lowest", "minor", "trivial", "低", "最低":
		return "low"
	}
	return "normal"
}

// who 外部的人:有 email 給 email(核心才對得到組織成員),否則顯示名稱
func (u rawUser) who() string { return firstNonEmpty(u.EmailAddress, u.DisplayName, u.Name) }

// 附件圖片:Jira wiki 語法的 !檔名! 或 !檔名|thumbnail! / !檔名|width=300!
var imageRe = regexp.MustCompile(`!([^!|\n]+?)(\|[^!\n]*)?!`)

// att 處理過的附件:圖片存成 omixor 附件(url 是 /api/attachments/…),其他檔案(或下載失敗)連回 Jira(url 是 Jira 的網址)
type att struct {
	name, url string
	image     bool
}

// mdAlt 檔名放進 Markdown 的 [] 裡:拿掉會破壞語法的字元
func mdAlt(s string) string { return strings.NewReplacer("[", "(", "]", ")", "\n", " ").Replace(s) }

// renderImages 把文字裡引用的附件換成 Markdown 圖片或連結;used 記下被引用到的檔名
func renderImages(text string, atts []att, used map[string]bool) string {
	byName := map[string]att{}
	for _, a := range atts {
		byName[a.name] = a
	}
	return imageRe.ReplaceAllStringFunc(text, func(s string) string {
		name := strings.TrimSpace(imageRe.FindStringSubmatch(s)[1])
		if a, ok := byName[name]; ok {
			used[name] = true
			if a.image {
				return "![" + mdAlt(name) + "](" + a.url + ")"
			}
			return "[" + mdAlt(name) + "](" + a.url + ")"
		}
		if strings.HasPrefix(name, "http://") || strings.HasPrefix(name, "https://") {
			return "[圖片](" + name + ")"
		}
		return s
	})
}

// toExternal 一筆 Jira Issue(含留言與處理過的附件)→ ExternalIssue。attIDs 是這筆用到的 omixor 附件 id
func toExternal(base string, is rawIssue, comments []rawComment, atts []att, attIDs []string) service.ExternalIssue {
	f := is.Fields
	created, updated := parseTime(f.Created), parseTime(f.Updated)
	if updated.IsZero() {
		updated = created
	}
	title := strings.TrimSpace(f.Summary)
	if title == "" {
		title = is.Key
	}
	ex := service.ExternalIssue{
		ExternalLink:  issueLink(base, is.Key),
		Source:        "Jira " + is.Key,
		Title:         clipBytes(title, maxTitleBytes, "…"),
		Status:        "open",
		Priority:      priorityOf(f.Priority.Name),
		Author:        firstNonEmpty(f.Reporter.who(), f.Creator.who(), "Jira"),
		CreatedAt:     model.Time{Time: created},
		UpdatedAt:     model.Time{Time: updated},
		AttachmentIDs: attIDs,
	}
	labels := []string{"jira", strings.SplitN(is.Key, "-", 2)[0]}
	if n := strings.TrimSpace(f.IssueType.Name); n != "" {
		labels = append(labels, n)
	}
	ex.Labels = append(labels, f.Labels...)
	if f.Status.StatusCategory.Key == "done" {
		ex.Status = "closed"
		closed := parseTime(f.ResolutionDate)
		if closed.IsZero() {
			closed = updated
		}
		if !closed.IsZero() {
			ex.ClosedAt = &model.Time{Time: closed}
		}
	}
	used := map[string]bool{}
	body := strings.TrimRight(renderImages(textOf(f.Description), atts, used), "\n")
	for _, c := range comments {
		if c.ID == "" {
			continue
		}
		text := clipBytes(renderImages(textOf(c.Body), atts, used), maxCommentBytes, "\n…(truncated)")
		ex.Comments = append(ex.Comments, service.ExternalComment{ExternalID: string(c.ID), Author: c.Author.who(), At: model.Time{Time: parseTime(c.Created)}, Text: text})
	}
	if rest := unreferenced(atts, used); len(rest) > 0 {
		if body != "" {
			body += "\n\n"
		}
		body += attachmentsHeading + "\n\n" + strings.Join(rest, "\n\n")
	}
	ex.Body = clipBytes(body, maxBodyBytes, "\n…(truncated)")
	return ex
}

// unreferenced 內文與留言沒引用到的附件(圖片是 Markdown 圖片,其他是清單連結)
func unreferenced(atts []att, used map[string]bool) []string {
	var rest []string
	for _, a := range atts {
		switch {
		case used[a.name]:
		case a.image:
			rest = append(rest, "!["+mdAlt(a.name)+"]("+a.url+")")
		default:
			rest = append(rest, "- ["+mdAlt(a.name)+"]("+a.url+")")
		}
	}
	return rest
}
