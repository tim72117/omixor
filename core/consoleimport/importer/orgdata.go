package importer

import (
	"errors"
	"slices"
	"strings"

	"omixor-core/consoleimport"
	"omixor-core/model"
	"omixor-core/store"
)

// 組織鏈與訊息頻道(核心資料):組織已經有就不覆蓋,整份全有或全無。
// 先匯入虛擬角色與 Issue(omixor agents / issues import)再跑:組織鏈的節點要認得出來,頻道的署名與綁定才接得上。

const (
	chainFile    = "org-chain.json"
	channelsFile = "channels.json"
)

// orgChain 組織鏈走 SaveChain(整份取代,節點要是組織成員或角色;不會替檔案裡的人加成員)
func orgChain(r *consoleimport.Run) error {
	return consoleimport.EachOrgDoc(r, chainFile, func(org, source string, doc model.OrgChain) error {
		if len(doc.Edges) == 0 {
			r.Skipped(org, source, "no edges")
			return nil
		}
		cur, err := r.Svc.Store.GetOrgChain(org)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if cur != nil && len(cur.Edges) > 0 {
			r.Skipped(org, source, "the organization already has an organization chain")
			return nil
		}
		if !r.DryRun {
			if _, err := r.Svc.SaveChain(r.P, org, doc.Edges); err != nil {
				// 節點認不出來時:先匯入角色、把人加成成員,再重跑
				return r.Rejected(org, source, err)
			}
		}
		r.Imported(org, source, "%d organization chain edge(s); every person and agent on it must already exist in the organization, otherwise the chain is rejected", len(doc.Edges))
		return nil
	})
}

// orgChannels 頻道、訊息、已讀(寫入規則同 omixor-local,見 consoleimport.ChannelWriter;署名照匯入者的權限,見 Run.Actor)。
// 不發通知。綁定的 Issue 不在 server 上的頻道,匯入後不綁
func orgChannels(r *consoleimport.Run) error {
	return consoleimport.EachOrgDoc(r, channelsFile, func(org, source string, doc consoleimport.Channels) error {
		if len(doc.Channels) == 0 {
			r.Skipped(org, source, "no channels")
			return nil
		}
		cur, err := r.Svc.Store.ListChannels(org)
		if err != nil {
			return err
		}
		if len(cur) > 0 {
			r.Skipped(org, source, "the organization already has %d channel(s)", len(cur))
			return nil
		}
		if err := unbindMissingIssues(r, org, source, doc.Channels); err != nil {
			return err
		}
		if err := reportMissingAgents(r, org, source, doc); err != nil {
			return err
		}
		if !r.DryRun {
			w := consoleimport.ChannelWriter{Actor: func(raw string) (string, error) { return r.Actor(org, raw) }}
			err := r.Svc.Store.Atomic(func(tx store.Store) error {
				_, err := w.Write(tx, org, doc)
				return err
			})
			if err != nil {
				return r.Rejected(org, source, err)
			}
			r.Svc.Audit(r.P, "channel.import", org, map[string]any{"channels": len(doc.Channels), "messages": len(doc.Messages)})
		}
		r.Imported(org, source, "%d channel(s), %d message(s)", len(doc.Channels), len(doc.Messages))
		return nil
	})
}

// unbindMissingIssues 綁到不存在的 Issue 的頻道拿掉綁定(就地改),逐一回報
func unbindMissingIssues(r *consoleimport.Run, org, source string, channels []model.Channel) error {
	for i := range channels {
		c := &channels[i]
		if c.IssueID == "" {
			continue
		}
		_, err := r.Svc.Store.GetIssue(org, c.IssueID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			r.Manual(org, source+" "+consoleimport.Clip(c.ID, 30), "bound to %s, which is not on the server: imported without the binding (import the issues first to keep it)", consoleimport.Clip(c.IssueID, 30))
			c.IssueID = ""
		case err != nil:
			return err
		}
	}
	return nil
}

// reportMissingAgents 資料裡有、組織沒有的角色:署名會記成舊署名,而且匯入後不能重跑補正,所以試跑就要看得到
func reportMissingAgents(r *consoleimport.Run, org, source string, doc consoleimport.Channels) error {
	agents, err := r.Svc.Store.ListAgents(org)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, a := range agents {
		have[model.AgentNode(a.ID)] = true
	}
	var missing []string
	for _, who := range doc.People() {
		who = strings.TrimSpace(who)
		if strings.HasPrefix(who, model.AgentPrefix) && !have[who] && !slices.Contains(missing, who) {
			missing = append(missing, who)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		r.Manual(org, source, "agent(s) not on the server, their messages are kept under a legacy signature: %s (import the agents first to avoid this)", consoleimport.Clip(strings.Join(missing, ", "), 300))
	}
	return nil
}
