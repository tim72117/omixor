// Package host 是 runner.Host 的實作:用使用者 token 連 omixor server 的 REST(core/client),
// 設定與日誌存在 runner 自己的本機資料夾(internal/store)。
package host

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"omixor-core/client"
	"omixor-core/model"
	"omixor-core/rnd"
	"omixor-core/service"

	"omixor-runner/internal/runner"
	"omixor-runner/internal/store"
)

const featureCacheTTL = 30 * time.Second

// Server 連 omixor server 的宿主。Client 是 nil(沒登入、離線的 config / log 指令)時,要連網的方法回錯誤
type Server struct {
	store.Dir
	Client *client.Client
	// URL server 網址;Endpoint 角色端點網址(空白 = URL + /mcp/agent);Org 迴圈照看的組織
	URL, Endpoint, Org string
	Logf               func(format string, args ...any)

	dirty atomic.Bool
	mu    sync.Mutex
	featT time.Time
	featV bool
}

var (
	_ runner.Host     = (*Server)(nil)
	_ runner.Reporter = (*Server)(nil)
)

var errOffline = errors.New("還沒登入 omixor server:先執行 omixor-runner login")

func (s *Server) cl() (*client.Client, error) {
	if s.Client == nil {
		return nil, errOffline
	}
	return s.Client, nil
}

func (s *Server) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

func (s *Server) CurrentOrg() string { return s.Org }

// FeatureEnabled 組織的系統設定有沒有開「自動執行」(30 秒快取);讀不到或清單沒有這個功能都當作關(不領任務)
func (s *Server) FeatureEnabled(org string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.featT) < featureCacheTTL {
		return s.featV
	}
	on := false
	if cl, err := s.cl(); err == nil {
		if v, err := cl.GetSystemSettings(org); err != nil {
			s.logf("讀不到系統設定,先不領任務:%v", err)
		} else {
			for _, f := range v.Features {
				if f.Key == runner.Feature {
					on = f.Enabled
				}
			}
		}
	}
	s.featT, s.featV = time.Now(), on
	return on
}

func (s *Server) Agents(org string) []model.Agent {
	cl, err := s.cl()
	if err != nil {
		return nil
	}
	l, err := cl.ListAgents(org)
	if err != nil {
		s.logf("讀不到角色:%v", err)
		return nil
	}
	return l
}

func (s *Server) QueuedTasks(org string) []model.AgentTask {
	cl, err := s.cl()
	if err != nil {
		return nil
	}
	l, err := cl.ListAgentTasks(org, service.TaskFilter{Status: "queued", Origin: true})
	if err != nil {
		s.logf("讀不到任務:%v", err)
		return nil
	}
	return l
}

// Claim 以登入的使用者領取(by 沒有用:領取者就是 token 的主人)
func (s *Server) Claim(org string, in service.ClaimInput, _ any) (*service.ClaimResult, error) {
	cl, err := s.cl()
	if err != nil {
		return nil, err
	}
	res, err := cl.ClaimTask(org, in)
	return res, asServiceError(err)
}

func (s *Server) GetTask(org, id string) (*model.AgentTask, error) {
	cl, err := s.cl()
	if err != nil {
		return nil, err
	}
	return cl.GetAgentTask(org, id)
}

func (s *Server) Preview(org, id string) (*model.TaskPreview, error) {
	cl, err := s.cl()
	if err != nil {
		return nil, err
	}
	v, err := cl.PreviewTask(org, id)
	return v, asServiceError(err)
}

func (s *Server) Release(org, id, reason string) error {
	cl, err := s.cl()
	if err != nil {
		return err
	}
	_, err = cl.ReleaseTask(org, id, reason)
	return err
}

func (s *Server) Report(org, id string, in service.TaskReport) (*model.AgentTask, error) {
	cl, err := s.cl()
	if err != nil {
		return nil, err
	}
	return cl.ReportTask(org, id, in)
}

func (s *Server) WorkerReport(org, id, code string, in service.TaskReport) (*model.AgentTask, error) {
	cl, err := s.cl()
	if err != nil {
		return nil, err
	}
	return cl.WorkerReport(org, id, code, in)
}

// AgentEndpoint 角色端點:設定的 Endpoint,否則 server 網址 + /mcp/agent
func (s *Server) AgentEndpoint() string {
	if s.Endpoint != "" {
		return s.Endpoint
	}
	return strings.TrimRight(s.URL, "/") + "/mcp/agent"
}

// ProtectedDirs 工作資料夾不能包住:omixor 的登入資料(~/.config/omixor)與 runner 自己的資料夾
func (s *Server) ProtectedDirs() []string { return runner.DefaultProtectedDirs(s.Root) }

// Changed 只記「有變動」,由程序的狀態寫入迴圈(TakeDirty)去寫 state.json
func (s *Server) Changed()                                  { s.dirty.Store(true) }
func (s *Server) Subscribe() (<-chan struct{}, func())      { return nil, nil }
func (s *Server) RoleFinished(model.Agent, model.AgentTask) {}

// TakeDirty 取走「有變動」旗標
func (s *Server) TakeDirty() bool { return s.dirty.Swap(false) }

// RemoteStartAllowed 本機設定,每次現讀(執行中改設定馬上生效);讀不到當作關
func (s *Server) RemoteStartAllowed() bool {
	set, err := s.LoadSettings()
	return err == nil && set.RemoteStart
}

// LogUploadAllowed 本機設定,每次現讀;讀不到當作關(寧可少送)
func (s *Server) LogUploadAllowed() bool {
	set, err := s.LoadSettings()
	return err == nil && !set.LogUploadOff
}

// Sync 回報狀態與紀錄。runner id 存在本機設定;server 說這個 id 是別人的(同一台換人登入)就換一個新的,下次再報
func (s *Server) Sync(org string, in service.RunnerSyncInput) (*service.RunnerSyncResult, error) {
	cl, err := s.cl()
	if err != nil {
		return nil, err
	}
	set, err := s.LoadSettings()
	if err != nil {
		return nil, err
	}
	if set.RunnerID == "" {
		if set.RunnerID, err = rnd.URLSafe(12); err != nil {
			return nil, err
		}
		if err := s.SaveSettings(set); err != nil {
			return nil, err
		}
	}
	if in.Name, err = os.Hostname(); err != nil {
		in.Name = ""
	}
	res, err := cl.SyncRunner(org, set.RunnerID, in)
	var ce *client.Error
	if errors.As(err, &ce) && ce.Data["code"] == service.RunnerOwnedCode {
		set.RunnerID = ""
		if serr := s.SaveSettings(set); serr != nil {
			return nil, serr
		}
	}
	return res, asServiceError(err)
}

// asServiceError client.Error → service.Error:runner 用 service.Code(err) == 409 判斷「被別人領走」
func asServiceError(err error) error {
	if err == nil {
		return nil
	}
	var ce *client.Error
	if errors.As(err, &ce) && ce.Status != 0 {
		return &service.Error{Code: ce.Status, Msg: ce.Msg, Data: ce.Data}
	}
	return fmt.Errorf("%w", err)
}
