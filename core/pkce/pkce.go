// Package pkce PKCE S256(RFC 7636)的 code_challenge 計算;core、server、client 共用,不要各處重寫。
package pkce

import (
	"crypto/sha256"
	"encoding/base64"
)

// Challenge 回傳 verifier 的 S256 challenge:BASE64URL(SHA256(verifier)),無 padding
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
