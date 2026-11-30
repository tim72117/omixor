package model

import (
	"crypto/rand"
	"fmt"
	"strings"
)

// NewUUID 隨機的 UUIDv4,大寫(Issue id、任務備註 id、MCP 事件 id 共用的格式)
func NewUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return strings.ToUpper(fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:]))
}
