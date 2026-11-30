package runner

// approvals.go 擁有者在這台電腦上的兩種同意:
//   - 核可角色定義(omixor-runner approve):記在角色設定的 ApprovedRole,網頁改不了
//   - 開始指定任務(omixor-runner start):一次性,綁定當時看到的任務內容、連到的全部內容與角色定義,任一改了就失效;
//     執行中的 runner 下一輪領走(角色沒開自動執行也一樣)

import (
	"errors"
	"io/fs"
	"time"

	"omixor-core/model"
)

const (
	// StartApprovalsName 一次性同意的文件名稱(Store 的 name)
	StartApprovalsName = "agent-start-approvals.json"
	startApprovalTTL   = 24 * time.Hour
)

type startApproval struct {
	Digest string    `json:"digest"`
	At     time.Time `json:"at"`
}

type startApprovals struct {
	Tasks map[string]startApproval `json:"tasks"`
}

// startDigest 同意的範圍:任務裡會進到執行的內容、連到的全部內容(server 的 Origin.Digest)加上角色定義
func startDigest(t model.AgentTask, g model.Agent) string {
	notes := make([]string, len(t.Notes))
	for i, n := range t.Notes {
		notes[i] = n.Text
	}
	linked := ""
	if t.Origin != nil {
		linked = t.Origin.Digest
	}
	return digest([]any{t.ID, t.AgentID, t.Title, t.Instructions, t.Result, append([]string{}, t.Links...), notes, RoleDigest(g), linked})
}

func (a startApprovals) covers(t model.AgentTask, g model.Agent, now time.Time) bool {
	v, ok := a.Tasks[t.ID]
	return ok && now.Sub(v.At) < startApprovalTTL && v.Digest == startDigest(t, g)
}

// startApprovals 讀不到當作沒有同意過
func (r *Runner) startApprovals(org string) startApprovals {
	var a startApprovals
	if err := r.host.Read(org, StartApprovalsName, &a); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			r.deps.Logf("讀不到開始任務的同意:%v", err)
		}
		return startApprovals{}
	}
	return a
}

// updateStartApprovals 讀出、改、寫回;順便丟掉過期的
func (r *Runner) updateStartApprovals(org string, change func(map[string]startApproval)) error {
	r.cfgMu.Lock()
	defer r.cfgMu.Unlock()
	a := r.startApprovals(org)
	if a.Tasks == nil {
		a.Tasks = map[string]startApproval{}
	}
	for id, v := range a.Tasks {
		if r.deps.Now().Sub(v.At) >= startApprovalTTL {
			delete(a.Tasks, id)
		}
	}
	change(a.Tasks)
	return r.host.Write(org, StartApprovalsName, a)
}

// PreviewStart 待領取任務的全部內容(approve、start 指令給擁有者看的)
func (r *Runner) PreviewStart(org, taskID string) (*model.TaskPreview, error) {
	v, err := r.host.Preview(org, taskID)
	if err != nil {
		return nil, UserError{"看不到任務 " + taskID + " 的內容(server 太舊的話沒有預覽):" + err.Error()}
	}
	if v.Task.Status != "queued" {
		return nil, UserError{"找不到待領取的任務 " + taskID}
	}
	if !v.Agent.Active {
		return nil, UserError{"角色 " + v.Agent.ID + " 已停用,不能啟動它的任務"}
	}
	return v, nil
}

// ApproveStart 同意開始(v 是擁有者剛看過的那一份)。能碰檔案的角色要有涵蓋全部相關內容的雜湊
func (r *Runner) ApproveStart(org string, v model.TaskPreview) error {
	cfg, err := r.LoadConfig(org)
	if err != nil {
		return err
	}
	if v.ContentDigest == "" && cfg.Agents[v.Task.AgentID].elevated() {
		return UserError{v.Task.ID + " 相關的內容太多,沒辦法整份確認;請拆小任務或減少相關連結"}
	}
	t := v.Task
	t.Origin = &model.TaskOrigin{Digest: v.ContentDigest}
	return r.updateStartApprovals(org, func(m map[string]startApproval) {
		m[t.ID] = startApproval{Digest: startDigest(t, v.Agent), At: r.deps.Now()}
	})
}

func (r *Runner) dropStartApproval(org, taskID string) {
	if err := r.updateStartApprovals(org, func(m map[string]startApproval) { delete(m, taskID) }); err != nil {
		r.deps.Logf("清掉 %s 的開始同意失敗:%v", taskID, err)
	}
}

// Agent 依 id 找角色(找不到回 UserError)
func (r *Runner) Agent(org, id string) (model.Agent, error) {
	if g := r.findAgent(org, id); g != nil {
		return *g, nil
	}
	return model.Agent{}, UserError{"找不到角色 " + id + "(或讀不到角色清單)"}
}

// ApproveRole 核可 g 目前的定義(g 是擁有者剛看過的那一份)
func (r *Runner) ApproveRole(org string, g model.Agent) error {
	return r.updateConfig(org, func(f ConfigFile) bool {
		c, ok := f.Agents[g.ID]
		if !ok {
			c = Config{TimeoutMinutes: defaultTimeout}
		}
		c.ApprovedRole = RoleDigest(g)
		f.Agents[g.ID] = c
		return true
	})
}

// RoleApproved 目前的定義是核可過的版本
func (c Config) RoleApproved(g model.Agent) bool { return c.ApprovedRole == RoleDigest(g) }

// NeedsRoleApproval 這個角色要核可定義才會自動執行
func (c Config) NeedsRoleApproval(g model.Agent) bool { return c.elevated() && !c.RoleApproved(g) }
