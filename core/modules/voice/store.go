package voice

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"omixor-core/model"
	"omixor-core/moduledb"
	"omixor-core/service"
	"omixor-core/store"
)

// 工作表 omixor_voice_jobs 的存取(SQL 只在這個檔)。時間一律由呼叫端傳進來(服務的時鐘,測試可以撥),不用資料庫的 now()。
// 同一個組織的「領工作 / 排隊」靠交易內的 advisory lock 排隊,所以多個伺服器副本也不會同時領到或超過上限。

const migrationJobs = `create table if not exists omixor_voice_jobs (
	id uuid primary key,
	seq bigint generated always as identity,
	org text not null references omixor_orgs (id) on delete cascade,
	kind text not null check (kind in ('batch', 'collect')),
	state text not null check (state in ('queued', 'running', 'review', 'published', 'cancelled', 'failed')),
	script text not null,
	options jsonb not null default '{}'::jsonb,
	requested_by text not null default '',
	agent text not null default '',
	leased_by text not null default '',
	lease_until timestamptz,
	message text not null default '',
	result jsonb,
	created_at timestamptz not null,
	updated_at timestamptz not null,
	published_at timestamptz,
	published_by text not null default ''
);
create index if not exists omixor_voice_jobs_org_state_idx on omixor_voice_jobs (org, state, seq);`

const jobCols = `id::text, org, kind, state, script, options::text, requested_by, agent, leased_by, lease_until, message, coalesce(result::text, ''), created_at, updated_at, published_at, published_by`

// listCols 清單用:不讀 result 本體,檔案只取路徑 / checksum / 大小 / 發佈結果、音檔只取筆數(result 可能有好幾 MB)
const listCols = `id::text, org, kind, state, script, options::text, requested_by, agent, leased_by, lease_until, message, '', created_at, updated_at, published_at, published_by,
	coalesce((select jsonb_agg(jsonb_build_object('path', f->>'path', 'sha256', f->>'sha256', 'size', octet_length(coalesce(f->>'after', '')), 'publish', coalesce(f->>'publish', '')) order by n)
		from jsonb_array_elements(coalesce(result->'files', '[]'::jsonb)) with ordinality as t(f, n)), '[]'::jsonb)::text,
	coalesce(jsonb_array_length(result->'audio'), 0)`

var errNoDB = service.Fail(503, "narration jobs need the PostgreSQL store; this server has no module database")

// jobDB 工作表(db 是核心 store 給的 moduledb.DB)
type jobDB struct{ db moduledb.DB }

type scanner interface{ Scan(dest ...any) error }

func mt(t time.Time) model.Time { return model.Time{Time: t.UTC().Truncate(time.Second)} }

func mtp(t *time.Time) *model.Time {
	if t == nil {
		return nil
	}
	m := mt(*t)
	return &m
}

// scanJob 依 jobCols 的順序讀一列;extra 是 listCols 多出來的欄位(檔案摘要 JSON、音檔筆數)
func scanJob(row scanner, extra ...any) (*Job, error) {
	var (
		j          Job
		opts, res  string
		lease, pub *time.Time
		cr, up     time.Time
	)
	dest := []any{&j.ID, &j.Org, &j.Kind, &j.State, &j.Script, &opts, &j.RequestedBy, &j.Agent, &j.LeasedBy, &lease, &j.Message, &res, &cr, &up, &pub, &j.PublishedBy}
	if err := row.Scan(append(dest, extra...)...); err != nil {
		return nil, err
	}
	j.Options = json.RawMessage(opts)
	j.LeaseUntil, j.CreatedAt, j.UpdatedAt, j.PublishedAt = mtp(lease), mt(cr), mt(up), mtp(pub)
	if res != "" {
		j.Result = &Result{}
		if err := json.Unmarshal([]byte(res), j.Result); err != nil {
			return nil, err
		}
	}
	return &j, nil
}

