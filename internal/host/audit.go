package host

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"
)

// AuditType 是日志审计类型。
type AuditType string

const (
	AuditAccess    AuditType = "access"
	AuditOperation AuditType = "operation"
	AuditLogin     AuditType = "login"
	AuditSystem    AuditType = "system"
	AuditTraffic   AuditType = "traffic"
)

// AuditEvent 是一条日志审计记录。不同日志类型使用其中的不同字段。
type AuditEvent struct {
	ID        string    `json:"id"`
	Time      time.Time `json:"time"`
	Type      string    `json:"type"`
	Level     string    `json:"level,omitempty"`
	Actor     string    `json:"actor,omitempty"`
	IP        string    `json:"ip,omitempty"`
	Method    string    `json:"method,omitempty"`
	Path      string    `json:"path,omitempty"`
	Status    int       `json:"status,omitempty"`
	LatencyMS int64     `json:"latencyMs,omitempty"`
	Action    string    `json:"action,omitempty"`
	Detail    string    `json:"detail,omitempty"`
	Result    string    `json:"result,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	Message   string    `json:"message,omitempty"`
	Source    string    `json:"source,omitempty"`
	Interface string    `json:"interface,omitempty"`
	RxKBps    float64   `json:"rxKBps,omitempty"`
	TxKBps    float64   `json:"txKBps,omitempty"`
}

// NewAuditEvent 生成带 ID 与时间的审计记录。
func NewAuditEvent(typ AuditType) AuditEvent {
	return AuditEvent{ID: newID(), Time: time.Now(), Type: string(typ)}
}

func newID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

// RecordAudit 追加一条审计记录。
func (m *Manager) RecordAudit(ev AuditEvent) {
	if m == nil {
		return
	}
	if ev.ID == "" {
		ev.ID = newID()
	}
	if ev.Time.IsZero() {
		ev.Time = time.Now()
	}
	if ev.Type == "" {
		ev.Type = string(AuditOperation)
	}
	_ = m.store.Append("audit_"+ev.Type, ev)
}

// QueryAudit 按类型、时间段、关键字分页查询审计记录。
func (m *Manager) QueryAudit(typ, start, end, keyword string, page, pageSize int) ([]AuditEvent, int) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 500 {
		pageSize = 20
	}
	types := []string{typ}
	if typ == "" || typ == "all" {
		types = []string{string(AuditAccess), string(AuditOperation), string(AuditLogin), string(AuditSystem), string(AuditTraffic)}
	}
	var all []AuditEvent
	for _, t := range types {
		rows := m.store.Query("audit_"+t, 5000)
		for _, row := range rows {
			ev := mapToAudit(row)
			if !inRange(ev.Time, start, end) {
				continue
			}
			if keyword != "" && !strings.Contains(strings.ToLower(ev.Message+ev.Detail+ev.Action+ev.Path+ev.Actor), strings.ToLower(keyword)) {
				continue
			}
			all = append(all, ev)
		}
	}
	// 按时间倒序
	sort.Slice(all, func(i, j int) bool { return all[i].Time.After(all[j].Time) })
	total := len(all)
	startIdx := (page - 1) * pageSize
	if startIdx >= total {
		return []AuditEvent{}, total
	}
	endIdx := startIdx + pageSize
	if endIdx > total {
		endIdx = total
	}
	return all[startIdx:endIdx], total
}

func mapToAudit(m map[string]any) AuditEvent {
	ev := AuditEvent{
		ID: str(m["id"]), Type: str(m["type"]), Level: str(m["level"]),
		Actor: str(m["actor"]), IP: str(m["ip"]), Method: str(m["method"]),
		Path: str(m["path"]), Action: str(m["action"]), Detail: str(m["detail"]),
		Result: str(m["result"]), Reason: str(m["reason"]), Message: str(m["message"]),
		Source: str(m["source"]), Interface: str(m["interface"]),
		Status: int(num(m["status"])), LatencyMS: int64(num(m["latencyMs"])),
		RxKBps: num(m["rxKBps"]), TxKBps: num(m["txKBps"]),
	}
	if t, err := time.Parse(time.RFC3339Nano, str(m["time"])); err == nil {
		ev.Time = t
	}
	return ev
}

func inRange(t time.Time, start, end string) bool {
	if start != "" {
		if s, err := parseTime(start); err == nil && t.Before(s) {
			return false
		}
	}
	if end != "" {
		if e, err := parseTime(end); err == nil && t.After(e) {
			return false
		}
	}
	return true
}

func parseTime(v string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, v, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("时间格式不支持: %s", v)
}

func str(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func num(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case jsonNumber:
		f, _ := x.Float64()
		return f
	default:
		return 0
	}
}

// jsonNumber 避免直接依赖 encoding/json.Number。
type jsonNumber interface{ Float64() (float64, error) }
