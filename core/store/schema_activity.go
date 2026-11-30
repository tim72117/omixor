package store

// activityIndexSQL 步驟 8:動態牆分組織往舊翻、即時更新查最新一筆用的索引(只加索引,表不變)。和 pgSchema 的索引同名同定義
const activityIndexSQL = `
create index if not exists omixor_audit_org_id on omixor_audit using btree (org, id desc);
create index if not exists omixor_channel_messages_org_at on omixor_channel_messages using btree (org, at desc);
`
