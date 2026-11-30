package runner

// gate.go 能不能不經人工就執行一個任務(判斷在本機,在領取之前,領到之後再核一次)。
//
// 角色在這台有工作資料夾或 allowBash(= 能碰檔案、能跑指令)時,只自動執行出自擁有者(登入 runner 的人)的任務:
//   - 任務來源由 server 提供(model.TaskOrigin,依登入的人算);沒提供(舊版 server)當作不能證明
//   - 角色定義(名稱、職責、指示、例行任務:會進系統提示詞或任務內容)要和擁有者在本機核可的版本一樣
//     (omixor-runner approve);改過就等重新核可,不管是誰改的
//   - 例行任務排的任務,標題與說明要和目前(= 核可過)的例行任務一樣
//
// 這些角色領取時要求受限的角色憑證(ClaimInput.OwnerOnly):別人寫的留言、訊息讀不到(core/service/restricted.go)
//
// 其他任務等擁有者明確開始:網頁的啟動(要 config remote on;StartConfirmed,綁定網頁上看到的版本)或本機的
// omixor-runner start(approvals.go,綁定終端機上看到的版本)。
// 沒有工作資料夾與 allowBash 的角色照舊自動執行。
//
// 前提:server 可信。惡意或被攻破的 server 可以偽造來源,不在這個機制的範圍(本機核可只擋得住角色定義被改)。

import (
	"slices"

	"omixor-core/model"
)

// elevated 這個角色在這台能碰檔案或跑指令
func (c Config) elevated() bool { return c.Workdir != "" || c.AllowBash }

// RoleDigest 角色定義的版本(server 的預覽與網頁比對用同一個,model.RoleDigest)
func RoleDigest(g model.Agent) string { return model.RoleDigest(g) }

func digest(v any) string { return model.ShortDigest(v) }

// holdReason 這個任務為什麼不能自動執行(model.Hold*、model.Origin*);"" = 可以
func holdReason(c Config, g model.Agent, t model.AgentTask) string {
	if !c.elevated() {
		return ""
	}
	o := t.Origin
	switch {
	case o == nil:
		return model.HoldServer
	case !o.Mine && !(o.Routine && t.RoutineID != nil):
		if o.Reason == "" || !slices.Contains(model.HoldReasons, o.Reason) {
			return model.OriginUnknown
		}
		return o.Reason
	case o.Digest == "": // 沒有內容雜湊的 server 也不會限制角色憑證讀什麼
		return model.HoldServer
	case c.ApprovedRole == "" || c.ApprovedRole != RoleDigest(g):
		return model.HoldRole
	case t.RoutineID != nil && !matchesRoutine(g, t):
		return model.HoldRoutine
	}
	return ""
}

// matchesRoutine 任務的內容就是角色目前那個例行任務的內容(排進來之後定義改過、又改回去的舊任務過不了)
func matchesRoutine(g model.Agent, t model.AgentTask) bool {
	return len(t.Links) == 0 && slices.ContainsFunc(g.Routines, func(r model.AgentRoutine) bool {
		return r.ID == *t.RoutineID && r.Title == t.Title && r.Instructions == t.Instructions
	})
}

// HoldText 原因的說明(status、start 指令用)
func HoldText(reason string) string {
	switch reason {
	case model.OriginUnknown:
		return "不能確認是你派的(角色或系統建立、轉移、匯入、升級前的任務)"
	case model.OriginOthers:
		return "有其他人派工、寫過內容,或角色寫過回報"
	case model.OriginLinked:
		return "連到的 Issue 或任務有其他人或角色寫的內容"
	case model.HoldServer:
		return "server 版本太舊,沒有提供任務來源"
	case model.HoldRoutine:
		return "例行任務的內容和目前的定義不一樣"
	case model.HoldRole:
		return "角色定義還沒在這台核可(omixor-runner approve <角色>)"
	}
	return reason
}

// Held 一個等擁有者開始的任務
type Held struct {
	Task   model.AgentTask
	Reason string
}

// Held 開了自動執行、但要等擁有者開始的待領取任務(已經用 omixor-runner start 同意的不算)
func (r *Runner) Held(org string) ([]Held, error) {
	cfg, err := r.LoadConfig(org)
	if err != nil {
		return nil, err
	}
	gated := false
	for _, c := range cfg.Agents {
		gated = gated || (c.AutoRun && c.elevated())
	}
	if !gated { // 沒有要把關的角色就不多打 server
		return nil, nil
	}
	approvals, agents := r.startApprovals(org), r.agentsByID(org)
	var out []Held
	for _, t := range r.host.QueuedTasks(org) {
		c, g := cfg.Agents[t.AgentID], agents[t.AgentID]
		if t.Status != "queued" || !c.AutoRun || !g.Active || approvals.covers(t, g, r.deps.Now()) {
			continue
		}
		if reason := holdReason(c, g, t); reason != "" {
			out = append(out, Held{Task: t, Reason: reason})
		}
	}
	return out, nil
}

func (r *Runner) agentsByID(org string) map[string]model.Agent {
	out := map[string]model.Agent{}
	for _, g := range r.host.Agents(org) {
		out[g.ID] = g
	}
	return out
}
