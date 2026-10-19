package aistudio

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// MaxConcurrentPerWorker 单个 WAA VM 允许的在途并发数
const MaxConcurrentPerWorker = 3

// slot 一个常驻 VM 的并发槽位;starting 期间 ready 未关闭,后来者仍可占位等待。
// VM 绑启动页模型(上游同:workers 按 account+model 分),跨模型不复用。
type slot struct {
	model    string
	worker   *Worker
	inFlight int
	starting bool
	failed   bool
	expires  time.Time
	ready    chan struct{}
}

// Pool 管理一个账户的 WAA VM 池：并发满 3 起新 VM,闲置保留到 12h 生命周期自然过期
type Pool struct {
	options Options
	account string
	mu      sync.Mutex
	slots   []*slot
	closed  bool
}

// NewPool 创建账户级 VM 池(惰性:首个请求才启动 VM)
func NewPool(accountID string, options Options) *Pool {
	return &Pool{options: options, account: accountID}
}

// Acquire 取一个 model 模型的可用 VM:同模型槽位有空位(含启动中未满 3 的)
// 先用,否则为该模型新建。返回 release 回调;启动失败返回错误。
func (p *Pool) Acquire(ctx context.Context, model string) (*Worker, func(), error) {
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, nil, fmt.Errorf("WAA 池已关闭")
		}
		now := time.Now()
		// 惰性回收过期/失败的空闲 VM
		kept := p.slots[:0]
		for _, s := range p.slots {
			if s.failed || (!s.starting && s.inFlight == 0 && now.After(s.expires)) {
				if s.worker != nil {
					s.worker.Close()
				}
				continue
			}
			kept = append(kept, s)
		}
		p.slots = kept
		// 找有空位的同模型槽位(启动中的也算:占位后等就绪)
		for _, s := range p.slots {
			if s.model == model && s.inFlight < MaxConcurrentPerWorker {
				s.inFlight++
				p.mu.Unlock()
				if s.starting {
					select {
					case <-s.ready:
					case <-ctx.Done():
						p.release(s)
						return nil, nil, ctx.Err()
					}
				}
				if s.failed || s.worker == nil {
					p.release(s)
					continue // 这个槽位启动失败,重新找
				}
				return s.worker, func() { p.release(s) }, nil
			}
		}
		// 全部满:占一个新槽位,解锁后后台启动
		s := &slot{model: model, starting: true, inFlight: 1, expires: now.Add(waaLifetime), ready: make(chan struct{})}
		p.slots = append(p.slots, s)
		p.mu.Unlock()

		options := p.options
		options.Model = model
		worker, err := NewWorker(ctx, p.account, options)
		p.mu.Lock()
		s.starting = false
		s.worker = worker
		if err != nil {
			s.failed = true
			s.inFlight = 0
			close(s.ready)
			p.mu.Unlock()
			return nil, nil, fmt.Errorf("启动 WAA runtime: %w", err)
		}
		close(s.ready)
		p.mu.Unlock()
		return worker, func() { p.release(s) }, nil
	}
}

func (p *Pool) release(s *slot) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s.inFlight > 0 {
		s.inFlight--
	}
}

// Close 关闭池内全部 VM
func (p *Pool) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for _, s := range p.slots {
		if s.worker != nil {
			s.worker.Close()
		}
	}
	p.slots = nil
}
