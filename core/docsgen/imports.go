package docsgen

// 所有會 config.Register 的套件都要在這裡 blank import,否則它們的變數不會進 docs/configuration.md
// (TestRegisteredPackagesImported 會檢查,漏了就失敗)。
import (
	_ "omixor-core/modules/integrations"
	_ "omixor-core/modules/jira"
	_ "omixor-core/modules/office"
	_ "omixor-core/modules/visitors"
	_ "omixor-core/modules/voice"
)
