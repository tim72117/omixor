package service_test

import (
	"strings"
	"testing"
	"time"

	"omixor-core/service"
)

// 裝置名稱是用戶端給的:不管填什麼,配對與 token 登入換到的 token 都不能當瀏覽器 session
func TestClientDeviceNameCannotMakeWebSession(t *testing.T) {
	svc, p, _ := pairEnv(t)
	ldap, _, _ := ldapEnv(t)
	for _, device := range []string{"web:x", service.WebDevicePrefix + service.LDAPIDPrefix + "amy"} {
		c, err := svc.CreatePairCode(p)
		if err != nil {
			t.Fatal(err)
		}
		paired, err := svc.ClaimPairCode(c.Code, device, "1.1.1.1")
		if err != nil {
			t.Fatal(err)
		}
		viaLDAP, err := ldap.LoginWithLDAP("amy", "pw-amy", device, "1.1.1.1")
		if err != nil {
			t.Fatal(err)
		}
		for what, x := range map[string]struct {
			svc *service.Service
			tok string
		}{"配對": {svc, paired.Token}, "LDAP 登入": {ldap, viaLDAP.Token}} {
			got, err := x.svc.Authenticate(x.tok)
			if err != nil {
				t.Fatalf("%s(%s)仍是一般的登入:%v", what, device, err)
			}
			// 保留的前綴要改名:帶著它的 token 當 Bearer 會被 REST 拒絕,等於發了一把不能用的
			if strings.HasPrefix(got.Token.Device, service.WebDevicePrefix) {
				t.Fatalf("%s(%s)的裝置名稱要改名:%q", what, device, got.Token.Device)
			}
			if _, err := x.svc.WebSession(x.tok); service.Code(err) != 401 {
				t.Fatalf("%s(%s)不能當 web session:%v", what, device, err)
			}
		}
	}
	real, err := svc.IssueWebSession("u1", "boss@x", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := svc.WebSession(real.Token); err != nil || !s.Token.Web {
		t.Fatalf("伺服器發的要能用:%v", err)
	}
}
