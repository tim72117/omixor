package office

import (
	"testing"

	"omixor-core/storetest"
)

// 外掛的路由測試要真的核心(內嵌 PostgreSQL);Hub 與解析的測試不用資料庫,但同一個套件共用
func TestMain(m *testing.M) { storetest.Main(m) }
