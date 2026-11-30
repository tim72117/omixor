package orgcreds

import (
	"bytes"
	"encoding/json"
	"strings"

	"omixor-core/service"
)

// 給 JSON 型憑證的 Kind.Parse 用的小工具

// MaxJSONSecret JSON 型憑證明文的上限
const MaxJSONSecret = 16 << 10

// JSONInput 取出 JSON 型憑證的原文(token 或 serviceAccountJson 擇一;後者也接受把 JSON 包成字串)
func JSONInput(in CredentialInput) (string, error) {
	raw := strings.TrimSpace(in.Token)
	if len(in.ServiceAccountJSON) == 0 {
		return raw, nil
	}
	if raw != "" {
		return "", service.Fail(400, "give the JSON in either token or serviceAccountJson, not both")
	}
	raw = strings.TrimSpace(string(in.ServiceAccountJSON))
	var asString string
	if json.Unmarshal(in.ServiceAccountJSON, &asString) == nil {
		raw = strings.TrimSpace(asString)
	}
	return raw, nil
}

// DecodeStrict 解一份 JSON:不認得的欄位、後面還有東西、空的、超過 MaxJSONSecret 都算失敗
func DecodeStrict(raw string, v any) bool {
	if raw == "" || len(raw) > MaxJSONSecret {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	return dec.Decode(v) == nil && !dec.More()
}
