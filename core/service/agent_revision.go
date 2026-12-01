// agent_revision.go 角色修改的樂觀鎖:角色是整筆取代,編輯畫面開著的期間別人改過就不能直接蓋掉。
// 沒有版本欄位,用內容的摘要(和 runner 設定的 baseRevision 同樣做法);只有 REST 回應帶它,model.Agent 與資料庫不變。

package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"omixor-core/model"
)

// AgentWithRevision REST 回應的角色:多帶 revision(儲存時當 baseRevision 帶回來)
type AgentWithRevision struct {
	model.Agent
	Revision string `json:"revision"`
}

// WithRevision 算好版本的角色。g 要是呼叫者看到的那份(看不到的受限專案已經濾掉)
func WithRevision(g model.Agent) AgentWithRevision {
	return AgentWithRevision{Agent: g, Revision: agentRevision(g)}
}

// agentRevision 能編輯的內容的摘要。排程自己會改的 lastRunAt,以及 createdAt、actorId 不算(不然排程一跑就衝突)
func agentRevision(g model.Agent) string {
	routines := slices.Clone(g.Routines)
	for i := range routines {
		routines[i].CreatedAt, routines[i].LastRunAt = model.Time{}, nil
	}
	if len(routines) == 0 {
		routines = nil
	}
	access := g.DocAccess
	if len(access) == 0 {
		access = nil
	}
	b, _ := json.Marshal([]any{g.Name, g.Role, g.Symbol, g.Color, g.Instructions, g.Active, routines, access}) // map 的 key 會排序
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// checkAgentRevision base 是讀到的版本;cur 是現在存的(呼叫者看到的那份,nil = 已經刪掉)。不一樣回 409,
// Data:code = agentChanged,還在的話多帶 current(目前的角色與版本)
func checkAgentRevision(id, base string, cur *model.Agent) error {
	if cur == nil {
		return &Error{Code: 409, Msg: "角色 " + id + " 已經被刪除,這次沒有儲存", Data: map[string]any{"code": "agentChanged"}}
	}
	now := WithRevision(*cur)
	if now.Revision == base {
		return nil
	}
	return &Error{Code: 409, Msg: "角色 " + id + " 在你讀取之後被別人改過了,這次沒有儲存",
		Data: map[string]any{"code": "agentChanged", "current": now}}
}

// keepRoutineHistory 例行任務的建立與上次排程時間以現在存的為準:帶版本存檔的人手上的可能是舊的,寫回去排程會重跑
func keepRoutineHistory(next, cur []model.AgentRoutine) {
	for i := range next {
		if k := slices.IndexFunc(cur, func(r model.AgentRoutine) bool { return r.ID == next[i].ID }); k >= 0 {
			next[i].CreatedAt, next[i].LastRunAt = cur[k].CreatedAt, cur[k].LastRunAt
		}
	}
}
