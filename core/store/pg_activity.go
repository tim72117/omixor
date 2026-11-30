package store

// 動態牆與即時更新的查詢(都限定一個組織)

import (
	"encoding/json"
	"time"

	"omixor-core/model"
)

// AuditQuery 一個組織的稽核紀錄
type AuditQuery struct {
	Actions []string  // 只要這些 action
	Since   time.Time // 不早於這個時間(組織建立時間:同一個 id 刪掉重建時看不到前一個的紀錄)
	Before  int64     // 只要 id 比它小的;0 = 不限
	Limit   int
}

func (p *PG) ListOrgAudit(org string, q AuditQuery) ([]model.AuditEntry, error) {
	c, cancel := ctx()
	defer cancel()
	rows, err := p.pool.Query(c, `select id, at, actor, action, coalesce(detail::text,'') from omixor_audit
		where org = $1 and action = any($2) and at >= $3 and ($4::bigint = 0 or id < $4) order by id desc limit $5`,
		org, q.Actions, q.Since, q.Before, q.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.AuditEntry{}
	for rows.Next() {
		e := model.AuditEntry{Org: org}
		var at time.Time
		var d string
		var actor NullID
		if err := rows.Scan(&e.ID, &at, &actor, &e.Action, &d); err != nil {
			return nil, err
		}
		e.Actor, e.At = actor.String(), model.Time{Time: at.UTC()}
		if d != "" {
			_ = json.Unmarshal([]byte(d), &e.Detail)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// OrgChangeStamp 組織資料的版本戳記:最後一筆稽核紀錄,加上最後的頻道訊息(發訊息沒有稽核)。只用來比對「有沒有變」
func (p *PG) OrgChangeStamp(org string) (string, error) {
	c, cancel := ctx()
	defer cancel()
	var stamp string
	err := p.pool.QueryRow(c, `select
		coalesce((select id from omixor_audit where org = $1 order by id desc limit 1), 0)::text || '.' ||
		coalesce((select extract(epoch from at)::bigint::text || '.' || count(*)::text from omixor_channel_messages
			where org = $1 group by at order by at desc limit 1), '0')`, org).Scan(&stamp)
	return stamp, err
}
