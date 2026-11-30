package fsutil

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func names(t *testing.T, dir string) []string {
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func TestReplaceAndDefaults(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.json")
	for _, c := range []string{"one", "two-longer", "3"} {
		if err := WriteFileAtomic(p, []byte(c), Opts{}); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(p); string(b) != c {
			t.Fatalf("got %q want %q", b, c)
		}
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
			t.Fatalf("預設權限 = %v", fi.Mode().Perm())
		}
	}
	if n := names(t, filepath.Dir(p)); len(n) != 1 {
		t.Fatalf("留下暫存檔: %v", n)
	}
}

func TestPermAndMkdir(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x", "y", "f")
	if err := WriteFileAtomic(p, []byte("v"), Opts{Perm: 0o644, DirPerm: 0o750, Sync: true}); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o644 {
			t.Fatalf("perm = %v", fi.Mode().Perm())
		}
		if fi, _ := os.Stat(filepath.Dir(p)); fi.Mode().Perm() != 0o750 {
			t.Fatalf("dir perm = %v", fi.Mode().Perm())
		}
	}
}

func TestAfterCreateHookAndCleanup(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	var seen string
	if err := WriteFileAtomic(p, []byte("ok"), Opts{AfterCreate: func(tmp string) error {
		seen = tmp
		if _, err := os.Stat(tmp); err != nil {
			return err
		}
		return nil
	}}); err != nil || seen == "" || seen == p {
		t.Fatalf("hook err=%v seen=%q", err, seen)
	}
	boom := errors.New("boom")
	if err := WriteFileAtomic(p, []byte("new"), Opts{AfterCreate: func(string) error { return boom }}); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "ok" {
		t.Fatalf("失敗後舊內容被動到: %q", b)
	}
	if n := names(t, dir); len(n) != 1 {
		t.Fatalf("失敗後留下暫存檔: %v", n)
	}
}

func TestRenameFailureCleansTemp(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "target")
	if err := os.Mkdir(p, 0o700); err != nil { // 目標是資料夾,改名會失敗
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "keep"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(p, []byte("x"), Opts{}); err == nil {
		t.Fatal("應該失敗")
	}
	if n := names(t, dir); len(n) != 1 {
		t.Fatalf("留下暫存檔: %v", n)
	}
}

func TestConcurrentWritersNeverPartial(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	var want [8][]byte
	for i := range want {
		want[i] = bytes.Repeat([]byte(fmt.Sprint(i)), 64<<10)
	}
	stop := make(chan struct{})
	bad := make(chan string, 1)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			b, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			ok := false
			for _, w := range want {
				if bytes.Equal(b, w) {
					ok = true
				}
			}
			if !ok {
				select {
				case bad <- fmt.Sprintf("讀到不完整內容 len=%d", len(b)):
				default:
				}
				return
			}
		}
	}()
	var wg sync.WaitGroup
	for i := range want {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				if err := WriteFileAtomic(p, want[i], Opts{}); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(stop)
	select {
	case m := <-bad:
		t.Fatal(m)
	default:
	}
	if n := names(t, dir); len(n) != 1 {
		t.Fatalf("留下暫存檔: %v", n)
	}
}
