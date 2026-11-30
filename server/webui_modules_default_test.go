//go:build !omixor_minimal

package server

// 預設發行組合:server 測試的執行檔也編進 integrations(和 cmd/omixor-server 的 modules.go 一樣);
// omixor_minimal 時不 import,見 webui_minimal_test.go
import (
	"testing"

	_ "omixor-core/modules/integrations"
)

// skipIfMinimal 預設發行組合下不做事;最小組合(omixor_minimal)沒編進 integrations 等模組,要靠預設組合才成立的測試呼叫它跳過
func skipIfMinimal(t testing.TB) {}
