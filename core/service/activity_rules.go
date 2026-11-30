package service

// 動態的白名單:稽核 action → 怎麼顯示。新的操作要出現在動態牆就在這裡加一行;
// render 只能放查得到(呼叫者看得到)的內容,查不到回 false。不要把 detail 裡的自由文字直接放進來。

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"omixor-core/model"
)

// feedLine 一筆動態的內容
type feedLine struct {
	section, icon, text, ref string
}

type feedRule func(f *feedScope, d auditDetail) (feedLine, bool)

// auditDetail 稽核紀錄的 detail(從 JSON 讀回來的)
type auditDetail map[string]any

func (d auditDetail) str(key string) string { s, _ := d[key].(string); return s }

// issueRule 針對一張 Issue 的操作;key 是 detail 裡放 Issue 編號的欄位
func issueRule(key, icon, verb string) feedRule {
	return func(f *feedScope, d auditDetail) (feedLine, bool) {
		i, ok := f.issue(d.str(key))
		if !ok {
			return feedLine{}, false
		}
		return feedLine{"development", icon, verb + " " + issueName(i), i.Display()}, true
	}
}

// itemRule 針對子項的操作(detail.key = <Issue key>.<序號>)
func itemRule(icon, verb string) feedRule {
	return func(f *feedScope, d auditDetail) (feedLine, bool) {
		key := d.str("key")
		dot := strings.LastIndex(key, ".")
		if dot < 0 {
			return feedLine{}, false
		}
		i, ok := f.issue(key[:dot])
		if !ok {
			return feedLine{}, false
		}
		return feedLine{"development", icon, fmt.Sprintf("%s子項 %s(%s)", verb, key, issueName(i)), i.Display()}, true
	}
}

func decisionRule(icon, verb string) feedRule {
	return func(f *feedScope, d auditDetail) (feedLine, bool) {
		x, ok := f.decision(d.str("id"))
		if !ok {
			return feedLine{}, false
		}
		kind := "待決定"
		if x.Kind == model.DecisionKindHelp {
			kind = "需要協助"
		}
		return feedLine{"development", icon, fmt.Sprintf("%s%s %s「%s」", verb, kind, x.ID, x.Title), ""}, true
	}
}

func docRule(icon, verb string) feedRule {
	return func(f *feedScope, d auditDetail) (feedLine, bool) {
		x, ok := f.doc(d.str("id"))
		if !ok {
			return feedLine{}, false
		}
		return feedLine{"cabinet", icon, fmt.Sprintf("%s %s「%s」", verb, x.ID, x.Title), x.ID}, true
	}
}

func taskRule(icon, verb string) feedRule {
	return func(f *feedScope, d auditDetail) (feedLine, bool) {
		t, ok := f.task(d.str("task"))
		if !ok {
			return feedLine{}, false
		}
		text := fmt.Sprintf("%s %s「%s」", verb, t.ID, t.Title)
		if g, ok := f.agent(t.AgentID); ok {
			text += "(" + g.Name + ")"
		}
		return feedLine{"automation", icon, text, ""}, true
	}
}

// plainRule 固定的一句話(不帶任何項目的內容)
func plainRule(section, icon, text string) feedRule {
	return func(*feedScope, auditDetail) (feedLine, bool) { return feedLine{section, icon, text, ""}, true }
}

