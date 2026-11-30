package store

import (
	"time"

	"github.com/jackc/pgx/v5"

	"omixor-core/model"
)

// ---- 組織的整合憑證(PG;表 omixor_org_secrets 見 schema_org_secrets.go) ----

const secretMetaCols = `org, kind, method, key_id, hint, account, scopes, checked_at, check_error, updated_at, set_by`

func scanSecretMeta(row pgx.Row, extra ...any) (OrgSecretMeta, error) {
	var m OrgSecretMeta
	var checked *time.Time
	dst := append([]any{&m.Org, &m.Kind, &m.Method, &m.KeyID, &m.Hint, &m.Account, &m.Scopes, &checked, &m.CheckError, &m.UpdatedAt.Time, &m.SetBy}, extra...)
	if err := row.Scan(dst...); err != nil {
		return m, notFound(err)
	}
	if checked != nil {
		m.CheckedAt = &model.Time{Time: secs(*checked)}
	}
	m.UpdatedAt.Time = secs(m.UpdatedAt.Time)
	if m.Scopes == nil {
		m.Scopes = []string{}
	}
	return m, nil
}

// GetOrgSecret 讀一筆憑證(含密文);沒存過回 ErrNotFound
func (p *PG) GetOrgSecret(org, kind string) (*OrgSecret, error) {
	if err := checkSecretKind(kind); err != nil {
		return nil, err
	}
	c, cancel := ctx()
	defer cancel()
	var sealed string
	m, err := scanSecretMeta(p.pool.QueryRow(c, `select `+secretMetaCols+`, sealed from omixor_org_secrets where org = $1 and kind = $2`, org, kind), &sealed)
	if err != nil {
		return nil, err
	}
	return &OrgSecret{OrgSecretMeta: m, Sealed: sealed}, nil
}

// SaveOrgSecret 存一筆憑證(整列取代);UpdatedAt 是零值時用現在。組織不存在回 ErrBadRef
func (p *PG) SaveOrgSecret(s OrgSecret) error {
	if err := checkSecretKind(s.Kind); err != nil {
		return err
	}
	c, cancel := ctx()
	defer cancel()
	at := s.UpdatedAt.Time
	if at.IsZero() {
		at = time.Now()
	}
	var checked *time.Time
	if s.CheckedAt != nil && !s.CheckedAt.IsZero() {
		t := secs(s.CheckedAt.Time)
		checked = &t
	}
	if s.Scopes == nil {
		s.Scopes = []string{}
	}
	_, err := p.pool.Exec(c, `insert into omixor_org_secrets (org, kind, method, sealed, key_id, hint, account, scopes, checked_at, check_error, updated_at, set_by)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		on conflict (org, kind) do update set method = $3, sealed = $4, key_id = $5, hint = $6, account = $7, scopes = $8,
		checked_at = $9, check_error = $10, updated_at = $11, set_by = $12`,
		s.Org, s.Kind, s.Method, s.Sealed, s.KeyID, s.Hint, s.Account, s.Scopes, checked, s.CheckError, secs(at), s.SetBy)
	return fkErr(err)
}

// DeleteOrgSecret 刪一筆憑證;沒有這筆回 ErrNotFound
func (p *PG) DeleteOrgSecret(org, kind string) error {
	if err := checkSecretKind(kind); err != nil {
		return err
	}
	c, cancel := ctx()
	defer cancel()
	tag, err := p.pool.Exec(c, `delete from omixor_org_secrets where org = $1 and kind = $2`, org, kind)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ListOrgSecretMeta 組織全部憑證的非機密資訊(依 kind 排序;絕不含密文)
func (p *PG) ListOrgSecretMeta(org string) ([]OrgSecretMeta, error) {
	c, cancel := ctx()
	defer cancel()
	rows, err := p.pool.Query(c, `select `+secretMetaCols+` from omixor_org_secrets where org = $1 order by kind`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OrgSecretMeta{}
	for rows.Next() {
		m, err := scanSecretMeta(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ListOrgSecretRefs 全部組織的全部憑證位置(重新加密用;不含密文)
func (p *PG) ListOrgSecretRefs() ([]OrgSecretRef, error) {
	c, cancel := ctx()
	defer cancel()
	rows, err := p.pool.Query(c, `select org, kind from omixor_org_secrets order by org, kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OrgSecretRef
	for rows.Next() {
		var r OrgSecretRef
		if err := rows.Scan(&r.Org, &r.Kind); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SwapOrgSecretSealed 重新加密用:密文還是 old 時才換成 sealed、keyID(只動這兩欄,期間被改過的憑證不會被蓋掉);
// 回傳有沒有換(false = 已被別人改過或刪掉,不是錯誤)
func (p *PG) SwapOrgSecretSealed(org, kind, old, sealed, keyID string) (bool, error) {
	if err := checkSecretKind(kind); err != nil {
		return false, err
	}
	c, cancel := ctx()
	defer cancel()
	tag, err := p.pool.Exec(c, `update omixor_org_secrets set sealed = $4, key_id = $5 where org = $1 and kind = $2 and sealed = $3`, org, kind, old, sealed, keyID)
	return err == nil && tag.RowsAffected() == 1, err
}
