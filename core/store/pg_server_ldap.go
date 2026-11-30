package store

import (
	"encoding/json"
	"time"

	"omixor-core/model"
)

// ---- 網頁設定的 LDAP 登入設定(PG;表 omixor_server_ldap 見 schema_server_ldap.go) ----

// ServerLDAPStore 整台伺服器的 LDAP 設定(一列)
type ServerLDAPStore interface {
	// GetServerLDAP 沒存過回 ErrNotFound
	GetServerLDAP() (*model.ServerLDAP, error)
	// SaveServerLDAP 整列取代
	SaveServerLDAP(model.ServerLDAP) error
	// SwapServerLDAPSealed 重新加密用:密文還是 old 時才換成 sealed;回傳有沒有換
	SwapServerLDAPSealed(old, sealed string) (bool, error)
}

func (p *PG) GetServerLDAP() (*model.ServerLDAP, error) {
	c, cancel := ctx()
	defer cancel()
	var b []byte
	var at time.Time
	out := &model.ServerLDAP{}
	err := p.pool.QueryRow(c, `select config, sealed, updated_at, set_by from omixor_server_ldap where id = 'server'`).Scan(&b, &out.Sealed, &at, &out.SetBy)
	if err != nil {
		return nil, notFound(err)
	}
	if err := json.Unmarshal(b, &out.Config); err != nil {
		return nil, err
	}
	out.UpdatedAt = model.Time{Time: secs(at)}
	return out, nil
}

func (p *PG) SaveServerLDAP(x model.ServerLDAP) error {
	c, cancel := ctx()
	defer cancel()
	at := x.UpdatedAt.Time
	if at.IsZero() {
		at = time.Now()
	}
	_, err := p.pool.Exec(c, `insert into omixor_server_ldap (id, config, sealed, updated_at, set_by) values ('server', $1, $2, $3, $4)
		on conflict (id) do update set config = $1, sealed = $2, updated_at = $3, set_by = $4`, jb(x.Config), x.Sealed, secs(at), x.SetBy)
	return err
}

func (p *PG) SwapServerLDAPSealed(old, sealed string) (bool, error) {
	c, cancel := ctx()
	defer cancel()
	tag, err := p.pool.Exec(c, `update omixor_server_ldap set sealed = $2 where id = 'server' and sealed = $1`, old, sealed)
	return err == nil && tag.RowsAffected() == 1, err
}
