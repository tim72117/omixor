package server

import (
	"fmt"
	"testing"
	"time"
)

func TestWriteThrottle(t *testing.T) {
	now := time.Unix(1000, 0)
	th := newWriteThrottle()
	th.now = func() time.Time { return now }
	for i := 0; i < throttlePerUser; i++ {
		if !th.allow("g", "u1", true) {
			t.Fatalf("第 %d 次要放行", i+1)
		}
	}
	if th.allow("g", "u1", true) {
		t.Fatal("超過每人上限要擋")
	}
	if !th.allow("g", "u2", true) {
		t.Fatal("別人有自己的名額")
	}
	now = now.Add(time.Minute) // 新的視窗
	if !th.allow("g", "u1", true) {
		t.Fatal("視窗過了要重算")
	}
}

func TestWriteThrottleTotal(t *testing.T) {
	th := newWriteThrottle()
	for i := 0; i < throttleTotal; i++ {
		if !th.allow("g", string(rune('a'+i%26))+string(rune('A'+i/26)), true) {
			t.Fatalf("第 %d 個要放行", i+1)
		}
	}
	if th.allow("g", "new", true) {
		t.Fatal("全部合計超過上限要擋")
	}
}

// 各群組各自一個視窗:一組用完不影響另一組;群組可以有自己的上限
func TestWriteThrottleGroupsIndependent(t *testing.T) {
	th := newWriteThrottle()
	groupLimits["tight"] = [2]int{1, 5}
	t.Cleanup(func() { delete(groupLimits, "tight") })
	if !th.allow("tight", "u1", true) || th.allow("tight", "u1", true) {
		t.Fatal("tight 每人 1 次")
	}
	for i := 0; i < throttlePerUser; i++ {
		if !th.allow(throttleCredentialWrite, "u1", true) {
			t.Fatalf("別的群組不受影響:第 %d 次", i+1)
		}
	}
	if th.allow(throttleCredentialWrite, "u1", true) || !th.allow(throttleOrgCreate, "u1", true) {
		t.Fatal("憑證用完不佔建立組織的名額")
	}
}

// 沒權限的人只受每人上限,耗不掉合計名額
func TestWriteThrottleUnauthorizedKeepsSharedBudget(t *testing.T) {
	th := newWriteThrottle()
	for i := range throttleTotal * 2 {
		user := fmt.Sprintf("nobody%d", i)
		for range throttlePerUser {
			if !th.allow("g", user, false) {
				t.Fatalf("%s 在自己的上限內", user)
			}
		}
		if th.allow("g", user, false) {
			t.Fatalf("%s 超過每人上限要擋", user)
		}
	}
	if !th.allow("g", "admin", true) {
		t.Fatal("合計名額不該被沒權限的人用掉")
	}
}
