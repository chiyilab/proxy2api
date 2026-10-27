package service

import "sync"

// 账号并发按通道独立计数：
//   - flow 通道：Google Flow（Veo）出视频
//   - ais  通道：其余（AI Studio 图片/文本、OpenAI 对话等）
//
// 这样账号「并发数 = 3」表示 Flow 最多 3 个、AI Studio 最多 3 个，
// 互不占用。数据库里的 running_count 仍作为总进行中数展示。
var (
	chanMu    sync.Mutex
	chanRun   = map[int64]map[bool]int{} // accountID -> {isFlow: running}
	chanTotal = map[int64]int{}
)

// IncrChannelRunning 占用一个通道并发位。
func IncrChannelRunning(accountID int64, flow bool) {
	chanMu.Lock()
	defer chanMu.Unlock()
	if chanRun[accountID] == nil {
		chanRun[accountID] = map[bool]int{}
	}
	chanRun[accountID][flow]++
	chanTotal[accountID]++
}

// DecrChannelRunning 释放通道并发位。
func DecrChannelRunning(accountID int64, flow bool) {
	chanMu.Lock()
	defer chanMu.Unlock()
	if chanRun[accountID] != nil {
		if chanRun[accountID][flow] > 0 {
			chanRun[accountID][flow]--
		}
	}
	if chanTotal[accountID] > 0 {
		chanTotal[accountID]--
	}
}

// ChannelRunning 返回该账号指定通道当前占用数。
func ChannelRunning(accountID int64, flow bool) int {
	chanMu.Lock()
	defer chanMu.Unlock()
	if m, ok := chanRun[accountID]; ok {
		return m[flow]
	}
	return 0
}

// ResetChannelRunning 账号被删除或重启恢复时清空计数。
func ResetChannelRunning(accountID int64) {
	chanMu.Lock()
	defer chanMu.Unlock()
	delete(chanRun, accountID)
	delete(chanTotal, accountID)
}
