package store

import (
	"encoding/json"
)

func (p *PG) GetContentOrigin(org, kind, ref string) (*ContentOrigin, error) {
	c, cancel := ctx()
	defer cancel()
	var o ContentOrigin
	var writers []byte
	if err := p.pool.QueryRow(c, `select seal, writers from omixor_content_origins where org = $1 and kind = $2 and ref = $3`,
		org, kind, ref).Scan(&o.Seal, &writers); err != nil {
		return nil, notFound(err)
	}
	return &o, json.Unmarshal(writers, &o.Writers)
}

func (p *PG) SaveContentOrigin(org, kind, ref string, o ContentOrigin) error {
	c, cancel := ctx()
	defer cancel()
	_, err := p.pool.Exec(c, `insert into omixor_content_origins (org, kind, ref, seal, writers) values ($1, $2, $3, $4, $5)
		on conflict (org, kind, ref) do update set seal = $4, writers = $5`, org, kind, ref, o.Seal, jb(o.Writers))
	return fkErr(err)
}