// lockOrg 這個交易內,同一個組織的工作操作排隊(交易結束自動放掉)
func lockOrg(ctx context.Context, tx moduledb.DB, org string) error {
	_, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext($1))`, "omixor-voice:"+org)
	return err
}

// queueRoom 排隊中的已經 maxQueued 個就 429(呼叫端要在交易裡先 lockOrg)
func queueRoom(ctx context.Context, tx moduledb.DB, org string) error {
	var n int
	if err := tx.QueryRow(ctx, `select count(*) from omixor_voice_jobs where org = $1 and state = 'queued'`, org).Scan(&n); err != nil {
		return err
	}
	if n >= maxQueued {
		return service.Fail(429, "this organization already has %d queued narration jobs; wait for some to finish or cancel them", maxQueued)
	}
	return nil
}

// insert 新增排隊中的工作;這個組織排隊中的已經 maxQueued 個就 429
func (s jobDB) insert(ctx context.Context, j *Job) error {
	return s.db.Tx(ctx, func(tx moduledb.DB) error {
		if err := lockOrg(ctx, tx, j.Org); err != nil {
			return err
		}
		if err := queueRoom(ctx, tx, j.Org); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `insert into omixor_voice_jobs (id, org, kind, state, script, options, requested_by, created_at, updated_at)
			values ($1::uuid, $2, $3, 'queued', $4, $5::jsonb, $6, $7, $7)`,
			j.ID, j.Org, j.Kind, j.Script, string(j.Options), j.RequestedBy, j.CreatedAt.Time)
		return err
	})
}

// exists 這個 id 的工作在不在(不分組織:匯入舊資料時認出已經匯入過的)
func (s jobDB) exists(ctx context.Context, id string) (bool, error) {
	var ok bool
	err := s.db.QueryRow(ctx, `select exists(select 1 from omixor_voice_jobs where id = $1::uuid)`, id).Scan(&ok)
	return ok, err
}

// importFinished 寫入舊 console 的已結束工作(不進代理佇列、不受 maxQueued 限制);result 是 nil 不帶。
// 同 id 已經有就不動,回傳有沒有寫入
func (s jobDB) importFinished(ctx context.Context, j *Job) (bool, error) {
	var result any
	if j.Result != nil {
		b, err := json.Marshal(j.Result)
		if err != nil {
			return false, err
		}
		result = string(b)
	}
	var published any
	if j.PublishedAt != nil {
		published = j.PublishedAt.Time
	}
	n, err := s.db.Exec(ctx, `insert into omixor_voice_jobs (id, org, kind, state, script, options, requested_by, message, result, created_at, updated_at, published_at)
		values ($1::uuid, $2, $3, $4, $5, $6::jsonb, $7, $8, $9::jsonb, $10, $11, $12) on conflict (id) do nothing`,
		j.ID, j.Org, j.Kind, j.State, j.Script, string(j.Options), j.RequestedBy, j.Message, result, j.CreatedAt.Time, j.UpdatedAt.Time, published)
	return n > 0, err
}

// listed 清單的一列:工作、檔案摘要、音檔筆數
type listed struct {
	job   *Job
	files []FileSummary
	audio int
}

// list 組織的工作,新的在前;states 空 = 全部
func (s jobDB) list(ctx context.Context, org string, states []string, limit int) ([]listed, error) {
	q := `select ` + listCols + ` from omixor_voice_jobs where org = $1 and (cardinality($2::text[]) = 0 or state = any($2::text[])) order by seq desc limit $3`
	args := []any{org, states, limit}
	rows, err := s.db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []listed{}
	for rows.Next() {
		var files string
		var audio int
		j, err := scanJob(rows, &files, &audio)
		if err != nil {
			return nil, err
		}
		l := listed{job: j, audio: audio}
		if err := json.Unmarshal([]byte(files), &l.files); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// get 一個工作(完整,含檔案內容);沒有 404
func (s jobDB) get(ctx context.Context, org, id string) (*Job, error) {
	if !validID(id) {
		return nil, errNoJob
	}
	j, err := scanJob(s.db.QueryRow(ctx, `select `+jobCols+` from omixor_voice_jobs where org = $1 and id = $2::uuid`, org, id))
	if errors.Is(err, store.ErrNotFound) {
		return nil, errNoJob
	}
	return j, err
}

var errNoJob = service.Fail(404, "narration job not found")

// mutate 鎖住這一列、讀出來、交給 fn 修改,fn 回 nil 就把可變欄位寫回(fn 回錯誤就什麼都不寫)。整個在一個交易裡
func (s jobDB) mutate(ctx context.Context, org, id string, now time.Time, fn func(j *Job) error) (*Job, error) {
	return s.mutateAfter(ctx, org, id, now, nil, fn)
}

// requeue 同 mutate,但 fn 要把工作改回排隊中:同一個交易先拿組織鎖、確認排隊還沒滿
func (s jobDB) requeue(ctx context.Context, org, id string, now time.Time, fn func(j *Job) error) (*Job, error) {
	return s.mutateAfter(ctx, org, id, now, func(tx moduledb.DB) error {
		if err := lockOrg(ctx, tx, org); err != nil {
			return err
		}
		return queueRoom(ctx, tx, org)
	}, fn)
}

// mutateAfter mutate 的本體;before 非 nil 時在同一個交易裡先執行
func (s jobDB) mutateAfter(ctx context.Context, org, id string, now time.Time, before func(moduledb.DB) error, fn func(j *Job) error) (*Job, error) {
	if !validID(id) {
		return nil, errNoJob
	}
	var out *Job
	err := s.db.Tx(ctx, func(tx moduledb.DB) error {
		if before != nil {
			if err := before(tx); err != nil {
				return err
			}
		}
		j, err := scanJob(tx.QueryRow(ctx, `select `+jobCols+` from omixor_voice_jobs where org = $1 and id = $2::uuid for update`, org, id))
		if errors.Is(err, store.ErrNotFound) {
			return errNoJob
		}
		if err != nil {
			return err
		}
		if err := fn(j); err != nil {
			return err
		}
		j.UpdatedAt = mt(now)
		res := ""
		if j.Result != nil {
			b, err := json.Marshal(j.Result)
			if err != nil {
				return err
			}
			res = string(b)
		}
		var lease, pub *time.Time
		if j.LeaseUntil != nil {
			lease = &j.LeaseUntil.Time
		}
		if j.PublishedAt != nil {
			pub = &j.PublishedAt.Time
		}
		_, err = tx.Exec(ctx, `update omixor_voice_jobs set state = $3, agent = $4, leased_by = $5, lease_until = $6, message = $7,
			result = nullif($8, '')::jsonb, updated_at = $9, published_at = $10, published_by = $11 where org = $1 and id = $2::uuid`,
			org, id, j.State, j.Agent, j.LeasedBy, lease, j.Message, res, j.UpdatedAt.Time, pub, j.PublishedBy)
		out = j
		return err
	})
	return out, err
}

// deleteFinished 刪掉已結束的工作,回傳它刪掉前的狀態;沒結束的 409、沒有 404
func (s jobDB) deleteFinished(ctx context.Context, org, id string) (string, error) {
	if !validID(id) {
		return "", errNoJob
	}
	var state string
	err := s.db.QueryRow(ctx, `delete from omixor_voice_jobs where org = $1 and id = $2::uuid and state = any($3::text[]) returning state`,
		org, id, finishedStates).Scan(&state)
	if !errors.Is(err, store.ErrNotFound) {
		return state, err
	}
	j, err := s.get(ctx, org, id)
	if err != nil {
		return "", err
	}
	return "", service.Fail(409, "a %s job cannot be discarded; cancel it first", j.State)
}

// lease 把逾時的執行中工作放回排隊,再讓這個組織最舊的、種類吻合 caps 的排隊中工作變成執行中(同時最多 maxRunning 個)。沒有可領的回 nil
func (s jobDB) lease(ctx context.Context, org, agent, by string, kinds []string, now time.Time, d time.Duration) (*Job, error) {
	var out *Job
	err := s.db.Tx(ctx, func(tx moduledb.DB) error {
		if err := lockOrg(ctx, tx, org); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update omixor_voice_jobs set state = 'queued', agent = '', leased_by = '', lease_until = null,
			message = 'the agent stopped reporting; queued again', updated_at = $2 where org = $1 and state = 'running' and lease_until < $2`, org, now); err != nil {
			return err
		}
		var running int
		if err := tx.QueryRow(ctx, `select count(*) from omixor_voice_jobs where org = $1 and state = 'running'`, org).Scan(&running); err != nil {
			return err
		}
		if running >= maxRunning {
			return nil
		}
		var id string
		err := tx.QueryRow(ctx, `select id::text from omixor_voice_jobs where org = $1 and state = 'queued' and kind = any($2::text[])
			order by seq limit 1`, org, kinds).Scan(&id)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		j, err := scanJob(tx.QueryRow(ctx, `update omixor_voice_jobs set state = 'running', agent = $2, leased_by = $3, lease_until = $4, message = '', updated_at = $5
			where id = $1::uuid returning `+jobCols, id, agent, by, now.Add(d), now))
		out = j
		return err
	})
	return out, err
}
