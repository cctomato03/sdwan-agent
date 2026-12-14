package agent

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// LogLine 是本地管理界面展示的一条日志。
type LogLine struct {
	Time    time.Time `json:"time"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
	Attrs   string    `json:"attrs,omitempty"`
}

// LogBuffer 是固定容量的内存环形日志缓冲，供本地 Web 展示最近日志。
//
// 只保留结构化摘要（时间/级别/消息/属性），不落盘；完整日志仍由
// systemd/journald 或容器日志收集。
type LogBuffer struct {
	mu    sync.Mutex
	lines []LogLine
	max   int
}

// NewLogBuffer 创建容量为 max 的环形缓冲（max<=0 时默认 500）。
func NewLogBuffer(max int) *LogBuffer {
	if max <= 0 {
		max = 500
	}
	return &LogBuffer{max: max, lines: make([]LogLine, 0, max)}
}

// Add 追加一条日志。
func (b *LogBuffer) Add(level, msg, attrs string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.lines) == b.max {
		copy(b.lines, b.lines[1:])
		b.lines = b.lines[:b.max-1]
	}
	b.lines = append(b.lines, LogLine{
		Time: time.Now(), Level: strings.ToUpper(level), Message: msg, Attrs: attrs,
	})
}

// List 返回最近 limit 条（新的在前）。
func (b *LogBuffer) List(limit int) []LogLine {
	if b == nil {
		return nil
	}
	if limit <= 0 || limit > b.max {
		limit = b.max
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(b.lines)
	if n > limit {
		n = limit
	}
	out := make([]LogLine, 0, n)
	for i := len(b.lines) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, b.lines[i])
	}
	return out
}

// BufferHandler 把 slog 日志同时写入下一个 Handler 与内存缓冲。
type BufferHandler struct {
	next slog.Handler
	buf  *LogBuffer
}

// NewBufferHandler 包装 next，使日志可被本地 Web 读取。
func NewBufferHandler(next slog.Handler, buf *LogBuffer) slog.Handler {
	if next == nil {
		next = slog.NewTextHandler(nil, nil)
	}
	return &BufferHandler{next: next, buf: buf}
}

func (h *BufferHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *BufferHandler) Handle(ctx context.Context, r slog.Record) error {
	var attrs []string
	r.Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, fmt.Sprintf("%s=%s", a.Key, a.Value.String()))
		return true
	})
	h.buf.Add(r.Level.String(), r.Message, strings.Join(attrs, " "))
	return h.next.Handle(ctx, r)
}

func (h *BufferHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &BufferHandler{next: h.next.WithAttrs(attrs), buf: h.buf}
}

func (h *BufferHandler) WithGroup(name string) slog.Handler {
	return &BufferHandler{next: h.next.WithGroup(name), buf: h.buf}
}
