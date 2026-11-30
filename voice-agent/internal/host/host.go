// Package host 是 pipeline.Host 的實作:用使用者 token 連 omixor server 的 REST(core/client),
// 只用旁白代理協定的兩條路由,加上 /api/auth/me 檢查登入。
package host

import (
	"errors"
	"fmt"
	"net/url"

	"omixor-core/client"

	"omixor-voice-agent/internal/pipeline"
)

// Server 連 omixor server 的宿主
type Server struct {
	Client *client.Client
	URL    string // server 網址(給畫面顯示)
	Org    string
}

var _ pipeline.Host = (*Server)(nil)

func (s *Server) base() (string, error) {
	if s.Client == nil {
		return "", errors.New("還沒登入 omixor server:先執行 omixor-voice-agent login")
	}
	if s.Org == "" {
		return "", errors.New("還沒指定組織:omixor-voice-agent config org <組織>")
	}
	return "/api/orgs/" + url.PathEscape(s.Org) + "/integrations/voice/agent", nil
}

// Next POST agent/next。回應 {"job":null} 或 {"job":{…}};有沒有包 {"result":…} 都收(client 會拆)
func (s *Server) Next(agent string, caps []string) (*pipeline.Job, error) {
	b, err := s.base()
	if err != nil {
		return nil, err
	}
	if len(agent) > pipeline.MaxAgentName {
		agent = agent[:pipeline.MaxAgentName]
	}
	var out struct {
		Job *pipeline.Job `json:"job"`
	}
	if err := s.Client.Do("POST", b+"/next", map[string]any{"agent": agent, "caps": caps}, &out); err != nil {
		return nil, err
	}
	return out.Job, nil
}

// Report POST agent/jobs/{id}/report;409 回 pipeline.ErrLeaseLost。送出前檢查大小(client 不會幫忙擋)
func (s *Server) Report(id string, r pipeline.Report) error {
	b, err := s.base()
	if err != nil {
		return err
	}
	if !pipeline.ValidJobID(id) {
		return fmt.Errorf("工作 id 不合法:%q", id)
	}
	if err := checkSize(r); err != nil {
		return err
	}
	err = s.Client.Do("POST", b+"/jobs/"+url.PathEscape(id)+"/report", r, nil)
	if client.Status(err) == 409 {
		return fmt.Errorf("%w:%v", pipeline.ErrLeaseLost, err)
	}
	return err
}

// Whoami 目前登入的使用者(email)
func (s *Server) Whoami() (string, error) {
	if s.Client == nil {
		return "", errors.New("還沒登入 omixor server:先執行 omixor-voice-agent login")
	}
	m, err := s.Client.Me()
	if err != nil {
		return "", err
	}
	return m.User.Email, nil
}
