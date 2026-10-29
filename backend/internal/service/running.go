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

// DecrRunning 释放一个并发位。
func DecrRunning(accountID int64) {
	runningMu.Lock()
	defer runningMu.Unlock()
	if running[accountID] > 0 {
		running[accountID]--
	}
}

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
