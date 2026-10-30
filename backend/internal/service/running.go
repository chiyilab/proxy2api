package service

import "sync"

// 账号并发只按进程内计数：数据库 running_count 负责展示与跨重启兜底，
// 这里的 map 负责调度时的实时并发判断（进程重启后自动归零）。

var (
	runningMu sync.Mutex
	running   = map[int64]int{}
)

// IncrRunning 占用一个并发位。
func IncrRunning(accountID int64) {
	runningMu.Lock()
	defer runningMu.Unlock()
	running[accountID]++
}

// TryAcquireRunning 原子检查并占用并发位：判断+加一在同一把锁里
// 完成，避免几百个并发请求同时看到 running=0 重复抢同一个号。
func TryAcquireRunning(accountID int64, limit int64) bool {
	runningMu.Lock()
	defer runningMu.Unlock()
	if limit <= 0 {
		limit = 1
	}
	if int64(running[accountID]) >= limit {
		return false
	}
	running[accountID]++
	return true
}

// DecrRunning 释放一个并发位。
func DecrRunning(accountID int64) {
	runningMu.Lock()
	defer runningMu.Unlock()
	if running[accountID] > 0 {
		running[accountID]--
	}
}

// RunningTotal 全池在飞请求总数（仪表盘监控用）。
func RunningTotal() int {
	runningMu.Lock()
	defer runningMu.Unlock()
	t := 0
	for _, n := range running {
		t += n
	}
	return t
}

// PostprocSnapshot 由 handler 注入：返回后处理在飞数/动态槽位上限。
var PostprocSnapshot func() (inflight, cap int64)

// SystemSnapshot 由 handler 注入：返回容器 CPU%（100=1核）、内存用量/上限。
var SystemSnapshot func() (cpuPct int64, memUsed, memMax uint64)

// Running 返回该账号当前在飞的请求数。
func Running(accountID int64) int {
	runningMu.Lock()
	defer runningMu.Unlock()
	return running[accountID]
}

// ResetRunning 账号被删除时清空计数。
func ResetRunning(accountID int64) {
	runningMu.Lock()
	defer runningMu.Unlock()
	delete(running, accountID)
}
