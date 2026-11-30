// Package pipetest 是測試用的假 shuttle 專案與假 npm(一支 shell 腳本,模擬 npm run voice 改 .voice.json、印出 GCS 網址),
// 不會呼叫 Gemini 或 GCS。只支援 Unix(有 /bin/sh);Windows 的測試要略過。
package pipetest

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Shuttle 假的旁白專案
type Shuttle struct {
	Root string // 專案根目錄(已解開符號連結)
	Web  string // Root/web(放 package.json,npm 在這裡執行)
	Live string // Root/web/src/content/live
	Out  string // 假 npm 把「參數、工作資料夾、環境」寫在這個檔案(給測試檢查)
	PID  string // 假 npm 的 sleep 模式把自己的 pid 寫在這個檔案
}

// Runs 假 npm 被執行了幾次
func (s Shuttle) Runs() int {
	b, _ := os.ReadFile(s.Out + ".runs")
	return strings.Count(string(b), "\n")
}

// ScriptRel 預設腳本的專案內相對路徑
const ScriptRel = "web/src/content/live/launch/1.voice.json"

// NewShuttle 建立假專案:web/package.json、live/launch/1.json(腳本)、live/launch/1.voice.json(舊清單,一段 old.mp3)
func NewShuttle(t *testing.T) Shuttle {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("假 npm 是 shell 腳本,Windows 略過")
	}
	base := t.TempDir()
	if r, err := filepath.EvalSymlinks(base); err == nil {
		base = r
	}
	s := Shuttle{Root: filepath.Join(base, "shuttle")}
	s.Web = filepath.Join(s.Root, "web")
	s.Live = filepath.Join(s.Web, "src", "content", "live")
	s.Out = filepath.Join(base, "fake.out")
	s.PID = filepath.Join(base, "fake.pid")
	s.Write(t, "web/package.json", `{"name":"shuttle-web"}`)
	s.Write(t, "web/src/content/live/launch/1.json", `{"lines":["hello"]}`)
	s.Write(t, "web/src/content/live/launch/1.voice.json", `{"clips":{"old":{"file":"launch/old.mp3","ms":1000}}}`)
	return s
}

// Write 寫專案內的檔案(相對專案根目錄)
func (s Shuttle) Write(t *testing.T, rel, content string) {
	t.Helper()
	p := filepath.Join(s.Root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Read 讀專案內的檔案
func (s Shuttle) Read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.Root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// 假 npm 的模式(用環境變數 VOICE_FAKE_MODE 指定;環境變數名稱以 VOICE_ 開頭才會被傳進子行程)
const (
	ModeOK      = ""        // 批次:印送出訊息;收結果:改清單、印網址
	ModeNothing = "nothing" // 批次:印「沒有缺的旁白」
	ModeStill   = "still"   // 收結果:一直印「還在處理」
	ModeLater   = "later"   // 收結果:前兩次印「還在處理」,第三次起同 ModeOK
	ModeFail    = "fail"    // 印錯誤到 stderr,結束碼 3
	ModeSleep   = "sleep"   // 寫下 pid 後睡 60 秒(測終止)
	ModeBig     = "big"     // 收結果:寫一個 300 KiB 的清單
	ModeMany    = "many"    // 收結果:寫 25 份清單
	ModeSecret  = "secret"  // 把 GEMINI_API_KEY 印出來(測遮蔽)
	ModeFlood   = "flood"   // 印 200 KiB 輸出
	ModeSlowOK  = "slowok"  // 睡 1 秒後同 ModeOK(測心跳)
)

const fakeNPM = `#!/bin/sh
{ echo "ARGS: $*"; echo "PWD: $PWD"; env | sort; } > "$VOICE_FAKE_OUT"
echo run >> "$VOICE_FAKE_OUT.runs"
still() { echo "批次 batches/fake1 還在處理(JOB_STATE_RUNNING),送出於 now。晚點再跑一次 --collect"; exit 0; }
live="$PWD/src/content/live"
for last; do :; done
case "$VOICE_FAKE_MODE" in
sleep) echo $$ > "$VOICE_FAKE_PID"; exec sleep 60 ;;
slowok) sleep 1 ;;
fail) echo "boom: 沒有完成,批次失敗" >&2; echo "stdout line"; exit 3 ;;
nothing) echo "沒有缺的旁白"; exit 0 ;;
still) still ;;
later) [ $(wc -l < "$VOICE_FAKE_OUT.runs") -lt 3 ] && still ;;
secret) echo "key=$GEMINI_API_KEY token=omx_abcdefghijkl1234"; exit 0 ;;
flood) i=0; while [ $i -lt 2000 ]; do echo "line $i ................................................................................................"; i=$((i+1)); done; echo "END-OF-FLOOD"; exit 0 ;;
esac
if [ "$last" = "--batch" ]; then
  echo "送出 2 段旁白(1 份腳本),批次 batches/fake1。之後跑 npm run voice -- --collect 收結果"
  exit 0
fi
case "$VOICE_FAKE_MODE" in
big) head -c 300000 /dev/zero | tr '\0' 'x' | sed 's/^/{"clips":{},"pad":"/; s/$/"}/' > "$live/launch/1.voice.json" ;;
many) i=0; while [ $i -lt 25 ]; do echo '{"clips":{}}' > "$live/many$i.voice.json"; i=$((i+1)); done ;;
*)
  cat > "$live/launch/1.voice.json" <<JSON
{"clips":{"old":{"file":"launch/old.mp3","ms":1000},"hello":{"file":"launch/aaa.mp3","ms":1500},"world":{"file":"launch/bbb.mp3","ms":2500}}}
JSON
  echo '{"clips":{}}' > "$live/launch/2.voice.json"
  echo "收到 2 段,1 段失敗(之後重送一次就會補上):"
  echo "  launch/ccc.mp3:{\"code\":500}"
  echo "上傳 https://storage.googleapis.com/shuttle-voice/launch/aaa.mp3 完成"
  echo "另見 https://evil.example.com/steal.mp3 與 https://storage.googleapis.com.evil.com/x.mp3"
  ;;
esac
exit 0
`

// FakeNPM 寫出假 npm 腳本並回傳路徑(config 的 npm 指令用這個絕對路徑)
func FakeNPM(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fakenpm")
	if err := os.WriteFile(p, []byte(fakeNPM), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// Environ 傳給 Executor.Environ 的假環境:指定模式、輸出檔,加上一個「不該傳進去」的 OMIXOR_ 變數與一個 Gemini 金鑰(shuttle 自己的環境)
func (s Shuttle) Environ(mode string) func() []string {
	return func() []string {
		return []string{"HOME=/home/test", "VOICE_FAKE_MODE=" + mode, "VOICE_FAKE_OUT=" + s.Out, "VOICE_FAKE_PID=" + s.PID,
			"OMIXOR_TOKEN=omx_must_not_leak_123456", "GEMINI_API_KEY=gk-secret-value-98765", "UNRELATED_VAR=x"}
	}
}

// SysPath 假 npm 需要的最小 PATH
const SysPath = "/usr/bin:/bin"
