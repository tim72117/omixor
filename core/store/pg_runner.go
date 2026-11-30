package store

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"omixor-core/model"
)

// ---- omixor-runner 的狀態與執行紀錄(PG;表見 schema_runner.go) ----

const runnerCols = `org, id, owner, name, remote_control, paused, task_id, last_seen, command, command_task, command_at, settings, setting_changes, logs_off, held, command_digest`

func scanRunner(row pgx.Row) (*model.RunnerRecord, error) {
	var r model.RunnerRecord
	var commandAt *time.Time
	var settings, changes, held []byte
	if err := row.Scan(&r.Org, &r.ID, &r.Owner, &r.Name, &r.RemoteControl, &r.Paused, &r.TaskID, &r.LastSeen.Time, &r.Command.Action, &r.Command.TaskID, &commandAt, &settings, &changes, &r.LogsOff, &held, &r.Command.Digest); err != nil {
		return nil, notFound(err)
	}
	r.LastSeen.Time = secs(r.LastSeen.Time)
	if err := unmarshalIfSet(settings, &r.Settings); err != nil {
		return nil, err
	}
	if err := unmarshalIfSet(changes, &r.Changes); err != nil {
		return nil, err
	}
	if err := unmarshalIfSet(held, &r.Held); err != nil {
		return nil, err
	}
	if commandAt != nil {
		r.CommandAt = model.Time{Time: secs(*commandAt)}
	}
	return &r, nil
}

// unmarshalIfSet null 欄位維持零值
func unmarshalIfSet(data []byte, v any) error {
	if len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, v)
}

