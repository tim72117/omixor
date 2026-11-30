package service

// 動態牆與即時更新。
//
// 動態 = 稽核紀錄裡列在 feedRules(activity_rules.go)的操作,讀取時用呼叫者自己的權限組出文字:
//   - 白名單:沒列的 action 不出現
//   - 提到的 Issue、文件、頻道、任務、專案等,用呼叫者自己的清單方法查;查不到(看不到、已刪除)整筆不顯示(activity_scope.go)
//   - 稽核裡不存標題;組出來的文字(含自由訊息)提到呼叫者看不到的受限專案內容時整筆不顯示(同舊 console)
// 讀與寫都要組織成員,角色憑證不行。

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"omixor-core/model"
	"omixor-core/redact"
	"omixor-core/store"
)

// activityScanMax 一次請求最多掃幾筆稽核(很多筆都看不到時分頁往下,不要一次掃完整張表)
const activityScanMax = 1000

var activityIconRe = regexp.MustCompile(`^[a-z0-9]+(\.[a-z0-9]+)*$`)

const activityIconMax = 60

// ListActivity 組織的動態(新的在前;組織成員)
func (s *Service) ListActivity(p *model.Principal, org string, q model.ActivityQuery) (*model.ActivityPage, error) {
	if _, err := s.orgRole(p, org); err != nil {
		return nil, err
	}
	o, err := s.Store.GetOrg(org)
	if err != nil {
		return nil, err
	}
	limit := q.Limit
	if limit <= 0 {
		limit = model.ActivityDefaultLimit
	}
	limit = min(limit, model.ActivityMaxLimit)

	scope := s.newFeedScope(p, org)
	page := &model.ActivityPage{Items: []model.ActivityItem{}}
	actorIDs := []string{}
	sq := store.AuditQuery{Actions: feedActions(), Since: o.CreatedAt.Time, Before: max(q.Before, 0), Limit: model.ActivityMaxLimit}
	for scanned := 0; ; {
		batch, err := s.Store.ListOrgAudit(org, sq)
		if err != nil {
			return nil, err
		}
		for _, e := range batch {
			sq.Before = e.ID
			scanned++
			item, ok := scope.item(e)
			if scope.err != nil {
				return nil, scope.err
			}
			if ok {
				page.Items = append(page.Items, item)
				actorIDs = append(actorIDs, e.Actor)
			}
			if len(page.Items) == limit || scanned == activityScanMax {
				page.Next = e.ID
				break
			}
		}
		if page.Next != 0 || len(batch) < sq.Limit {
			break
		}
	}
	views := s.whoViewAll(actorIDs...)
	for i, id := range actorIDs {
		page.Items[i].Actor = views[id]
	}
	return page, nil
}

// PostActivity 寫一則自由訊息(組織成員;署名是呼叫者本人,角色憑證不行)。有給 project 要看得到那個專案
func (s *Service) PostActivity(p *model.Principal, org string, in model.ActivityInput) (*model.ActivityItem, error) {
	if _, err := s.orgRole(p, org); err != nil {
		return nil, err
	}
	text := redact.Secrets(strings.TrimSpace(in.Text))
	if text == "" {
		return nil, fail(400, "訊息不能是空的")
	}
	if utf8.RuneCountInString(text) > model.ActivityTextMax {
		return nil, fail(400, "訊息最多 %d 個字", model.ActivityTextMax)
	}
	icon := strings.TrimSpace(in.Icon)
	if icon == "" {
		icon = model.ActivityDefaultIcon
	}
	if len(icon) > activityIconMax || !activityIconRe.MatchString(icon) {
		return nil, fail(400, "icon 要是圖示名稱(小寫英數與 .)")
	}
	section := strings.TrimSpace(in.Section)
	if section == "" {
		section = model.ActivityDefaultSection
	}
	if !model.OneOf(section, model.ActivitySections) {
		return nil, fail(400, "section 必須是 %s 之一", strings.Join(model.ActivitySections, "、"))
	}
	detail := map[string]any{"text": text, "icon": icon, "section": section}
	if project := strings.TrimSpace(in.Project); project != "" {
		x, _, err := s.projectViewer(p, org, project)
		if err != nil {
			return nil, err
		}
		detail["project"] = x.ID
	}
	// 不用 Audit:這筆紀錄就是要存的資料,寫不進去要讓呼叫者知道
	e := s.auditEntry(p, model.ActivityPostAction, org, detail)
	id, err := s.Store.InsertAudit(e)
	if errors.Is(err, store.ErrBadRef) {
		return nil, fail(400, "認不出呼叫者的身分,沒有寫入")
	} else if err != nil {
		return nil, err
	}
	return &model.ActivityItem{ID: id, At: e.At, Actor: s.WhoView(e.Actor), Action: e.Action, Section: section, Icon: icon, Text: text}, nil
}

// OrgChangeStamp 組織資料的版本戳記(組織成員;即時更新用,只回「有沒有變」比得出來的字串,不含任何內容)
func (s *Service) OrgChangeStamp(p *model.Principal, org string) (string, error) {
	if _, err := s.orgRole(p, org); err != nil {
		return "", err
	}
	return s.Store.OrgChangeStamp(org)
}
