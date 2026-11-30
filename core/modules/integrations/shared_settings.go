package integrations

import (
	"omixor-core/model"
)

// GitHub、GitLab 設定共用的存取與寫入流程(存在 store 的通用組織設定文件;GCP 另有自己的 Settings 儲存,不走這裡)。
// 差別只在設定的欄位,所以用 settingsKind 描述各型別怎麼補預設、怎麼蓋「存過、誰改的」,流程只寫一份。

type settingsKind[T any] struct {
	kind    string                                                                  // store 文件的 kind
	blank   func() T                                                                // 沒存過時的預設
	fill    func(*T)                                                                // 讀出來後補欄位(nil 清單 → 空清單)
	clone   func(T) T                                                               // 深拷貝
	stamp   func(x *T, saved bool, at *model.Time, by string, who *model.ActorView) // 設定 Saved、UpdatedAt、UpdatedBy、UpdatedByActor
	stampOf func(x T) (at *model.Time, by string)                                   // 讀出 UpdatedAt、UpdatedBy
}

var (
	githubKind = settingsKind[GitHubSettings]{
		kind:  kindGitHub,
		blank: func() GitHubSettings { return GitHubSettings{Repos: []string{}} },
		fill: func(x *GitHubSettings) {
			if x.Repos == nil {
				x.Repos = []string{}
			}
		},
		clone: GitHubSettings.Clone,
		stamp: func(x *GitHubSettings, saved bool, at *model.Time, by string, who *model.ActorView) {
			x.Saved, x.UpdatedAt, x.UpdatedBy, x.UpdatedByActor = saved, at, by, who
		},
		stampOf: func(x GitHubSettings) (*model.Time, string) { return x.UpdatedAt, x.UpdatedBy },
	}
	gitlabKind = settingsKind[GitLabSettings]{
		kind:  kindGitLab,
		blank: func() GitLabSettings { return GitLabSettings{Projects: []string{}} },
		fill: func(x *GitLabSettings) {
			if x.Projects == nil {
				x.Projects = []string{}
			}
		},
		clone: GitLabSettings.Clone,
		stamp: func(x *GitLabSettings, saved bool, at *model.Time, by string, who *model.ActorView) {
			x.Saved, x.UpdatedAt, x.UpdatedBy, x.UpdatedByActor = saved, at, by, who
		},
		stampOf: func(x GitLabSettings) (*model.Time, string) { return x.UpdatedAt, x.UpdatedBy },
	}
)

// loadSettings 讀組織的設定;沒存過回空白預設(Saved = false)
func loadSettings[T any](s *Service, org string, k settingsKind[T]) (T, error) {
	var x T
	ok, at, by, who, err := s.getDoc(org, k.kind, &x)
	if err != nil {
		var zero T
		return zero, err
	}
	if !ok {
		return k.blank(), nil
	}
	k.fill(&x)
	k.stamp(&x, true, at, by, who)
	return x, nil
}

// commitSettings 蓋上修改者與時間後存起來,回傳給呼叫端看的版本(存的是 actor id,回的是相容字串與 actor 物件)
func commitSettings[T any](s *Service, org string, k settingsKind[T], p *model.Principal, x T) (T, error) {
	now := s.Svc.NowTime()
	k.stamp(&x, true, &now, s.Svc.WhoActor(p), nil)
	d := k.clone(x)
	k.stamp(&d, false, nil, "", nil) // 存的內容是設定本身,和以前 PG 存的一樣
	at, by := k.stampOf(x)
	if err := s.saveDoc(org, k.kind, d, at, by); err != nil {
		var zero T
		return zero, err
	}
	by, who := s.Svc.WhoPresent(by)
	k.stamp(&x, true, at, by, who)
	return x, nil
}

// getSettings 成員讀
func getSettings[T any](s *Service, k settingsKind[T]) func(p *model.Principal, org string) (*T, error) {
	return func(p *model.Principal, org string) (*T, error) {
		if err := s.Svc.RequireViewer(p, org); err != nil {
			return nil, err
		}
		x, err := loadSettings(s, org, k)
		if err != nil {
			return nil, err
		}
		return &x, nil
	}
}

// adminLoad 組織管理員改設定的開頭:檢查權限、上鎖、讀目前的設定。回傳的 unlock 要在結束時呼叫
func adminLoad[T any](s *Service, p *model.Principal, org string, k settingsKind[T]) (cur T, unlock func(), err error) {
	if err = s.Svc.RequireOrgAdmin(p, org); err != nil {
		return cur, nil, err
	}
	unlock = s.lock()
	if cur, err = loadSettings(s, org, k); err != nil {
		unlock()
		return cur, nil, err
	}
	return cur, unlock, nil
}
