package pipeline

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
)

// maxScanBytes 讀 .voice.json 的上限(正常的清單遠小於這個;更大的視為異常)
const maxScanBytes = 8 << 20

type snapFile struct {
	data []byte
	sha  string
}

// snapshot 專案內所有 .voice.json(路徑相對專案根目錄)的內容與雜湊。
// 用 os.Root 讀:符號連結跳出專案的檔案開不起來,會被略過並記一行(warns)
type snapshot map[string]snapFile

func takeSnapshot(root *os.Root) (snapshot, []string, error) {
	out := snapshot{}
	var warns []string
	fsys := root.FS()
	err := fs.WalkDir(fsys, LiveRel, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == LiveRel {
				return err
			}
			warns = append(warns, fmt.Sprintf("略過 %s:%v", p, err))
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".voice.json") {
			return nil
		}
		if !d.Type().IsRegular() { // 符號連結等:不跟、不收
			warns = append(warns, "略過 "+p+"(不是一般檔案)")
			return nil
		}
		f, err := fsys.Open(p)
		if err != nil {
			warns = append(warns, fmt.Sprintf("略過 %s:%v", p, err))
			return nil
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, maxScanBytes+1))
		if err != nil || len(b) > maxScanBytes {
			warns = append(warns, "略過 "+p+"(讀不了或超過 8 MiB)")
			return nil
		}
		sum := sha256.Sum256(b)
		out[p] = snapFile{data: b, sha: hex.EncodeToString(sum[:])}
		return nil
	})
	return out, warns, err
}

// diffSnapshots 前後比對:新增或內容變了的檔案(刪掉的不管),依路徑排序。
// 任何一個 after 超過 MaxFileBytes 就回錯誤(不上傳被截斷的檔案)
func diffSnapshots(before, after snapshot) ([]File, error) {
	var files []File
	for p, a := range after {
		b, had := before[p]
		if had && b.sha == a.sha {
			continue
		}
		if len(a.data) > MaxFileBytes {
			return nil, fmt.Errorf("%s 有 %d KiB,超過單檔上限 %d KiB,不上傳", p, len(a.data)>>10, MaxFileBytes>>10)
		}
		files = append(files, File{Path: p, Before: string(b.data), After: string(a.data), SHA256: a.sha})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	if len(files) > MaxFiles {
		return nil, fmt.Errorf("有 %d 份旁白清單變動,超過一次最多 %d 份", len(files), MaxFiles)
	}
	return files, nil
}

// clipFiles .voice.json 的 clips:GCS 物件路徑 → 毫秒(格式同舊版:clips 是 {文字: {file, ms}})
func clipFiles(data []byte) map[string]int {
	out := map[string]int{}
	var obj struct {
		Clips map[string]struct {
			File string  `json:"file"`
			Ms   float64 `json:"ms"`
		} `json:"clips"`
	}
	if json.Unmarshal(data, &obj) != nil {
		return out
	}
	for _, c := range obj.Clips {
		if c.File != "" {
			out[c.File] = int(c.Ms)
		}
	}
	return out
}
