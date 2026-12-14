package agent

import (
	"context"
	"time"

	"github.com/cctomato03/sdwan-agent/internal/protocol"
)

// contextWithTimeout 简短封装，避免在多个工具函数里重复写。
func contextWithTimeout(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}

// protocolVersion 返回当前协议版本常量。
func protocolVersion() int { return protocol.ProtocolVersion }
