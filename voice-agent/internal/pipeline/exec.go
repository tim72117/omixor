package pipeline

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"omixor-core/redact"
)

// Spec 要執行的外部指令
type Spec struct {
	Name      string
	Args      []string
	Dir       string
	Env       []string // 完整的環境(不繼承目前程序的)
	MaxOutput int      // 輸出保留上限(位元組),超過的丟掉
}

// Output 指令的結果
type Output struct {
	Code      int    // 結束碼;被終止或沒跑起來是 -1
	Combined  string // stdout 與 stderr 依序合併
	Stderr    string
	Truncated bool  // 輸出超過上限被截掉
	StartErr  error // 沒跑起來(找不到程式…)
}

// Cmd 外部程式執行者;ctx 取消(逾時、租約丟失、代理結束)時要終止整個行程樹。測試換成假的
type Cmd interface {
	Run(ctx context.Context, s Spec) Output
}

// ExecCmd 真的執行
type ExecCmd struct{}

// capBuf 只留前 max 位元組、其餘丟掉(over 記下有丟)但照常回報寫入成功(不能讓子行程卡在寫入)
type capBuf struct {
	mu   sync.Mutex
	max  int
	b    bytes.Buffer
	over bool
}

func (c *capBuf) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	room := max(c.max-c.b.Len(), 0)
	if len(p) > room {
		c.over = true
	}
	c.b.Write(p[:min(room, len(p))])
	return len(p), nil
}

func (c *capBuf) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.b.String()
}

func (c *capBuf) truncated() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.over
}

func (ExecCmd) Run(ctx context.Context, s Spec) Output {
	limit := s.MaxOutput
	if limit <= 0 {
		limit = 4 << 20
	}
	all := &capBuf{max: limit}
	errb := &capBuf{max: 64 << 10}
	cmd := exec.Command(s.Name, s.Args...)
	cmd.Dir, cmd.Env = s.Dir, s.Env
	cmd.Stdout = all
	cmd.Stderr = io.MultiWriter(all, errb)
	prepare(cmd)
	if err := cmd.Start(); err != nil {
		return Output{Code: -1, StartErr: err}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		kill(cmd)
		select {
		case err = <-done:
		case <-time.After(10 * time.Second): // 孫行程抓著管線不放:不再等輸出
			err = errors.New("行程沒有在 10 秒內結束")
		}
	}
	code := 0
	if err != nil {
		code = -1
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() >= 0 {
			code = ee.ExitCode()
		}
	}
	return Output{Code: code, Combined: all.String(), Stderr: errb.String(), Truncated: all.truncated()}
}

// ---- 環境 ----

// 只傳這些環境變數給 npm run voice(不繼承整個環境,尤其不帶 OMIXOR_*:登入 token 不該進 shuttle 的程序)。
// Gemini、GCS 的金鑰是 shuttle 專案自己的環境(shell 設定或它的 .env),要靠下面的前綴帶進來。
var (
	envNames = map[string]bool{"HOME": true, "USER": true, "LOGNAME": true, "SHELL": true, "LANG": true, "TERM": true, "TMPDIR": true, "TMP": true, "TEMP": true,
		"TZ": true, "HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true, "ALL_PROXY": true, "SSL_CERT_FILE": true, "SSL_CERT_DIR": true,
		"SYSTEMROOT": true, "USERPROFILE": true, "APPDATA": true, "LOCALAPPDATA": true, "PATHEXT": true, "COMSPEC": true, "PROGRAMFILES": true}
	envPrefixes = []string{"LC_", "XDG_", "NODE_", "NPM_", "NVM_", "GEMINI_", "GOOGLE_", "GCLOUD_", "CLOUDSDK_", "GCS_", "VOICE_", "SHUTTLE_", "TTS_"}
)

// BuildEnv 從 environ 挑出要傳的變數,PATH 用 path,另加 NO_COLOR=1、FORCE_COLOR=0(同舊版)
func BuildEnv(environ []string, path string) []string {
	var out []string
	for _, kv := range environ {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		uk := strings.ToUpper(k)
		if strings.HasPrefix(uk, "OMIXOR_") || uk == "PATH" || uk == "NO_COLOR" || uk == "FORCE_COLOR" {
			continue
		}
		keep := envNames[uk]
		for _, p := range envPrefixes {
			keep = keep || strings.HasPrefix(uk, p)
		}
		if keep {
			out = append(out, kv)
		}
	}
	return append(out, "PATH="+path, "NO_COLOR=1", "FORCE_COLOR=0")
}

var (
	loginPathOnce sync.Once
	loginPath     string
)

// LoginPATH 向登入 shell 要一份完整的 PATH(從終端機以外啟動時 npm 才找得到),後面接常見位置(同舊版)。算一次就快取
func LoginPATH() string {
	loginPathOnce.Do(func() {
		home, _ := os.UserHomeDir()
		fallback := strings.Join([]string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin", filepath.Join(home, ".local", "bin")}, ":")
		loginPath = fallback
		if runtime.GOOS == "windows" {
			loginPath = os.Getenv("PATH")
			return
		}
		sh := os.Getenv("SHELL")
		if sh == "" {
			sh = "/bin/zsh"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, sh, "-lc", `printf %s "$PATH"`).Output()
		if s := strings.TrimSpace(string(out)); err == nil && s != "" {
			loginPath = s + ":" + fallback
		}
	})
	return loginPath
}

// lookPath 在 pathVar(以 : 或 ; 分隔)裡找可執行檔;name 含路徑分隔字元就直接用
func lookPath(name, pathVar string) (string, error) {
	if strings.ContainsRune(name, filepath.Separator) || strings.Contains(name, "/") {
		return name, nil
	}
	for _, d := range filepath.SplitList(pathVar) {
		if d == "" {
			continue
		}
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && (runtime.GOOS == "windows" || st.Mode()&0o111 != 0) {
			return p, nil
		}
	}
	return "", errors.New("在 PATH 找不到 " + name + "(安裝 Node.js,或 omixor-voice-agent config command <npm 的完整路徑>)")
}

// ---- 遮蔽機密 ----

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`omx_[A-Za-z0-9_\-]{8,}`),
	regexp.MustCompile(`AIza[0-9A-Za-z_\-]{20,}`),
	regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._\-]{16,}`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`),
}

// redactor 把輸出裡的機密換成 ***:傳給子行程的環境裡「名稱像金鑰」的值(core/redact.EnvValues),加上常見的 token 樣式
type redactor struct{ secrets []string }

func newRedactor(env []string) redactor { return redactor{secrets: redact.EnvValues(env)} }

func (r redactor) apply(s string) string {
	for _, v := range r.secrets {
		s = strings.ReplaceAll(s, v, "***")
	}
	for i, re := range secretPatterns {
		if i == 2 {
			s = re.ReplaceAllString(s, "${1}***")
		} else {
			s = re.ReplaceAllString(s, "***")
		}
	}
	return s
}
