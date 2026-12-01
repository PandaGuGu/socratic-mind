// Package ratelimit 是单机固定窗口限流。
//
// 与 Java 版的 RateLimitPort 对位：接口一致，实现分内存与 JDBC 两种。
// 真正的生产方案通常是网关或 Redis；这里是"没有中间件时的退路"。
package ratelimit

import (
	"sync"
	"time"
)

type window struct {
	count int
	start time.Time
}

// Memory 按 key 记一个固定窗口。够开发与单机演示用，多实例请换实现。
type Memory struct {
	mu   sync.Mutex
	rows map[string]*window
	last time.Time
}

// NewMemory 建一个限流器。
func NewMemory() *Memory {
	return &Memory{rows: make(map[string]*window), last: time.Now()}
}

// Allow 判断这次请求是否放行，并把计数加一。
func (m *Memory) Allow(key string, limit int, span time.Duration) bool {
	if limit <= 0 {
		return true
	}
	now := time.Now()

	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweep(now, span)

	w, ok := m.rows[key]
	if !ok || now.Sub(w.start) >= span {
		m.rows[key] = &window{count: 1, start: now}
		return true
	}
	if w.count >= limit {
		return false
	}
	w.count++
	return true
}

// sweep 每 5 分钟清一次过期窗口。不清的话，按 IP 做 key 的表会随访客数一直涨。
func (m *Memory) sweep(now time.Time, span time.Duration) {
	if now.Sub(m.last) < 5*time.Minute {
		return
	}
	for k, w := range m.rows {
		if now.Sub(w.start) >= span {
			delete(m.rows, k)
		}
	}
	m.last = now
}
