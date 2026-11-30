// Package consoleimport 把舊 console(已併入 omixor server,原始碼只在 git 歷史:console/)存下的資料匯入 server。
//
// 舊 console 的資料有兩種存法,內容是同一組「相對路徑 → JSON」:
//
//	資料庫  omixor_documents(path, data)、omixor_files(舊附件);LoadDB
//	資料夾  ~/Library/Application Support/omixor-console 底下的檔案;LoadDir
//
// 來源一律只讀,不改不刪。流程在 importer 子套件;選用模組的資料由模組自己匯入(module.Module.ImportConsole),
// 所以這個套件不 import core/module(module 會 import 這裡的 Run)。
package consoleimport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"

	"omixor-core/moduledb"
)

// maxFileBytes 資料夾來源單一檔案的上限(超過的不讀,列在 Data.Unread)
const maxFileBytes = 32 << 20

// PrivateTables 舊 console 自己的表裡「不匯入」的那些(只數列數,不讀內容)
var PrivateTables = []string{"omixor_secrets", "omixor_sessions", "omixor_activity", "omixor_state"}

// Data 舊 console 資料的快照
type Data struct {
	// Docs JSON 文件:相對路徑(用 / 分隔,例如 orgs.json、orgs/<組織>/facebook.json)→ 內容
	Docs map[string][]byte
	// Attachments 舊附件:orgs/<組織>/attachments/<id> → 內容
	Attachments map[string][]byte
	// Rows PrivateTables 各有幾列(只有資料庫來源)
	Rows map[string]int
	// Unread 沒讀的檔案(太大、不是一般檔案)
	Unread []string
}

func newData() *Data {
	return &Data{Docs: map[string][]byte{}, Attachments: map[string][]byte{}, Rows: map[string]int{}}
}

// Empty 什麼都沒讀到
func (d *Data) Empty() bool {
	for _, n := range d.Rows {
		if n > 0 {
			return false
		}
	}
	return len(d.Docs) == 0 && len(d.Attachments) == 0
}

// OrgPath 路徑是 orgs/<組織>/… 就回組織 id 與剩下的部分
func OrgPath(p string) (org, rest string, ok bool) {
	parts := strings.SplitN(p, "/", 3)
	if len(parts) != 3 || parts[0] != "orgs" {
		return "", "", false
	}
	return parts[1], parts[2], true
}

// OrgIDs 資料裡出現過的組織 id(排序)
func (d *Data) OrgIDs() []string {
	seen := map[string]bool{}
	for _, m := range []map[string][]byte{d.Docs, d.Attachments} {
		for p := range m {
			if org, _, ok := OrgPath(p); ok {
				seen[org] = true
			}
		}
	}
	return sortedKeys(seen)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func isAttachment(p string) bool {
	_, rest, ok := OrgPath(p)
	return ok && path.Dir(rest) == "attachments"
}

// LoadDir 讀舊 console 的資料夾:.json 與各組織的 attachments;deleted-orgs、讀不出來而改名保留的檔案不讀。
// 其他檔案(例如 Windows 版的 secrets/)完全不開
func LoadDir(dir string) (*Data, error) {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%s is not a readable directory", dir)
	}
	d := newData()
	root := os.DirFS(dir)
	err := fs.WalkDir(root, ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			if p == "deleted-orgs" || p == "secrets" || p == "pgdata" {
				return fs.SkipDir
			}
			return nil
		}
		att := isAttachment(p)
		if !att && (!strings.HasSuffix(p, ".json") || strings.Contains(p, ".unreadable-")) {
			return nil
		}
		if !e.Type().IsRegular() {
			d.Unread = append(d.Unread, p)
			return nil
		}
		b, err := readLimited(root, p)
		if errors.Is(err, errTooBig) {
			d.Unread = append(d.Unread, p)
			return nil
		}
		if err != nil {
			return err
		}
		if att {
			d.Attachments[p] = b
		} else {
			d.Docs[p] = b
		}
		return nil
	})
	return d, err
}

var errTooBig = errors.New("file too large")

func readLimited(root fs.FS, p string) ([]byte, error) {
	f, err := root.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err == nil && len(b) > maxFileBytes {
		return nil, errTooBig
	}
	return b, err
}

// LoadDB 讀舊 console 在資料庫裡自己的表(只有 select);不存在的表略過
func LoadDB(ctx context.Context, db moduledb.DB) (*Data, error) {
	d := newData()
	if err := loadTable(ctx, db, "omixor_documents", `select path, convert_to(data::text, 'UTF8') from omixor_documents`, d.Docs); err != nil {
		return nil, err
	}
	if err := loadTable(ctx, db, "omixor_files", `select path, data from omixor_files`, d.Attachments); err != nil {
		return nil, err
	}
	for _, t := range PrivateTables {
		ok, err := tableExists(ctx, db, t)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		var n int
		if err := db.QueryRow(ctx, `select count(*) from `+t).Scan(&n); err != nil { // t 來自固定清單
			return nil, fmt.Errorf("count %s: %w", t, err)
		}
		d.Rows[t] = n
	}
	return d, nil
}

func tableExists(ctx context.Context, db moduledb.DB, name string) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `select to_regclass($1) is not null`, name).Scan(&ok)
	return ok, err
}

// loadTable 把 (path, bytes) 兩欄的查詢讀進 into
func loadTable(ctx context.Context, db moduledb.DB, table, query string, into map[string][]byte) error {
	ok, err := tableExists(ctx, db, table)
	if err != nil || !ok {
		return err
	}
	rows, err := db.Query(ctx, query)
	if err != nil {
		return fmt.Errorf("read %s: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		var b []byte
		if err := rows.Scan(&p, &b); err != nil {
			return fmt.Errorf("read %s: %w", table, err)
		}
		into[p] = b
	}
	return rows.Err()
}
