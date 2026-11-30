// Package secretbox 加密存進資料庫的機密(例如 webhook 簽章密鑰),只用標準函式庫。
//
// 密文格式(一個字串,可直接存文字欄位):
//
//	v1:<keyid>:<base64url(nonce||ciphertext)>   AES-256-GCM,每次 Seal 隨機 12 bytes nonce;AAD = "v1:<keyid>"
//	v2:<keyid>:<base64url(nonce||ciphertext)>   同 v1,但 AAD = "v2:<keyid>:" + context(SealWith / OpenWith):
//	                                            密文綁在一個用途上(例如 org:<id>/kind:<kind>/v1),搬到別的組織或種類就解不開;
//	                                            v2 沒有明文版本:沒設金鑰時 SealWith 失敗(ErrNoKey),OpenWith 也不接受 v0、v1
//	v0::<base64url(明文)>                        沒設金鑰時的明文格式(明確標記,之後可重新加密)
//
// 金鑰環:一把 active 金鑰(Seal 用)加零或多把舊金鑰(只 Open,依 keyid 選),
// 換金鑰時舊的移到舊金鑰清單,再用 Reseal 慢慢把資料換成新金鑰。
// keyid 由金鑰算出來(SHA-256 前 8 個 hex),不含也推不回金鑰。
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Box 加解密一個機密字串
type Box interface {
	// Seal 加密(或在沒有金鑰時以 v0 編碼)明文,回傳可存的字串
	Seal(plain []byte) (string, error)
	// Open 還原明文;v0 一律能開,v1 依 keyid 找金鑰;v2 要用 OpenWith(沒有 context 解不開)
	Open(sealed string) ([]byte, error)
	// SealWith 加密成 v2,context 綁進認證資料;沒有金鑰時回 ErrNoKey(v2 不允許明文)
	SealWith(plain []byte, context string) (string, error)
	// OpenWith 還原 v2 的明文;context 必須和 SealWith 時一樣。只接受 v2(v0、v1 回格式錯誤,避免降級)
	OpenWith(sealed, context string) ([]byte, error)
}

const (
	versionPlain = "v0"
	versionAES   = "v1"
	versionCtx   = "v2"
	keyLen       = 32
)

var b64 = base64.RawURLEncoding

// 錯誤訊息可能出現在 MCP 回應,維持英文、簡短、不含值
var (
	errFormat     = errors.New("secretbox: malformed sealed value")
	errKeyLen     = errors.New("secretbox: key must be 32 bytes")
	errAuth       = errors.New("secretbox: cannot decrypt (wrong key or tampered)")
	errNoSealedV1 = errors.New("secretbox: no key configured for v1 value")
	errNeedCtx    = errors.New("secretbox: v2 value needs a context (use OpenWith)")
	// ErrNoKey 沒有設定金鑰(OMIXOR_SECRET_KEY):v2 不允許以明文儲存
	ErrNoKey = errors.New("secretbox: no key configured (set OMIXOR_SECRET_KEY)")
)

// KeyID 金鑰的短代號(SHA-256 前 8 個 hex);不含金鑰
func KeyID(key []byte) string {
	sum := sha256.Sum256(key)
	return hex.EncodeToString(sum[:4])
}

// sealed 拆開後的字串
type parts struct{ version, keyID, body string }

func parse(sealed string) (parts, error) {
	f := strings.SplitN(sealed, ":", 3)
	if len(f) != 3 || (f[0] != versionPlain && f[0] != versionAES && f[0] != versionCtx) {
		return parts{}, errFormat
	}
	return parts{f[0], f[1], f[2]}, nil
}

// SealedKeyID 密文標頭裡的金鑰代號(不解密;v0 或格式不對回空字串)。用來看資料還在不在舊金鑰
func SealedKeyID(sealed string) string {
	if p, err := parse(sealed); err == nil {
		return p.keyID
	}
	return ""
}

func join(version, keyID string, body []byte) string {
	return version + ":" + keyID + ":" + b64.EncodeToString(body)
}

// ---- 明文(沒設金鑰) ----

type plainBox struct{}

// NewPlain 沒設金鑰時用:Seal 只做 v0 編碼(沒有加密),Open 只認 v0
func NewPlain() Box { return plainBox{} }

func (plainBox) Seal(plain []byte) (string, error) { return join(versionPlain, "", plain), nil }

func (plainBox) Open(sealed string) ([]byte, error) {
	p, err := parse(sealed)
	if err != nil {
		return nil, err
	}
	switch p.version {
	case versionAES:
		return nil, errNoSealedV1
	case versionCtx:
		return nil, errNeedCtx
	}
	return openPlain(p)
}

func (plainBox) SealWith([]byte, string) (string, error) { return "", ErrNoKey }

func (plainBox) OpenWith(string, string) ([]byte, error) { return nil, ErrNoKey }

