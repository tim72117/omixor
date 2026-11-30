// Package rnd 密碼學安全的隨機字串(base64url、無 padding);PKCE verifier、state、各種 ID 共用。
package rnd

import (
	"crypto/rand"
	"encoding/base64"
)

// URLSafe n 個隨機位元組的 base64url 字串(n=32 → 43 字元,符合 PKCE verifier 的 43-128)
func URLSafe(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
