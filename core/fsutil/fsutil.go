// Package fsutil 放檔案系統的小工具:原子寫檔(暫存檔 + 改名),全專案共用同一份語意。
package fsutil

import (
	"os"
	"path/filepath"
)

// Opts WriteFileAtomic 的選項,零值就是「0600、資料夾 0700、不 fsync」
type Opts struct {
	Perm    os.FileMode // 檔案權限,0 = 0600(Unix 才有作用,Windows 靠使用者資料夾的 ACL)
	DirPerm os.FileMode // 上層資料夾不存在時 MkdirAll 用的權限,0 = 0700
	Sync    bool        // 檔案內容與改名都 fsync 到磁碟(上層資料夾 fsync;Windows 不支援,忽略錯誤)
	// AfterCreate 暫存檔建好、寫入內容前呼叫(例如 Windows 收緊 ACL,改名後權限跟著檔案走);回錯誤就中止並清掉暫存檔
	AfterCreate func(tmpPath string) error
}

// WriteFileAtomic 原子寫檔:同資料夾的 CreateTemp → 寫入 → (fsync) → 改名到 path。
// 暫存檔名每次不同,多個寫入者同時寫同一個檔案不會互相踩;讀的人只會看到舊內容或完整的新內容。
// 失敗時清掉自己建的暫存檔。Windows 上 os.Rename 會取代既有的檔案。
func WriteFileAtomic(path string, data []byte, o Opts) (err error) {
	perm, dirPerm := o.Perm, o.DirPerm
	if perm == 0 {
		perm = 0o600
	}
	if dirPerm == 0 {
		dirPerm = 0o700
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmp) // 只清掉自己剛建的暫存檔
		}
	}()
	if err = f.Chmod(perm); err != nil { // Windows 只看唯讀位元,0600 不會出錯
		f.Close()
		return err
	}
	if o.AfterCreate != nil {
		if err = o.AfterCreate(tmp); err != nil {
			f.Close()
			return err
		}
	}
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if o.Sync {
		if err = f.Sync(); err != nil {
			f.Close()
			return err
		}
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		return err
	}
	if o.Sync {
		if d, derr := os.Open(dir); derr == nil {
			_ = d.Sync() // 讓改名本身也落到磁碟;Windows 會回錯誤,不影響
			_ = d.Close()
		}
	}
	return nil
}
