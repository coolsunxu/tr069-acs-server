package session

import (
	"sync"

	"github.com/google/uuid"
)

// CookieSessionName 为 Set-Cookie 使用的会话 Cookie 名称，用于在无长连接时关联同一 CPE 的多次 POST。
const CookieSessionName = "tr069_acs_session"

// QueuedRPCKind 表示北向 API 入队的 CWMP RPC 类型。
type QueuedRPCKind string

const (
	RPCGetParameterValues   QueuedRPCKind = "GetParameterValues"
	RPCGetParameterNames    QueuedRPCKind = "GetParameterNames"
	RPCSetParameterValues   QueuedRPCKind = "SetParameterValues"
	RPCReboot               QueuedRPCKind = "Reboot"
	RPCAddObject            QueuedRPCKind = "AddObject"
	RPCDeleteObject         QueuedRPCKind = "DeleteObject"
)

// ParamKV 表示 SetParameterValues 中单个参数名与待写入值。
type ParamKV struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// QueuedRPC 描述一条待下发给 CPE 的 RPC（在 Inform 之后或上一轮响应完成后发出）。
type QueuedRPC struct {
	Kind           QueuedRPCKind `json:"rpc"`
	ParameterNames []string      `json:"parameterNames,omitempty"`
	Parameters     []ParamKV     `json:"parameters,omitempty"`
	// ObjectName 用于 AddObject（父对象路径，通常以 . 结尾）或 DeleteObject（实例完整路径）。
	ObjectName string `json:"objectName,omitempty"`
	// ParameterPath、NextLevel 用于 GetParameterNames（TR-069 ParameterPath / NextLevel）。
	ParameterPath string `json:"parameterPath,omitempty"`
	NextLevel     bool   `json:"nextLevel,omitempty"`
	ID            string `json:"-"`
}

// DeviceSession 表示单个 CPE 在 ACS 侧的会话状态与 RPC 队列（内嵌 Mutex 供跨包与 Registry 同步）。
type DeviceSession struct {
	sync.Mutex
	SessionID     string
	SerialNumber  string
	PendingQueue  []QueuedRPC
	OfflineQueue  []QueuedRPC
	CWMPNamespace string
	LastCPEMsgID  string
	AwaitingRPCID string
	AwaitingKind  QueuedRPCKind
}

// Registry 维护 Cookie 会话、按序列号占位与合并逻辑。
type Registry struct {
	mu          sync.RWMutex
	bySessionID map[string]*DeviceSession
	bySerial    map[string]*DeviceSession
	// lastByIP 记录客户端 IP 最近绑定的 HTTP 会话（仅当启用 clientIpSessionFallback 且空 POST 无 Cookie 时参与解析）。
	lastByIP map[string]*DeviceSession
}

// NewRegistry 创建空的会话注册表。
func NewRegistry() *Registry {
	return &Registry{
		bySessionID: make(map[string]*DeviceSession),
		bySerial:    make(map[string]*DeviceSession),
	}
}

// EnqueueRPC 按设备序列号入队 RPC。
// 若会话尚无 HTTP Cookie 绑定（SessionID 为空），写入 OfflineQueue，待 Inform 合并进当前连接会话；
// 若已绑定（SessionID 非空），直接追加 PendingQueue，供同一会话内下一轮 CWMP 响应立即下发。
func (r *Registry) EnqueueRPC(serialNumber string, rpc QueuedRPC) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	ds, ok := r.bySerial[serialNumber]
	if !ok {
		ds = &DeviceSession{SerialNumber: serialNumber}
		r.bySerial[serialNumber] = ds
	}
	ds.Lock()
	defer ds.Unlock()
	if ds.SessionID != "" {
		ds.PendingQueue = append(ds.PendingQueue, rpc)
	} else {
		ds.OfflineQueue = append(ds.OfflineQueue, rpc)
	}
	return nil
}

// GetOrCreateByCookie 根据请求 Cookie 查找或创建 HTTP 会话，并登记 bySessionID。
func (r *Registry) GetOrCreateByCookie(cookieVal string) (sid string, s *DeviceSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cookieVal != "" {
		if s, ok := r.bySessionID[cookieVal]; ok {
			return cookieVal, s
		}
	}
	sid = uuid.NewString()
	s = &DeviceSession{SessionID: sid}
	r.bySessionID[sid] = s
	return sid, s
}

// GetOrCreateByCookieOrIP 先按 Cookie 命中会话；否则在允许且 HTTP body 为空时按 clientIP 复用 BindCWMPClientIP 登记的会话。
func (r *Registry) GetOrCreateByCookieOrIP(
	cookieVal, clientIP string,
	useIPFallback, httpBodyEmpty bool,
) (sid string, s *DeviceSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cookieVal != "" {
		if s, ok := r.bySessionID[cookieVal]; ok {
			return cookieVal, s
		}
	}
	if useIPFallback && httpBodyEmpty && clientIP != "" && r.lastByIP != nil {
		if s := r.lastByIP[clientIP]; s != nil && s.SessionID != "" {
			return s.SessionID, s
		}
	}
	sid = uuid.NewString()
	s = &DeviceSession{SessionID: sid}
	r.bySessionID[sid] = s
	return sid, s
}

// BindCWMPClientIP 将本次响应使用的 sessionID 与客户端 IP 关联，供无 Cookie 的空 POST 回退使用。
func (r *Registry) BindCWMPClientIP(clientIP, sessionID string) {
	if clientIP == "" || sessionID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.bySessionID[sessionID]
	if !ok || s == nil {
		return
	}
	if r.lastByIP == nil {
		r.lastByIP = make(map[string]*DeviceSession)
	}
	r.lastByIP[clientIP] = s
}

// MergeSerialIntoHTTPSession 在收到 Inform 后将序列号绑定到当前 Cookie 会话，并合并同序列号的占位队列。
func (r *Registry) MergeSerialIntoHTTPSession(httpSess *DeviceSession, serial, ns string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	httpSess.Lock()
	defer httpSess.Unlock()
	placeholder, hadPh := r.bySerial[serial]
	if hadPh && placeholder != httpSess {
		placeholder.Lock()
		httpSess.PendingQueue = append(httpSess.PendingQueue, placeholder.PendingQueue...)
		httpSess.OfflineQueue = append(httpSess.OfflineQueue, placeholder.OfflineQueue...)
		placeholder.Unlock()
		if placeholder.SessionID != "" {
			delete(r.bySessionID, placeholder.SessionID)
		}
	}
	httpSess.SerialNumber = serial
	if ns != "" {
		httpSess.CWMPNamespace = ns
	}
	r.bySerial[serial] = httpSess
	if len(httpSess.OfflineQueue) > 0 {
		httpSess.PendingQueue = append(httpSess.PendingQueue, httpSess.OfflineQueue...)
		httpSess.OfflineQueue = httpSess.OfflineQueue[:0]
	}
}

// SessionByCookie 仅按 Cookie 查找会话。
func (r *Registry) SessionByCookie(cookieVal string) *DeviceSession {
	if cookieVal == "" {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.bySessionID[cookieVal]
}
