package host

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Store 是本地 JSONL 追加存储。设备盒子不依赖数据库，监控/审计/告警记录
// 以按天可清理的 JSONL 文件保存在状态目录下。
type Store struct {
	dir string
	mu  sync.Mutex
}

// NewStore 创建并初始化存储目录（0700）。
func NewStore(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("存储目录为空")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("创建本地存储目录失败: %w", err)
	}
	return &Store{dir: dir}, nil
}

// Dir 返回存储目录。
func (s *Store) Dir() string { return s.dir }

func (s *Store) file(kind string) string {
	return filepath.Join(s.dir, strings.ReplaceAll(kind, "/", "_")+".jsonl")
}

// Append 追加一条记录。
func (s *Store) Append(kind string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(s.file(kind), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(raw, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

// Query 读取最近 max 条记录（按文件顺序，新的在后）。
func (s *Store) Query(kind string, max int) []map[string]any {
	if max <= 0 {
		max = 500
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.Open(s.file(kind))
	if err != nil {
		return nil
	}
	defer f.Close()
	ring := make([]map[string]any, 0, max)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			continue
		}
		if len(ring) == max {
			copy(ring, ring[1:])
			ring[len(ring)-1] = m
			continue
		}
		ring = append(ring, m)
	}
	return ring
}

// Count 统计记录条数。
func (s *Store) Count(kind string) int {
	return len(s.Query(kind, 100000))
}

// Prune 删除超过 retentionDays 的记录。文件按行解析，时间字段支持 RFC3339。
func (s *Store) Prune(kind string, retentionDays int) error {
	if retentionDays <= 0 {
		return nil
	}
	cutoff := time.Now().AddDate(0, 0, -retentionDays)
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.file(kind)
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var keep []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			continue
		}
		t, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(m["time"]))
		if t.IsZero() || t.After(cutoff) {
			keep = append(keep, sc.Text())
		}
	}
	f.Close()
	if len(keep) == 0 {
		return os.Remove(path)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(keep, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SaveJSON 原子写入配置文件。
func (s *Store) SaveJSON(name string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, name+".tmp")
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.dir, name+".json"))
}

// LoadJSON 读取配置文件；文件不存在时保持默认值并返回 nil。
func (s *Store) LoadJSON(name string, v any) error {
	raw, err := os.ReadFile(filepath.Join(s.dir, name+".json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return json.Unmarshal(raw, v)
}
