package store

// schema_content_origin.go 內容來源紀錄與 runner 回報的「等擁有者開始」清單。全新資料庫(pgSchema)與結構異動步驟
// 14、15 用同一段 SQL;全部冪等,只新增表與可為 null 的欄位。
//
//	omixor_content_origins 主鍵 (org, kind, ref):kind 是 task 或 issue,ref 是任務編號或 Issue 內部 id。
//	                       升級前的任務與 Issue 沒有列(當作不知道是誰寫的,不回填)
const contentOriginSchemaSQL = `
create table if not exists omixor_content_origins (
  org text not null,
  kind text not null,
  ref text not null,
  seal text not null,
  writers jsonb not null,
  constraint omixor_content_origins_pkey primary key (org, kind, ref)
);
alter table omixor_content_origins drop constraint if exists fk_omixor_content_origins_org;
alter table omixor_content_origins add constraint fk_omixor_content_origins_org foreign key (org) references omixor_orgs (id) on delete cascade;
`

const runnerHeldSchemaSQL = `
alter table omixor_runners add column if not exists held jsonb;
`

// runConfirmSchemaSQL 網頁「開始」綁定看到的內容、能碰檔案的執行的角色憑證讀取限制。只加有常數預設值或可為 null 的欄位;
// 全新資料庫與結構異動步驟 16 用同一段
const runConfirmSchemaSQL = `
alter table omixor_runners add column if not exists command_digest text not null default ''::text;
alter table omixor_agent_credentials add column if not exists owner_only boolean not null default false;
alter table omixor_agent_credentials add column if not exists allow jsonb;
`
