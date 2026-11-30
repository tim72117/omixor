package server

import (
	"crypto/sha256"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omixor-core/config"
)

// 畫面建置有 docframe-script.js 時,CSP 只用雜湊多放行那一段;沒有時照舊。瀏覽器 session 可以讀文件範本
func TestWebUIDocFrameScript(t *testing.T) {
	o, f := newWebUI(t)
	if csp := o.do("GET", "/console/", "").Header().Get("Content-Security-Policy"); csp != uiCSP {
		t.Fatal(csp)
	}
	dir := testUIDir(t)
	if err := os.WriteFile(filepath.Join(dir, docScriptFile), []byte("alert(1)"), 0o644); err != nil {
		t.Fatal(err)
	}
	o.h = HandlerWith(o.svc, config.LoadFrom(envMap(map[string]string{"OMIXOR_PUBLIC_URL": "https://" + tWebHost, "OMIXOR_UI_DIR": dir}), config.Server))
	sum := sha256.Sum256([]byte("alert(1)"))
	csp := o.do("GET", "/console/", "").Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self' 'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"';") || strings.Contains(csp, "script-src 'self' 'unsafe") {
		t.Fatal(csp)
	}
	c := respCookie(webLogin(t, o, f, "ev-2", "amy@x"), tSessionCookie)
	if c == nil {
		t.Fatal("沒有登入")
	}
	w := o.do("GET", "/api/orgs/o/docs/DOC-404/template", "", "Cookie", tSessionCookie+"="+c.Value)
	wantCode(t, w, 404, "路由對瀏覽器開放(找不到文件)")
}
