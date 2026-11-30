package store

// schema_org_secrets.go 組織的整合憑證表(GitHub、GitLab、GCP 的 token / 服務帳戶金鑰,加密後存放)的結構:
// 全新資料庫(pgSchema 末尾)與結構異動步驟 5(schema_steps.go 的 org_secrets)用同一段 SQL,兩條路徑建出的結構一定一致。
// 全部冪等(create table if not exists、外鍵與檢查約束先 drop constraint if exists 再加),只新增表,不動既有的表。
//
//	omixor_org_secrets  主鍵 (org, kind);kind 是小寫英數與底線、字母開頭、2 到 32 字(github、gitlab、gcp、jira…;由模組定義,步驟 6 放寬)
//	                    method      憑證種類(例如 pat、service_account);由模組定義
//	                    sealed      密文(core/secretbox 的 v2 格式,context 綁組織與 kind);絕不存明文;只有 Get 與重新加密讀得到
//	                    key_id      加密用的金鑰代號(sealed 標頭裡的 keyid 的副本,方便不解密就知道哪些資料還在舊金鑰)
//	                    hint        給人認的提示(token 的最後 4 碼或服務帳戶 email),不是機密
//	                    account     驗證時查到的帳號(GitHub login、GitLab 使用者、服務帳戶 email)
//	                    scopes      驗證時查到的權限範圍
//	                    checked_at、check_error  最近一次驗證的時間與結果(空字串 = 成功)
//	                    set_by      最後一次設定的人(actor id 字串,稽核性質、沒有外鍵:不該擋住 actor 的退役或刪除)
//
// 不使用 omixor_org_integrations 的 OrgDoc:那份設定是原樣讀回給呼叫端的,機密不能放在裡面。
// 組織刪除時一併刪除(外鍵 on delete cascade,DeleteOrg 也明確刪)。
// orgSecretKindPattern kind 的格式(資料庫檢查約束與 Go 的 ValidSecretKind 共用這一個定義)
const orgSecretKindPattern = `^[a-z][a-z0-9_]{1,31}$`

// orgSecretKindCheckSQL 檢查約束的內容(全新安裝的建表語句與步驟 6 共用)
const orgSecretKindCheckSQL = `check (kind ~ '` + orgSecretKindPattern + `')`

const orgSecretsSchemaSQL = `
create table if not exists omixor_org_secrets (
  org text not null,
  kind text not null,
  method text not null,
  sealed text not null,
  key_id text not null default ''::text,
  hint text not null default ''::text,
  account text not null default ''::text,
  scopes text[] not null default '{}'::text[],
  checked_at timestamp with time zone,
  check_error text not null default ''::text,
  updated_at timestamp with time zone not null default now(),
  set_by text not null default ''::text,
  constraint omixor_org_secrets_pkey primary key (org, kind),
  constraint omixor_org_secrets_kind_check ` + orgSecretKindCheckSQL + `
);
alter table omixor_org_secrets drop constraint if exists fk_omixor_org_secrets_org;
alter table omixor_org_secrets add constraint fk_omixor_org_secrets_org foreign key (org) references omixor_orgs (id) on delete cascade;
`

// orgSecretsOpenKindsSQL 步驟 6:kind 從固定三種放寬成格式檢查(讓整合模組自己定義 kind)。冪等:先 drop constraint if exists 再加;
// 既有的 github、gitlab、gcp 列都符合格式,不受影響
const orgSecretsOpenKindsSQL = `
alter table omixor_org_secrets drop constraint if exists omixor_org_secrets_kind_check;
alter table omixor_org_secrets add constraint omixor_org_secrets_kind_check ` + orgSecretKindCheckSQL + `;
`