func openPlain(p parts) ([]byte, error) {
	b, err := b64.DecodeString(p.body)
	if err != nil {
		return nil, errFormat
	}
	return b, nil
}

// ---- AES-256-GCM ----

type aesBox struct {
	activeID string
	aeads    map[string]cipher.AEAD // keyid -> AEAD(含 active)
}

// NewAES 建立 AES-256-GCM 的箱子:active 用來 Seal,old 只用來 Open;每把都要是 32 bytes
func NewAES(active []byte, old ...[]byte) (Box, error) {
	b := &aesBox{activeID: KeyID(active), aeads: map[string]cipher.AEAD{}}
	for _, k := range append([][]byte{active}, old...) {
		if err := b.add(k); err != nil {
			return nil, err
		}
	}
	return b, nil
}

func (b *aesBox) add(key []byte) error {
	if len(key) != keyLen {
		return errKeyLen
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return errKeyLen
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return err
	}
	b.aeads[KeyID(key)] = g
	return nil
}

// aad 把版本與 keyid(v2 再加 context)綁進認證資料,改標頭會解不開
func aad(version, keyID, context string) []byte {
	if version == versionCtx {
		return []byte(version + ":" + keyID + ":" + context)
	}
	return []byte(version + ":" + keyID)
}

func (b *aesBox) Seal(plain []byte) (string, error) { return b.seal(versionAES, plain, "") }

func (b *aesBox) SealWith(plain []byte, context string) (string, error) {
	return b.seal(versionCtx, plain, context)
}

func (b *aesBox) seal(version string, plain []byte, context string) (string, error) {
	g := b.aeads[b.activeID]
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("secretbox: random: %w", err)
	}
	return join(version, b.activeID, g.Seal(nonce, nonce, plain, aad(version, b.activeID, context))), nil
}

func (b *aesBox) Open(sealed string) ([]byte, error) {
	p, err := parse(sealed)
	if err != nil {
		return nil, err
	}
	switch p.version {
	case versionPlain: // 設金鑰前寫的資料一律讀得到
		return openPlain(p)
	case versionCtx:
		return nil, errNeedCtx
	}
	return b.openAES(p, "")
}

func (b *aesBox) OpenWith(sealed, context string) ([]byte, error) {
	p, err := parse(sealed)
	if err != nil || p.version != versionCtx {
		return nil, errFormat
	}
	return b.openAES(p, context)
}

func (b *aesBox) openAES(p parts, context string) ([]byte, error) {
	g, ok := b.aeads[p.keyID]
	if !ok {
		return nil, fmt.Errorf("secretbox: unknown key id %q", p.keyID)
	}
	raw, err := b64.DecodeString(p.body)
	if err != nil || len(raw) < g.NonceSize() {
		return nil, errFormat
	}
	n := g.NonceSize()
	plain, err := g.Open(nil, raw[:n], raw[n:], aad(p.version, p.keyID, context))
	if err != nil {
		return nil, errAuth
	}
	return plain, nil
}

// ---- 重新加密 ----

// activeIDer 箱子目前用哪把金鑰 Seal;明文箱子沒有(回空字串)
type activeIDer interface{ activeKeyID() string }

func (b *aesBox) activeKeyID() string { return b.activeID }
func (plainBox) activeKeyID() string  { return "" }

// Reseal 值是 v0、或用了非 active 的金鑰時,用 active 金鑰重新加密;changed 表示有沒有換。
// 已經是 active 金鑰的 v1、或箱子沒有金鑰(明文箱子)時原樣回傳、changed=false。給背景搬移用:逐筆呼叫,changed 時寫回
func Reseal(b Box, sealed string) (out string, changed bool, err error) {
	p, err := parse(sealed)
	if err != nil {
		return "", false, err
	}
	active := ""
	if a, ok := b.(activeIDer); ok {
		active = a.activeKeyID()
	}
	if active == "" || (p.version == versionAES && p.keyID == active) {
		return sealed, false, nil
	}
	plain, err := b.Open(sealed)
	if err != nil {
		return "", false, err
	}
	out, err = b.Seal(plain)
	return out, err == nil, err
}

// ResealWith 同 Reseal,給 v2:值不是用 active 金鑰加密的 v2 時,在同一個 context 下用 active 金鑰重新加密。
// 沒有金鑰的箱子、或已經是 active 金鑰的 v2 原樣回傳(changed=false);v0、v1 不是 v2,回格式錯誤
func ResealWith(b Box, sealed, context string) (out string, changed bool, err error) {
	p, err := parse(sealed)
	if err != nil || p.version != versionCtx {
		return "", false, errFormat
	}
	if a, ok := b.(activeIDer); !ok || a.activeKeyID() == "" || a.activeKeyID() == p.keyID {
		return sealed, false, nil
	}
	plain, err := b.OpenWith(sealed, context)
	if err != nil {
		return "", false, err
	}
	out, err = b.SealWith(plain, context)
	return out, err == nil, err
}
