package office

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
)

// 靜態檔:只開放檢視器與它要載入的資料(白名單),其他(.blend、.py、renders…)一律 404。
// 讀檔用 os.Root,符號連結也跑不出 office3d 資料夾。檔案每次從磁碟讀,不嵌進執行檔(glb 模型很大)。
// 路徑結構和 office3d/ 一樣(viewer/index.html 用相對路徑 ../office.glb 載入模型),掛在 /api/orgs/{org}/office/files/ 底下。

var staticFiles = map[string]string{
	"office.glb":        "model/gltf-binary",
	"characters.glb":    "model/gltf-binary",
	"navgrid.json":      "application/json; charset=utf-8",
	"places.json":       "application/json; charset=utf-8",
	"viewer/index.html": "text/html; charset=utf-8",
}

var viewerJS = regexp.MustCompile(`^viewer/js/[A-Za-z0-9_-]+\.js$`)

// staticPath 請求路徑(files/ 之後的部分)→ 檔案相對路徑與 Content-Type;不在白名單回 ok = false
func staticPath(p string) (string, string, bool) {
	if p == "viewer/" {
		p = "viewer/index.html"
	}
	if strings.Contains(p, "\\") || strings.Contains(p, "\x00") || path.Clean("/"+p) != "/"+p {
		return "", "", false
	}
	if ct, ok := staticFiles[p]; ok {
		return p, ct, true
	}
	if viewerJS.MatchString(p) {
		return p, "text/javascript; charset=utf-8", true
	}
	return "", "", false
}

// serveStatic 送出 office3d 資料夾裡 rel 這個白名單檔案(呼叫端已確認呼叫者是組織成員)。
// 資料夾不存在:404 並說明(英文,不含路徑)。Cache-Control: private, no-cache:快取只在這個瀏覽器、每次用前問一次(Last-Modified → 304),
// 改了 office3d 重新整理就看得到,大的 glb 沒變時不用重下載
func serveStatic(w http.ResponseWriter, r *http.Request, src *dirSource, rel, contentType string) {
	dir, err := src.Dir()
	if err != nil {
		http.Error(w, "Virtual office: "+err.Error(), http.StatusNotFound)
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		src.logfn("office plugin: cannot open %s: %v", dir, err)
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	f, err := root.Open(rel)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			src.logfn("office plugin: reading %s failed: %v", rel, err)
		}
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", contentType)
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, rel, st.ModTime(), f)
}
