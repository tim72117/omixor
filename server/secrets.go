package server

import (
	"errors"

	"omixor-core/config"
	"omixor-core/secretbox"
	"omixor-core/service"
)

// configureSecrets 啟動時依 OMIXOR_SECRET_KEY(與 OMIXOR_SECRET_KEYS_OLD)設定整合憑證用的加密箱子(svc.Secrets),並記一行自我檢查。
// 沒設金鑰不是錯誤:伺服器照常啟動,只是組織的整合憑證(GitHub、GitLab、GCP)存不進去(503)——所以記成警告,不退回明文。
// 金鑰格式壞掉回錯誤(config 已在載入時擋過,這裡是保險)
func configureSecrets(svc *service.Service, cfg *config.Config, logf func(string, ...any)) error {
	lvl, msg := secretbox.Diagnose(cfg)
	switch lvl {
	case secretbox.Fatal:
		return errors.New("secrets: " + msg)
	case secretbox.Warn:
		logf("WARNING secrets: %s", msg)
	default:
		logf("secrets: %s", msg)
	}
	box, err := secretbox.Keyed(cfg)
	if err != nil {
		return err
	}
	svc.Secrets = box // 沒金鑰時是 nil
	return nil
}
