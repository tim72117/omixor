package store

// schema_server_ldap.go 網頁設定的 LDAP 登入設定表的結構:全新資料庫(pgSchema 末尾)與結構異動步驟 10 用同一段 SQL。
// 冪等,只新增表。
//
//	omixor_server_ldap  整台伺服器一列(主鍵 id 固定是 'server')
//	                    config      model.LDAPConfig(不含密碼)
//	                    sealed      服務帳號密碼的密文(core/secretbox 的 v2;context 綁連線目標,見 service/ldap_settings.go);絕不存明文
//	                    set_by      最後設定的人(actor id 字串,稽核性質、沒有外鍵)
const serverLDAPSchemaSQL = `
create table if not exists omixor_server_ldap (
  id text not null default 'server'::text,
  config jsonb not null,
  sealed text not null default ''::text,
  updated_at timestamp with time zone not null default now(),
  set_by text not null default ''::text,
  constraint omixor_server_ldap_pkey primary key (id),
  constraint omixor_server_ldap_id_check check (id = 'server')
);
`
