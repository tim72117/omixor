package store

// schema_runner.go omixor-runner 回報的狀態與執行紀錄的結構:全新資料庫(pgSchema)與結構異動步驟 9 用同一段 SQL。
// 全部冪等,只新增表。
//
//	omixor_runners      一台 runner 一列,主鍵 (org, id)。owner 是登入 runner 的人的 actor id(不設外鍵:不該擋住 actor 的退役);
//	                    remote_control、paused、task_id 是它最近回報的狀態;command、command_task、command_at 是網頁下的、還沒取走的指令
//	omixor_runner_runs  執行紀錄,主鍵 (org, runner_id, run_id);data 是 model.RunnerRun(含日誌項目,內容已遮蔽機密、限長)
const runnerSchemaSQL = `
create table if not exists omixor_runners (
  org text not null,
  id text not null,
  owner text not null,
  name text not null default ''::text,
  remote_control boolean not null default false,
  paused boolean not null default false,
  task_id text not null default ''::text,
  last_seen timestamp with time zone not null,
  command text not null default ''::text,
  command_task text not null default ''::text,
  command_at timestamp with time zone,
  constraint omixor_runners_pkey primary key (org, id)
);
alter table omixor_runners drop constraint if exists fk_omixor_runners_org;
alter table omixor_runners add constraint fk_omixor_runners_org foreign key (org) references omixor_orgs (id) on delete cascade;
create table if not exists omixor_runner_runs (
  org text not null,
  runner_id text not null,
  run_id text not null,
  task_id text not null,
  started_at timestamp with time zone not null,
  data jsonb not null,
  constraint omixor_runner_runs_pkey primary key (org, runner_id, run_id)
);
alter table omixor_runner_runs drop constraint if exists fk_omixor_runner_runs_runner;
alter table omixor_runner_runs add constraint fk_omixor_runner_runs_runner foreign key (org, runner_id) references omixor_runners (org, id) on delete cascade;
create index if not exists omixor_runner_runs_org_started on omixor_runner_runs using btree (org, started_at desc);
`

// runnerSettingsSchemaSQL 角色設定的回報與網頁修改:全新資料庫(接在 runnerSchemaSQL 之後)與結構異動步驟 11 用同一段。
// settings 是最近回報的 []model.RunnerAgentSetting(null = 沒回報);setting_changes 是 []model.RunnerSettingChange。
// 只加可為 null 的欄位(舊程式照常寫入)
const runnerSettingsSchemaSQL = `
alter table omixor_runners add column if not exists settings jsonb;
alter table omixor_runners add column if not exists setting_changes jsonb;
`

// runnerLogsOffSchemaSQL runner 回報的「日誌上傳已關閉」:全新資料庫(接在 runnerSettingsSchemaSQL 之後)與結構異動步驟 12 用同一段。
// 有常數預設值(舊程式照常寫入)
const runnerLogsOffSchemaSQL = `
alter table omixor_runners add column if not exists logs_off boolean not null default false;
`