func (p *PG) ListRunners(org string) ([]model.RunnerRecord, error) {
	c, cancel := ctx()
	defer cancel()
	rows, err := p.pool.Query(c, `select `+runnerCols+` from omixor_runners where org = $1 order by last_seen desc, id`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.RunnerRecord{}
	for rows.Next() {
		r, err := scanRunner(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (p *PG) GetRunner(org, id string) (*model.RunnerRecord, error) {
	c, cancel := ctx()
	defer cancel()
	return scanRunner(p.pool.QueryRow(c, `select `+runnerCols+` from omixor_runners where org = $1 and id = $2`, org, id))
}

func (p *PG) SaveRunnerStatus(r model.RunnerRecord) error {
	c, cancel := ctx()
	defer cancel()
	var settings []byte // nil = SQL null
	if r.Settings != nil {
		settings = jb(r.Settings)
	}
	tag, err := p.pool.Exec(c, `insert into omixor_runners as r (org, id, owner, name, remote_control, paused, task_id, last_seen, settings, logs_off, held)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		on conflict (org, id) do update set name = $4, remote_control = $5, paused = $6, task_id = $7, last_seen = $8, settings = $9, logs_off = $10, held = $11
		where r.owner = $3`, r.Org, r.ID, r.Owner, r.Name, r.RemoteControl, r.Paused, r.TaskID, secs(r.LastSeen.Time), settings, r.LogsOff, jb(r.Held))
	if err == nil && tag.RowsAffected() == 0 {
		return ErrRunnerOwner
	}
	return fkErr(err)
}

func (p *PG) DeleteRunner(org, id string) error {
	c, cancel := ctx()
	defer cancel()
	_, err := p.pool.Exec(c, `delete from omixor_runners where org = $1 and id = $2`, org, id) // 執行紀錄跟著刪(on delete cascade)
	return err
}

func (p *PG) SetRunnerCommand(org, id string, cmd model.RunnerCommand, at, expired time.Time) error {
	c, cancel := ctx()
	defer cancel()
	halts := !model.RunnerStartsWork(cmd.Action)
	tag, err := p.pool.Exec(c, `update omixor_runners set command = $3, command_task = $4, command_at = $5, command_digest = $9
		where org = $1 and id = $2 and (command = '' or command_at is null or command_at <= $6 or ($7 and command = any($8)))`,
		org, id, cmd.Action, cmd.TaskID, secs(at), secs(expired), halts, []string{model.RunnerResume, model.RunnerStart}, cmd.Digest)
	if err != nil || tag.RowsAffected() > 0 {
		return err
	}
	if _, err := p.GetRunner(org, id); err != nil {
		return err
	}
	return ErrRunnerBusy
}

func (p *PG) TakeRunnerCommand(org, id string, expired time.Time) (*model.RunnerCommand, error) {
	c, cancel := ctx()
	defer cancel()
	tx, err := p.pool.Begin(c)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(c)
	r, err := scanRunner(tx.QueryRow(c, `select `+runnerCols+` from omixor_runners where org = $1 and id = $2 for update`, org, id))
	if err != nil {
		return nil, err
	}
	if r.Command.Action == "" {
		return nil, nil
	}
	if _, err := tx.Exec(c, `update omixor_runners set command = '', command_task = '', command_digest = '', command_at = null where org = $1 and id = $2`, org, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(c); err != nil {
		return nil, err
	}
	if !r.CommandAt.After(expired) {
		return nil, nil
	}
	return &r.Command, nil
}

func (p *PG) UpdateRunnerChanges(org, id string, f func(model.RunnerRecord) ([]model.RunnerSettingChange, error)) error {
	c, cancel := ctx()
	defer cancel()
	tx, err := p.pool.Begin(c)
	if err != nil {
		return err
	}
	defer tx.Rollback(c)
	r, err := scanRunner(tx.QueryRow(c, `select `+runnerCols+` from omixor_runners where org = $1 and id = $2 for update`, org, id))
	if err != nil {
		return err
	}
	list, err := f(*r)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(c, `update omixor_runners set setting_changes = $3 where org = $1 and id = $2`, org, id, jb(list)); err != nil {
		return err
	}
	return tx.Commit(c)
}

func (p *PG) SaveRunnerRun(org, runnerID string, run model.RunnerRun, keep int) error {
	c, cancel := ctx()
	defer cancel()
	tx, err := p.pool.Begin(c)
	if err != nil {
		return err
	}
	defer tx.Rollback(c)
	if _, err := tx.Exec(c, `insert into omixor_runner_runs (org, runner_id, run_id, task_id, started_at, data)
		values ($1, $2, $3, $4, $5, $6)
		on conflict (org, runner_id, run_id) do update set task_id = $4, started_at = $5, data = $6`,
		org, runnerID, run.RunID, run.TaskID, secs(run.StartedAt.Time), jb(run)); err != nil {
		return fkErr(err)
	}
	if _, err := tx.Exec(c, `delete from omixor_runner_runs where org = $1 and runner_id = $2 and run_id in (
		select run_id from omixor_runner_runs where org = $1 and runner_id = $2 order by started_at desc, run_id desc offset $3)`,
		org, runnerID, keep); err != nil {
		return err
	}
	return tx.Commit(c)
}

// scanRunnerRun data 加上 runner_id(以欄位為準)
func scanRunnerRun(row pgx.Row) (*model.RunnerRun, error) {
	var runnerID string
	var data []byte
	if err := row.Scan(&runnerID, &data); err != nil {
		return nil, notFound(err)
	}
	var run model.RunnerRun
	if err := json.Unmarshal(data, &run); err != nil {
		return nil, err
	}
	run.RunnerID = runnerID
	return &run, nil
}

func (p *PG) ListRunnerRuns(org, taskID string, limit int) ([]model.RunnerRun, error) {
	c, cancel := ctx()
	defer cancel()
	rows, err := p.pool.Query(c, `select runner_id, data - 'entries' from omixor_runner_runs
		where org = $1 and ($2 = '' or task_id = $2) order by started_at desc, run_id desc limit $3`, org, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.RunnerRun{}
	for rows.Next() {
		run, err := scanRunnerRun(rows)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, *run)
	}
	return out, rows.Err()
}

func (p *PG) GetRunnerRun(org, runnerID, runID string) (*model.RunnerRun, error) {
	c, cancel := ctx()
	defer cancel()
	return scanRunnerRun(p.pool.QueryRow(c, `select runner_id, data from omixor_runner_runs where org = $1 and runner_id = $2 and run_id = $3`, org, runnerID, runID))
}