var feedRules = map[string]feedRule{
	"issue.create":  issueRule("id", "plus.circle", "建立"),
	"issue.update":  issueRule("id", "pencil", "更新"),
	"issue.accept":  issueRule("id", "hand.raised", "接受"),
	"issue.release": issueRule("id", "arrow.uturn.backward", "放回"),
	"issue.restore": issueRule("id", "arrow.uturn.backward", "從垃圾桶還原"),
	"issue.move":    issueRule("id", "arrow.right.square", "搬移"),
	"issue.assign": func(f *feedScope, d auditDetail) (feedLine, bool) {
		i, ok := f.issue(d.str("issue"))
		g, found := f.agent(d.str("agent"))
		if !ok || !found {
			return feedLine{}, false
		}
		return feedLine{"development", "person.badge.plus", fmt.Sprintf("把 %s 指派給 %s", issueName(i), g.Name), i.Display()}, true
	},
	"issue.commit.link": issueRule("issue", "link", "連結 commit 到"),

	"issue_item.add":     itemRule("checklist", "新增"),
	"issue_item.claim":   itemRule("hand.raised", "領取"),
	"issue_item.cancel":  itemRule("xmark.circle", "取消"),
	"issue_item.promote": itemRule("arrow.up.circle", "升級成 Issue:"),

	"decision.add":      decisionRule("questionmark.circle", "提出"),
	"decision.answer":   decisionRule("checkmark.circle", "回覆"),
	"decision.reopen":   decisionRule("arrow.uturn.backward", "重新開啟"),
	"decision.withdraw": decisionRule("xmark.circle", "撤回"),
	"decision.to_issue": func(f *feedScope, d auditDetail) (feedLine, bool) {
		i, ok := f.issue(d.str("issue"))
		x, found := f.decision(d.str("id"))
		if !ok || !found {
			return feedLine{}, false
		}
		return feedLine{"development", "arrow.up.circle", fmt.Sprintf("由 %s 開出 %s", x.ID, issueName(i)), i.Display()}, true
	},

	"doc.create": docRule("archivebox", "文件櫃新增"),
	"doc.update": docRule("pencil", "更新文件"),

	"channel.create": func(f *feedScope, d auditDetail) (feedLine, bool) {
		c, ok := f.channel(d.str("channel"))
		if !ok {
			return feedLine{}, false
		}
		text := fmt.Sprintf("建立對話頻道「%s」", c.Name)
		// 綁定看稽核紀錄(建立後不能改),不能看 c.IssueID:呼叫者看不到那張 Issue 時 ListChannels 會把它清空,看起來像沒綁
		if bound := d.str("issue"); bound != "" {
			i, ok := f.issue(bound)
			if !ok {
				return feedLine{}, false
			}
			text = fmt.Sprintf("為 %s 建立對話頻道「%s」", i.Display(), c.Name)
		}
		return feedLine{"channels", "bubble.left.and.bubble.right", text, ""}, true
	},

	"incident.declare": func(f *feedScope, d auditDetail) (feedLine, bool) {
		x, ok := f.incident(d.str("id"))
		if !ok {
			return feedLine{}, false
		}
		return feedLine{"incidents", "flame.fill", fmt.Sprintf("宣告 SEV%d 事件 %s「%s」", x.Sev, x.ID, x.Title), x.ID}, true
	},
	"incident.update": func(f *feedScope, d auditDetail) (feedLine, bool) {
		x, ok := f.incident(d.str("id"))
		if !ok {
			return feedLine{}, false
		}
		text := fmt.Sprintf("更新事件 %s「%s」", x.ID, x.Title)
		if label := model.IncidentStatusLabel[d.str("status")]; label != "" {
			text = fmt.Sprintf("%s「%s」狀態改為%s", x.ID, x.Title, label)
		}
		return feedLine{"incidents", "flame", text, x.ID}, true
	},

	"project.create": func(f *feedScope, d auditDetail) (feedLine, bool) {
		x, ok := f.project(d.str("id"))
		if !ok {
			return feedLine{}, false
		}
		return feedLine{"cabinet", "folder.badge.plus", fmt.Sprintf("新增專案「%s」", x.Name), ""}, true
	},

	"agent.create": func(f *feedScope, d auditDetail) (feedLine, bool) {
		g, ok := f.agent(d.str("agent"))
		if !ok {
			return feedLine{}, false
		}
		return feedLine{"automation", "person.badge.plus", fmt.Sprintf("新增虛擬角色「%s」", g.Name), ""}, true
	},
	"agent.task.assign":            taskRule("paperplane", "派任務"),
	"agent.task.delegate":          taskRule("arrowshape.turn.up.right", "委派任務"),
	"agent.task.claim":             taskRule("hand.raised", "領取任務"),
	"agent.task.done":              taskRule("checkmark.circle", "完成任務"),
	"agent.task.blocked":           taskRule("exclamationmark.triangle", "任務需要協助"),
	"agent.task.reply":             taskRule("arrowshape.turn.up.left", "回覆任務"),
	"agent.task.requeue":           taskRule("arrow.uturn.backward", "退回待領取"),
	"agent.task.cancel":            taskRule("xmark.circle", "取消任務"),
	"chain.save":                   plainRule("automation", "point.3.connected.trianglepath.dotted", "更新組織鏈"),
	"template.apply":               plainRule("settings", "square.grid.2x2", "套用組織樣板"),
	"voice.job.enqueue":            plainRule("pipelines", "waveform", "建立旁白批次"),
	"voice.publish":                plainRule("pipelines", "paperplane", "發佈旁白"),
	"integration.facebook.publish": plainRule("automation", "paperplane", "發佈或排程 Facebook 貼文"),
	"integration.facebook.cancel":  plainRule("automation", "calendar.badge.minus", "取消 Facebook 排程貼文"),

	model.ActivityPostAction: func(f *feedScope, d auditDetail) (feedLine, bool) {
		if project := d.str("project"); project != "" {
			// 專案已刪除時查不到:一樣不顯示(它原本可能是受限的)
			if _, ok := f.project(project); !ok || !f.seesProject(project) {
				return feedLine{}, false
			}
		}
		return feedLine{d.str("section"), d.str("icon"), d.str("text"), ""}, d.str("text") != ""
	},
}

// feedActions 白名單裡的 action(查詢條件)
var feedActions = sync.OnceValue(func() []string {
	out := make([]string, 0, len(feedRules))
	for a := range feedRules {
		out = append(out, a)
	}
	slices.Sort(out)
	return out
})

func issueName(i model.Issue) string { return fmt.Sprintf("%s「%s」", i.Display(), i.Title) }
