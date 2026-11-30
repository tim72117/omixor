package office

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// office3d 資料夾:OMIXOR_OFFICE_DIR(Configure 讀進來,見 vars.go),否則依序找
//
//	<執行檔>/../../office3d(server/bin/omixor-local → repo/office3d)、<執行檔>/../office3d、<執行檔>/office3d、
//	<工作目錄>/office3d、<工作目錄>/../office3d
//
// 有 places.json 才算找到。找不到時 state 回 available=false、命令回 503、靜態檔回 404,並記 log(不影響伺服器啟動)。

// ErrNoDir 找不到 office3d 資料夾(訊息會回給 MCP 工具的 LLM,所以是英文且不含路徑)
var ErrNoDir = errors.New("the virtual office assets (office3d with places.json) were not found on this server")

// AgentInfo places.json 的 agents[]
type AgentInfo struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Aliases []string `json:"aliases"`
	Seat    string   `json:"seat"`
	Zone    string   `json:"zone"`
}

// PlaceInfo places.json 的 places[](只取需要的欄位)
type PlaceInfo struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	Name    string    `json:"name"`
	Owner   string    `json:"owner,omitempty"`
	Aliases []string  `json:"aliases"`
	Pos     []float64 `json:"position"`
}

// Catalog 角色與地點(places.json)
type Catalog struct {
	Agents []AgentInfo
	Places []PlaceInfo
	p      *parser
}

func (c *Catalog) agent(id string) *AgentInfo {
	for i := range c.Agents {
		if c.Agents[i].ID == id {
			return &c.Agents[i]
		}
	}
	return nil
}

func (c *Catalog) place(id string) *PlaceInfo {
	for i := range c.Places {
		if c.Places[i].ID == id {
			return &c.Places[i]
		}
	}
	return nil
}

func parseCatalog(b []byte) (*Catalog, error) {
	var raw struct {
		Agents []AgentInfo `json:"agents"`
		Places []PlaceInfo `json:"places"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("places.json is malformed: %w", err)
	}
	c := &Catalog{}
	for _, a := range raw.Agents {
		if a.ID == "" {
			continue
		}
		if a.Name == "" {
			a.Name = a.ID
		}
		c.Agents = append(c.Agents, a)
	}
	for _, p := range raw.Places {
		if p.ID == "" {
			continue
		}
		if p.Name == "" {
			p.Name = p.ID
		}
		c.Places = append(c.Places, p)
	}
	if len(c.Agents) == 0 || len(c.Places) == 0 {
		return nil, errors.New("places.json has no agents or places")
	}
	c.p = newParser(c.Agents, c.Places)
	return c, nil
}

// candidateDirs 預設要找的位置(不含環境變數)
func candidateDirs() []string {
	var out []string
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		d := filepath.Dir(exe)
		out = append(out, filepath.Join(d, "..", "..", "office3d"), filepath.Join(d, "..", "office3d"), filepath.Join(d, "office3d"))
	}
	if wd, err := os.Getwd(); err == nil {
		out = append(out, filepath.Join(wd, "office3d"), filepath.Join(wd, "..", "office3d"))
	}
	return out
}

func validDir(d string) bool {
	st, err := os.Stat(filepath.Join(d, "places.json"))
	return err == nil && st.Mode().IsRegular()
}

// ResolveDir 依 OMIXOR_OFFICE_DIR 或預設位置找 office3d 資料夾
func ResolveDir() (string, error) {
	if d := configuredDir(); d != "" {
		abs, err := filepath.Abs(d)
		if err == nil && validDir(abs) {
			return abs, nil
		}
		return "", ErrNoDir // 指到沒有 places.json 的地方就是找不到(不改找別處);設定值記在 log,不回給用戶端
	}
	for _, d := range candidateDirs() {
		if validDir(d) {
			abs, err := filepath.Abs(d)
			if err != nil {
				continue
			}
			return abs, nil
		}
	}
	return "", ErrNoDir
}

// newDirSource fixed 非空 = 固定用這個資料夾(測試用),否則用 ResolveDir
func newDirSource(fixed string, logf func(string, ...any)) *dirSource {
	return &dirSource{fixed: fixed, logf: logf, retryGap: 10 * time.Second}
}

// dirSource 找資料夾並快取;找不到時每 10 秒才重找一次,log 只在狀態改變時記
type dirSource struct {
	mu       sync.Mutex
	fixed    string // 測試或呼叫端指定
	dir      string
	lastErr  error
	triedAt  time.Time
	logged   bool
	catalog  *Catalog
	catMod   time.Time
	catSize  int64
	catErr   error
	logf     func(string, ...any)
	retryGap time.Duration
}

func (s *dirSource) logfn(format string, a ...any) {
	if s.logf != nil {
		s.logf(format, a...)
		return
	}
	log.Printf(format, a...)
}

// Dir office3d 資料夾
func (s *dirSource) Dir() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dirLocked()
}

func (s *dirSource) dirLocked() (string, error) {
	if s.fixed != "" {
		if !validDir(s.fixed) {
			return "", ErrNoDir
		}
		return s.fixed, nil
	}
	if s.dir != "" && validDir(s.dir) {
		return s.dir, nil
	}
	if s.dir == "" && !s.triedAt.IsZero() && time.Since(s.triedAt) < s.retryGap {
		return "", s.lastErr
	}
	s.triedAt = time.Now()
	d, err := ResolveDir()
	if err != nil {
		s.dir, s.lastErr = "", err
		if !s.logged {
			s.logfn("office plugin: %v (OMIXOR_OFFICE_DIR=%q); the viewer files answer 404 and commands answer 503", err, configuredDir())
			s.logged = true
		}
		return "", err
	}
	if s.dir != d {
		s.logfn("office plugin: assets in %s", d)
	}
	s.dir, s.lastErr, s.logged = d, nil, false
	return d, nil
}

// catalogError 角色與地點(places.json)讀不到:找不到資料夾、檔案壞了。訊息是英文、不含路徑(會回給用戶端與 MCP 工具的 LLM)
type catalogError struct{ err error }

func (e catalogError) Error() string { return e.err.Error() }
func (e catalogError) Unwrap() error { return e.err }

// Catalog places.json(檔案改了會重讀)
func (s *dirSource) Catalog() (*Catalog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.catalogLocked()
	if err != nil {
		return nil, catalogError{err}
	}
	return c, nil
}

func (s *dirSource) catalogLocked() (*Catalog, error) {
	d, err := s.dirLocked()
	if err != nil {
		return nil, err
	}
	p := filepath.Join(d, "places.json")
	st, err := os.Stat(p)
	if err != nil {
		s.logfn("office plugin: %v", err)
		return nil, errPlacesUnreadable
	}
	if s.catalog != nil && st.ModTime().Equal(s.catMod) && st.Size() == s.catSize {
		return s.catalog, nil
	}
	if s.catErr != nil && st.ModTime().Equal(s.catMod) && st.Size() == s.catSize {
		return nil, s.catErr
	}
	b, err := os.ReadFile(p)
	if err != nil {
		s.logfn("office plugin: %v", err)
		return nil, errPlacesUnreadable
	}
	s.catMod, s.catSize = st.ModTime(), st.Size()
	c, err := parseCatalog(b)
	if err != nil {
		s.catalog, s.catErr = nil, err
		s.logfn("office plugin: %v", err)
		return nil, err
	}
	s.catalog, s.catErr = c, nil
	return c, nil
}

var errPlacesUnreadable = errors.New("places.json cannot be read")
