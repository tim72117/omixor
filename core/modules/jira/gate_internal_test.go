package jira

import (
	"testing"
	"time"
	"unicode/utf8"

	"omixor-core/service"
)

// 閘門:同一個組織同時只能一個、結束後隔一段時間才能再來;不同組織互不影響
func TestGate(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	SetGateClock(t, func() time.Time { return now })
	g := &gate{orgs: map[string]*gateState{}}
	leave, err := g.enter("a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.enter("a"); service.Code(err) != 429 {
		t.Fatalf("同時兩個要 429:%v", err)
	}
	if l2, err := g.enter("b"); err != nil { // 別的組織不受影響
		t.Fatal(err)
	} else {
		l2()
	}
	leave()
	if _, err := g.enter("a"); service.Code(err) != 429 {
		t.Fatalf("剛結束要 429:%v", err)
	}
	now = now.Add(gapBetweenImports)
	l3, err := g.enter("a")
	if err != nil {
		t.Fatalf("過了間隔要可以:%v", err)
	}
	l3()
}

// 游標:編碼來回、綁查詢、壞格式 400
func TestCursor(t *testing.T) {
	c := cursor{H: queryHash("q1"), M: "c", T: "tok"}
	got, err := decodeCursor(c.encode(), "q1")
	if err != nil || got == nil || got.T != "tok" {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err = decodeCursor("", "q1"); got != nil || err != nil {
		t.Fatal("空 = 第一頁")
	}
	if _, err = decodeCursor(c.encode(), "q2"); service.Code(err) != 400 {
		t.Fatal("換了查詢要拒絕")
	}
	if _, err = decodeCursor((cursor{H: queryHash("q1"), M: "d", S: -1}).encode(), "q1"); service.Code(err) != 400 {
		t.Fatal("負的 startAt 要拒絕")
	}
}

func TestClipBytesKeepsUTF8(t *testing.T) {
	s := clipBytes("字字字字字字", 10, "…")
	if len(s) > 10 || s[len(s)-3:] != "…" {
		t.Fatalf("%q %d", s, len(s))
	}
	if !utf8.ValidString(s) {
		t.Fatalf("切斷了字元:%q", s)
	}
}
