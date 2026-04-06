package session

import (
	"strings"
	"sync"
)

// ParameterInfoKV 表示 GetParameterNamesResponse 中单条参数信息（路径与是否可写），用于北向同步 JSON。
type ParameterInfoKV struct {
	Name     string `json:"name"`
	Writable bool   `json:"writable"`
}

// SyncResult 表示北向同步等待场景下，CPE 对某次 RPC 回包后的结构化结果，可直接序列化为 JSON。
// 字段按 RPC 类型填充：GPV 侧重 parameters；GetParameterNames 侧重 parameterInfos；SPV / AddObject / DeleteObject 侧重 status；AddObject 另含 instanceNumber。
type SyncResult struct {
	RPC            QueuedRPCKind     `json:"rpc"`
	OK             bool              `json:"ok"`
	ErrMsg         string            `json:"error,omitempty"`
	Parameters     []ParamKV         `json:"parameters,omitempty"`
	ParameterInfos []ParameterInfoKV `json:"parameterInfos,omitempty"`
	Status         int               `json:"status,omitempty"`
	InstanceNumber int               `json:"instanceNumber,omitempty"`
}

// waitEntry 表示单次北向同步等待：无缓冲结果通道 + abort（超时/取消时关闭），避免 Complete 在无人接收时永久阻塞。
type waitEntry struct {
	ch    chan SyncResult
	abort chan struct{}
	once  sync.Once
}

// closeAbort 在 cancel 路径上幂等关闭 abort，唤醒 Complete 中 select 的 abort 分支，避免北向已放弃等待时 CWMP 仍阻塞在结果发送上。
func (e *waitEntry) closeAbort() {
	if e == nil {
		return
	}
	e.once.Do(func() { close(e.abort) })
}

// SyncWaitRegistry 维护「SOAP Header cwmp:ID → 等待通道」的映射，用于北向 HTTP 阻塞直至 CPE 回显同一 ID 的 *Response。
// Complete 对结果通道使用阻塞发送（与无缓冲通道配合），使接收方先于 Processor 继续执行 replyWithOptionalNext；
// 北向在收到结果后应尽快入队下一条 RPC 或结束，避免长时间占用 CWMP 处理协程。
// 与 QueuedRPC.ID / 下发 SOAP Header ID 对齐；并发安全。
type SyncWaitRegistry struct {
	mu      sync.Mutex
	waiters map[string]*waitEntry
}

// NewSyncWaitRegistry 创建空的同步等待注册表，供 main 注入 Processor 与 ControlHandler。
func NewSyncWaitRegistry() *SyncWaitRegistry {
	return &SyncWaitRegistry{
		waiters: make(map[string]*waitEntry),
	}
}

// Register 为本次北向操作的 opID（通常等于入队前设置的 QueuedRPC.ID）登记结果通道与 abort。
//
// 返回值:
//   - ch: 仅应由 Complete 写入一次；调用方在 HTTP 成功收到结果或超时后不再读取。
//   - cancel: 在 wait 超时或客户端断开时必须调用，从表中删除 opID 并关闭 abort，避免泄漏；
//     此后若 CPE 仍迟到回包，Complete 在 select 中取 abort 分支，不再阻塞。
func (w *SyncWaitRegistry) Register(opID string) (<-chan SyncResult, func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.waiters == nil {
		w.waiters = make(map[string]*waitEntry)
	}
	entry := &waitEntry{
		ch:    make(chan SyncResult),
		abort: make(chan struct{}),
	}
	w.waiters[opID] = entry
	cancel := func() {
		w.mu.Lock()
		delete(w.waiters, opID)
		w.mu.Unlock()
		entry.closeAbort()
	}
	return entry.ch, cancel
}

// Complete 根据 CPE 上行 SOAP Header 中的 ID（须与 ACS 下发该 RPC 时 Header 一致）向仍在等待的北向请求投递结果。
// 若 opID 未注册或已被 cancel 清理，则静默返回（幂等）。
// 使用无缓冲 ch 的阻塞发送，保证北向 <-ch 完成后 Processor 才走出 Complete，从而降低 replyWithOptionalNext 时队列仍为空的竞态；
// 与 select 监听 abort 配合：北向超时取消后关闭 abort，避免迟到回包导致 CWMP 协程永久阻塞。
func (w *SyncWaitRegistry) Complete(opID string, res SyncResult) {
	if w == nil {
		return
	}
	opID = strings.TrimSpace(opID)
	if opID == "" {
		return
	}
	w.mu.Lock()
	entry, ok := w.waiters[opID]
	if ok {
		delete(w.waiters, opID)
	}
	w.mu.Unlock()
	if !ok {
		return
	}
	select {
	case entry.ch <- res:
	case <-entry.abort:
	}
}
