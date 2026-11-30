package pipeline

import (
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
)

const gcsHost = "storage.googleapis.com"

var (
	urlRe    = regexp.MustCompile(`https?://[^\s"'<>)\]}\\\x{3000}-\x{303F}\x{FF00}-\x{FFEF}]+`)
	bucketRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,220}$`)
)

// gcsObject 網址是 https://storage.googleapis.com/<bucket>/<物件> 才回 (bucket, 物件);其餘一律拒絕
// (必須 https、主機完全相等、沒有帳密與 port、路徑沒有 .. 或空段)
func gcsObject(raw string) (bucket, object string, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != gcsHost || u.User != nil || u.Fragment != "" {
		return "", "", false
	}
	p := strings.TrimPrefix(u.Path, "/")
	parts := strings.Split(p, "/")
	if len(parts) < 2 || !bucketRe.MatchString(parts[0]) {
		return "", "", false
	}
	for _, s := range parts {
		if s == "" || s == "." || s == ".." {
			return "", "", false
		}
	}
	return parts[0], strings.Join(parts[1:], "/"), true
}

// extractURLs 從輸出找網址:只收 storage.googleapis.com;其他網址回在 dropped(呼叫端記一行,不上傳)。依出現順序、不重複
func extractURLs(out string) (kept, dropped []string) {
	seen := map[string]bool{}
	for _, m := range urlRe.FindAllString(out, -1) {
		m = strings.TrimRight(m, ".,;:")
		if seen[m] {
			continue
		}
		seen[m] = true
		if _, _, ok := gcsObject(m); ok {
			kept = append(kept, m)
		} else {
			dropped = append(dropped, m)
		}
	}
	return kept, dropped
}

// buildAudio 組出 result.audio:輸出裡的 GCS 網址,加上這次新增的段落(清單裡新出現的 file)用 bucket 組出的網址。
// bucket 優先用設定值,沒有就用輸出裡看到的第一個。seconds 取清單裡該段的 ms。
func buildAudio(urls []string, files []File, bucketCfg string) []Audio {
	before, after := map[string]bool{}, map[string]int{}
	for _, f := range files {
		for file := range clipFiles([]byte(f.Before)) {
			before[file] = true
		}
		for file, ms := range clipFiles([]byte(f.After)) {
			after[file] = ms
		}
	}
	bucket := bucketCfg
	var out []Audio
	seen := map[string]bool{}
	add := func(raw string) {
		b, obj, ok := gcsObject(raw)
		if !ok || seen[raw] || len(out) >= MaxAudio {
			return
		}
		seen[raw] = true
		out = append(out, Audio{Segment: obj, URL: raw, Seconds: float64(after[obj]) / 1000})
		if bucket == "" {
			bucket = b
		}
	}
	for _, u := range urls {
		add(u)
	}
	if bucket != "" && bucketRe.MatchString(bucket) {
		var added []string
		for file := range after {
			if !before[file] {
				added = append(added, file)
			}
		}
		sort.Strings(added)
		for _, file := range added {
			if path.Clean(file) == file && !strings.HasPrefix(file, "/") {
				add("https://" + gcsHost + "/" + bucket + "/" + file)
			}
		}
	}
	if out == nil {
		out = []Audio{}
	}
	return out
}

// ValidBucket GCS bucket 名稱的格式檢查(設定 bucket 時用)
func ValidBucket(b string) bool { return bucketRe.MatchString(b) }
