// Package session 是会话状态的存储实现。对位 Java 的 psych-session + psych-infrastructure/store。
package session

import (
	"sort"
	"sync"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
)

// Memory 是单机内存存储：重启即丢，够开发与对比用。
// 读写都走 Clone，调用方拿不到可被并发改写的切片。
type Memory struct {
	mu   sync.RWMutex
	rows map[string]*domain.Session
}

// NewMemory 建一个空存储。
func NewMemory() *Memory {
	return &Memory{rows: make(map[string]*domain.Session)}
}

func (m *Memory) Find(id string) (*domain.Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.rows[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return s.Clone(), nil
}

func (m *Memory) Save(s *domain.Session) error {
	if s == nil || s.ID == "" {
		return domain.ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[s.ID] = s.Clone()
	return nil
}

func (m *Memory) List(userID, accountID string) ([]*domain.Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*domain.Session, 0, len(m.rows))
	for _, s := range m.rows {
		if s.Stage == domain.Free || !visible(s, userID, accountID) {
			continue
		}
		out = append(out, s.Clone())
	}
	sortDesc(out)
	return out, nil
}

func (m *Memory) ListPage(userID, accountID string, before time.Time, beforeID string, limit int) ([]*domain.Session, error) {
	all, err := m.List(userID, accountID)
	if err != nil {
		return nil, err
	}
	return cutPage(all, before, beforeID, limit), nil
}

// ListFree 只列门外那几段，按最近更新倒序。
func (m *Memory) ListFree(userID, accountID string, limit int) ([]*domain.Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*domain.Session, 0, 8)
	for _, s := range m.rows {
		if s.Stage != domain.Free || !visible(s, userID, accountID) {
			continue
		}
		out = append(out, s.Clone())
	}
	sortByUpdatedDesc(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *Memory) FindOpenFree(userID, accountID string) (*domain.Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var latest *domain.Session
	for _, s := range m.rows {
		if s.Stage != domain.Free || !visible(s, userID, accountID) {
			continue
		}
		if latest == nil || s.CreatedAt.After(latest.CreatedAt) {
			latest = s
		}
	}
	if latest == nil {
		return nil, domain.ErrNotFound
	}
	return latest.Clone(), nil
}

// ListAll 跨用户列出全部会话，按创建时间倒序。
func (m *Memory) ListAll(limit int) ([]*domain.Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*domain.Session, 0, len(m.rows))
	for _, s := range m.rows {
		out = append(out, s.Clone())
	}
	sortDesc(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// sortByUpdatedDesc 按"最后一句是什么时候说的"排序：门外没有阶段，
// 更新时间才是这段对话的位置。
func sortByUpdatedDesc(list []*domain.Session) {
	sort.SliceStable(list, func(i, j int) bool {
		left, right := list[i].UpdatedAt, list[j].UpdatedAt
		if left.IsZero() {
			left = list[i].CreatedAt
		}
		if right.IsZero() {
			right = list[j].CreatedAt
		}
		return right.Before(left)
	})
}

func (m *Memory) Close() error { return nil }

func (m *Memory) CountClaimable(userID string) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for _, s := range m.rows {
		if s.UserID == userID && s.AccountID == "" {
			n++
		}
	}
	return n, nil
}

func (m *Memory) Claim(userID, accountID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, s := range m.rows {
		if s.UserID == userID && s.AccountID == "" {
			s.AccountID = accountID
			n++
		}
	}
	return n, nil
}

func (m *Memory) ReleaseAccount(accountID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, s := range m.rows {
		if s.AccountID == accountID {
			s.AccountID = ""
			n++
		}
	}
	return n, nil
}

// visible 实现"两条路但不叠加"：账号令牌只认账号归属，设备令牌只认设备归属。
func visible(s *domain.Session, userID, accountID string) bool {
	if accountID != "" {
		return s.AccountID == accountID
	}
	return s.UserID == userID
}

func sortDesc(rows []*domain.Session) {
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.CreatedAt.Equal(b.CreatedAt) {
			return a.ID > b.ID
		}
		return a.CreatedAt.After(b.CreatedAt)
	})
}

// cutPage 按 (createdAt, id) 游标切一页。游标为空表示第一页。
func cutPage(rows []*domain.Session, before time.Time, beforeID string, limit int) []*domain.Session {
	if limit <= 0 {
		limit = 20
	}
	out := make([]*domain.Session, 0, limit)
	for _, s := range rows {
		if !before.IsZero() {
			if s.CreatedAt.After(before) {
				continue
			}
			if s.CreatedAt.Equal(before) && s.ID >= beforeID {
				continue
			}
		}
		out = append(out, s)
		if len(out) >= limit {
			break
		}
	}
	return out
}
