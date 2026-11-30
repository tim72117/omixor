package orgcreds

import (
	"errors"
	"fmt"

	"omixor-core/secretbox"
	"omixor-core/store"
)

// ---- 金鑰輪替 ----

// ResealStats 重新加密的結果
type ResealStats struct {
	Total    int      // 憑證總數
	Resealed int      // 換成 active 金鑰的筆數
	Failed   []string // 失敗的 "<org>/<kind>"(原因多半是缺舊金鑰;不含機密)
}

// ResealSecrets 把所有憑證的密文換成 active 金鑰(給 `omixor-server secrets reseal` 與維運用)。
// 不看種類有沒有登記(外掛被拿掉、資料還在的列一樣處理);已經是 active 金鑰的跳過;
// 解不開的列在 Failed、不中斷;期間被別人改過的略過(下次再跑)。box 沒有金鑰回 503
func ResealSecrets(st store.Store, box secretbox.Box) (ResealStats, error) {
	var stats ResealStats
	if box == nil {
		return stats, ErrNoKey
	}
	refs, err := st.ListOrgSecretRefs()
	if err != nil {
		return stats, err
	}
	stats.Total = len(refs)
	for _, r := range refs {
		changed, err := resealOne(st, box, r)
		switch {
		case err != nil:
			stats.Failed = append(stats.Failed, fmt.Sprintf("%s/%s", r.Org, r.Kind))
		case changed:
			stats.Resealed++
		}
	}
	return stats, nil
}

func resealOne(st store.Store, box secretbox.Box, r store.OrgSecretRef) (bool, error) {
	row, err := st.GetOrgSecret(r.Org, r.Kind)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil // 剛被刪掉
	}
	if err != nil {
		return false, err
	}
	out, changed, err := secretbox.ResealWith(box, row.Sealed, secretContext(r.Org, r.Kind))
	if err != nil || !changed {
		return false, err
	}
	return st.SwapOrgSecretSealed(r.Org, r.Kind, row.Sealed, out, secretbox.SealedKeyID(out))
}
