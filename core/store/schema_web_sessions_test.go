package store

import (
	"context"
	"testing"
)

// 步驟 13:升級前裝置名稱以 web: 開頭的 token 撤銷;其他 token 與升級後的 web session 不動;重跑不變
func TestWebSessionFlagStepRevokesOldWebTokens(t *testing.T) {
	url := testPGBlank(t)
	p, err := NewPG(url)
	chk(t, err)
	t.Cleanup(p.Close)
	c, pool := context.Background(), p.root
	_, err = pool.Exec(c, `insert into omixor_users (id, email, role) values ('u', 'a@x', 'member');
		insert into omixor_tokens (id, token_hash, user_id, device, web) values
		('old', '\\x01', 'u', 'web:x', false), ('cli', '\\x02', 'u', 'cli', false), ('new', '\\x03', 'u', 'web:a@x', true)`)
	chk(t, err)
	for range 2 {
		_, err = pool.Exec(c, webSessionFlagSQL)
		chk(t, err)
	}
	var revoked string
	chk(t, pool.QueryRow(c, `select coalesce(string_agg(id, ',' order by id), '') from omixor_tokens where revoked_at is not null`).Scan(&revoked))
	if revoked != "old" {
		t.Fatalf("撤銷的:%q", revoked)
	}
}
