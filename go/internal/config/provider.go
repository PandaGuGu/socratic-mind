package config

import (
	"context"
	"sync/atomic"
	"time"
)

// Provider 持有当前生效的配置快照。
//
// 为什么用 atomic.Pointer 而不是 Mutex：读发生在每个请求上（一轮对话要读阶段话术、
// 限流值、输出策略），写只在运维保存时发生。换一个指针是一句话，读路径完全无锁。
type Provider struct {
	loader *Loader
	cur    atomic.Pointer[Snapshot]
}

// NewProvider 读一次配置；失败就直接返回错误，让进程起不来。
func NewProvider(dir string) (*Provider, error) {
	p := &Provider{loader: NewLoader(dir)}
	snap, err := p.loader.Load()
	if err != nil {
		return nil, err
	}
	p.cur.Store(snap)
	return p, nil
}

// Current 永远返回一份可用的快照。
func (p *Provider) Current() *Snapshot {
	return p.cur.Load()
}

// Reload 重新读盘并原子替换；解析失败时保留旧快照（改坏了不该把线上打断）。
func (p *Provider) Reload() error {
	snap, err := p.loader.Load()
	if err != nil {
		return err
	}
	p.cur.Store(snap)
	return nil
}

// Watch 定时检查文件修改时间，有变化才重载。
// 对应 Java 版各 *Store 的"保存即热加载"，只是这里换成轮询，避免引入 fsnotify 依赖。
func (p *Provider) Watch(ctx context.Context, every time.Duration, onReload func(err error)) {
	if every <= 0 {
		return
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !p.loader.Changed(p.cur.Load()) {
				continue
			}
			if onReload != nil {
				onReload(p.Reload())
			} else {
				_ = p.Reload()
			}
		}
	}
}
