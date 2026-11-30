package consoleimport

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"omixor-core/model"
	"omixor-core/store"
)

// 訊息頻道的寫入:舊 console 的匯入(importer)與 omixor-local 匯入 macOS App 的本機資料(server/local.go)共用。

// Channels channels.json(舊 console 與 macOS App 同一個格式)
type Channels struct {
	Channels []model.Channel        `json:"channels"`
	Messages []model.ChannelMessage `json:"messages"`
	Reads    []model.ChannelRead    `json:"reads"`
}

// People 資料裡出現的「誰」字串(頻道成員、建立者、訊息作者;可能重複、可能是空字串)
func (c Channels) People() []string {
	var out []string
	for _, ch := range c.Channels {
		out = append(out, ch.Members...)
		out = append(out, ch.CreatedBy)
	}
	for _, m := range c.Messages {
		out = append(out, m.Author)
	}
	return out
}

// ChannelWriter 呼叫端決定的部分
type ChannelWriter struct {
	// Actor 舊的「誰」字串(不是空的)→ actor id;各匯入的署名規則不同
	Actor func(raw string) (string, error)
	// BeforeMessage 每寫一則訊息前呼叫,done 是這個頻道已經寫了幾則;nil = 不用(測試模擬做到一半出錯)
	BeforeMessage func(done int) error
}

// Write 頻道、訊息與已讀照原本的順序寫進 tx(核心沒有頻道的匯入 API;編號由 store 重新指定,
// 舊編號本來就從 1 連續,通常不變;已讀依新編號換算),回傳頻道數。
// 組織已經有頻道就回錯誤。呼叫端負責授權,並把整個呼叫放在同一個交易(全有或全無)。
//
// 「誰」的欄位(成員、建立者、訊息作者、提及、已讀)都是 actor id,舊字串經 w.Actor 轉換。
// 兩個舊字串可能對到同一個 actor(例如 user:tim 與 tim):成員、提及去重,已讀取最大的
func (w ChannelWriter) Write(tx store.Store, org string, in Channels) (int, error) {
	if len(in.Channels) == 0 {
		return 0, nil
	}
	cur, err := tx.ListChannels(org)
	if err != nil {
		return 0, err
	}
	if len(cur) > 0 {
		return 0, fmt.Errorf("%s 已經有 %d 個頻道;匯入只在第一次搬資料時用", org, len(cur))
	}
	memo := map[string]string{}
	chs := slices.Clone(in.Channels)
	sort.SliceStable(chs, func(i, j int) bool { return chs[i].Number() < chs[j].Number() })
	ids := map[string]string{} // 舊頻道 id → 新的
	for _, c := range chs {
		old := c.ID
		if c.Members, err = w.whoList(memo, c.Members); err != nil {
			return 0, err
		}
		if c.CreatedBy, err = w.who(memo, c.CreatedBy, ""); err != nil {
			return 0, err
		}
		if c.UpdatedAt.IsZero() {
			c.UpdatedAt = c.CreatedAt
		}
		saved, err := tx.CreateChannel(org, c)
		if err != nil {
			return 0, err
		}
		ids[old] = saved.ID
	}
	nums, err := w.messages(tx, org, memo, ids, in.Messages)
	if err != nil {
		return 0, err
	}
	if err := w.reads(tx, org, memo, ids, nums, in.Reads); err != nil {
		return 0, err
	}
	return len(chs), nil
}

func (w ChannelWriter) who(memo map[string]string, raw, emptyAs string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = emptyAs
	}
	if raw == "" {
		return "", nil
	}
	if id, ok := memo[raw]; ok {
		return id, nil
	}
	id, err := w.Actor(raw)
	if err == nil {
		memo[raw] = id
	}
	return id, err
}

func (w ChannelWriter) whoList(memo map[string]string, raws []string) ([]string, error) {
	out, seen := []string{}, map[string]bool{}
	for _, r := range raws {
		id, err := w.who(memo, r, "")
		if err != nil {
			return nil, err
		}
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// messages 寫訊息,回傳「舊頻道 id → 舊號碼 → 新號碼」
func (w ChannelWriter) messages(tx store.Store, org string, memo, ids map[string]string, in []model.ChannelMessage) (map[string]map[int]int, error) {
	byCh := map[string][]model.ChannelMessage{}
	for _, m := range in {
		byCh[m.ChannelID] = append(byCh[m.ChannelID], m)
	}
	nums := map[string]map[int]int{}
	for old, list := range byCh {
		nid, ok := ids[old]
		if !ok {
			continue // 頻道不在了的訊息不搬
		}
		sort.SliceStable(list, func(i, j int) bool { return list[i].Number() < list[j].Number() })
		nums[old] = map[int]int{}
		for _, m := range list {
			n := m.Number()
			m.ChannelID = nid
			var err error
			if m.Mentions, err = w.whoList(memo, m.Mentions); err != nil {
				return nil, err
			}
			if m.Author, err = w.who(memo, m.Author, "mcp"); err != nil { // 沒署名的當舊的 mcp(本機使用者或 sys_legacy_mcp)
				return nil, err
			}
			if w.BeforeMessage != nil {
				if err := w.BeforeMessage(len(nums[old])); err != nil {
					return nil, err
				}
			}
			saved, err := tx.CreateChannelMessage(org, m)
			if err != nil {
				return nil, err
			}
			nums[old][n] = saved.Number()
		}
	}
	return nums, nil
}

// reads 寫已讀:lastRead 換成新號碼裡「原本號碼 <= lastRead」的最大值
func (w ChannelWriter) reads(tx store.Store, org string, memo, ids map[string]string, nums map[string]map[int]int, in []model.ChannelRead) error {
	type readKey struct{ ch, member string }
	reads := map[readKey]model.ChannelRead{}
	var order []readKey
	for _, r := range in {
		nid, ok := ids[r.ChannelID]
		if !ok {
			continue
		}
		member, err := w.who(memo, r.Member, "")
		if err != nil {
			return err
		}
		if member == "" {
			continue // 沒有成員的已讀沒有意義
		}
		last := 0
		for o, n := range nums[r.ChannelID] {
			if o <= r.LastRead && n > last {
				last = n
			}
		}
		r.ChannelID, r.LastRead, r.Member = nid, last, member
		k := readKey{nid, member}
		if cur, ok := reads[k]; !ok {
			order = append(order, k)
			reads[k] = r
		} else if r.LastRead > cur.LastRead {
			reads[k] = r
		}
	}
	for _, k := range order {
		if err := tx.SaveChannelRead(org, reads[k]); err != nil {
			return err
		}
	}
	return nil
}
