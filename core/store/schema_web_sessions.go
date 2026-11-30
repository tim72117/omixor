package store

// schema_web_sessions.go 瀏覽器 session 的標記(結構異動步驟 13;全新資料庫直接寫在 pgSchema)。
// 以前靠裝置名稱的 web: 前綴認定,但裝置名稱是用戶端給的;現在只認 web 欄位(只有 service.IssueWebSession 會設)。
// 升級時把舊的 web: 開頭 token 全部撤銷:分不出哪些是真的 web session,所有網頁使用者重新登入一次。冪等
const webSessionFlagSQL = `
alter table omixor_tokens add column if not exists web boolean not null default false;
update omixor_tokens set revoked_at = now() where not web and revoked_at is null and left(device, 4) = 'web:';
`
