package pipeline

import (
	"reflect"
	"testing"
)

func TestGCSObject(t *testing.T) {
	ok := map[string]string{
		"https://storage.googleapis.com/shuttle-voice/launch/a.mp3":         "launch/a.mp3",
		"https://storage.googleapis.com/shuttle-voice/a.mp3?X-Goog-Sig=abc": "a.mp3",
	}
	for u, obj := range ok {
		if _, o, good := gcsObject(u); !good || o != obj {
			t.Errorf("%s → %q %v", u, o, good)
		}
	}
	for _, u := range []string{
		"http://storage.googleapis.com/bkt/a.mp3", "https://storage.googleapis.com.evil.com/bkt/a.mp3", "https://evil.com/storage.googleapis.com/bkt/a.mp3",
		"https://user@storage.googleapis.com/bkt/a.mp3", "https://storage.googleapis.com:8443/bkt/a.mp3", "https://storage.googleapis.com/bkt", "https://storage.googleapis.com/",
		"https://storage.googleapis.com/bkt/../c.mp3", "https://storage.googleapis.com/bkt//c.mp3", "https://STORAGE.googleapis.com/bkt/a.mp3", "ftp://storage.googleapis.com/bkt/a", "javascript:alert(1)", "",
	} {
		if _, _, good := gcsObject(u); good {
			t.Errorf("要拒絕:%q", u)
		}
	}
}

func TestExtractURLs(t *testing.T) {
	kept, dropped := extractURLs("上傳 https://storage.googleapis.com/bkt/x/a.mp3, 和 (https://storage.googleapis.com/bkt/x/a.mp3) 再 https://other.example/y.mp3。")
	if !reflect.DeepEqual(kept, []string{"https://storage.googleapis.com/bkt/x/a.mp3"}) || !reflect.DeepEqual(dropped, []string{"https://other.example/y.mp3"}) {
		t.Fatalf("%v %v", kept, dropped)
	}
}

func TestRedactor(t *testing.T) {
	r := newRedactor([]string{"GEMINI_API_KEY=supersecret99", "HOME=/home/x", "SHORT_KEY=abc"})
	got := r.apply("a supersecret99 b Bearer abcdefghijklmnopqrstuvwxyz c AIzaSyA1234567890abcdefghijk /home/x abc")
	want := "a *** b Bearer *** c *** /home/x abc"
	if got != want {
		t.Fatalf("%q", got)
	}
}
