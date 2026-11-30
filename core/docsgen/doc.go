// Package docsgen 只有測試:產生並檢查 docs/configuration.md。
// 外掛的環境變數在各自的套件裡 config.Register,config 套件不能反過來 import 它們(循環),
// 所以文件要在「blank import 了所有登記變數的套件」的地方產生,就是這裡(imports.go)。
package docsgen
