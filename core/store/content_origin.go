package store

// ContentOrigin 一份內容(任務、Issue)的寫入者紀錄。Seal 是寫入者名單所涵蓋的那份內容的雜湊(service 算):
// 內容和 Seal 對不上(有路徑改了內容卻沒更新紀錄,包含舊版程式)就等於沒有紀錄。Writers 是 actor id,不設外鍵
type ContentOrigin struct {
	Seal    string
	Writers []string
}

// ContentOriginStore 內容來源紀錄(表見 schema_content_origin.go)
type ContentOriginStore interface {
	// GetContentOrigin 沒有回 ErrNotFound
	GetContentOrigin(org, kind, ref string) (*ContentOrigin, error)
	SaveContentOrigin(org, kind, ref string, o ContentOrigin) error
}
