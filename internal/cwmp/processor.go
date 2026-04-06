package cwmp

import (
	"bytes"
	"context"
	"runtime"
	"strings"

	"tr069-acs-server/configs"
	logger "tr069-acs-server/internal/log"
	"tr069-acs-server/internal/session"

	"github.com/google/uuid"
)

// syncEnqueueSpinMaxIters 在 dequeue 前协作让出 CPU 的次数上限，用于北向同步链在 Complete 之后、下一条 EnqueueRPC 尚未执行时的短窗口。
const syncEnqueueSpinMaxIters = 4096

// spinUntilPendingRPCOrBudget 在每次 dequeue 前协作让出 CPU：北向在 <-ch 返回后可能尚未执行下一次 EnqueueRPC，
// 短轮询可在不长时间持锁的前提下等到 PendingQueue 非空，降低 replyWithOptionalNext 误判空闲的概率。
func spinUntilPendingRPCOrBudget(sess *session.DeviceSession, maxIters int) {
	for i := 0; i < maxIters; i++ {
		sess.Lock()
		n := len(sess.PendingQueue)
		sess.Unlock()
		if n > 0 {
			return
		}
		runtime.Gosched()
	}
}

// Processor 将 CWMP 解析、会话队列与 SOAP 组装串联，供 HTTP 处理器调用。
type Processor struct {
	Reg    *session.Registry
	Waiter *session.SyncWaitRegistry
}

// NewProcessor 创建 Processor 实例；waiter 可为 nil（不进行北向同步通知）。
func NewProcessor(reg *session.Registry, waiter *session.SyncWaitRegistry) *Processor {
	return &Processor{Reg: reg, Waiter: waiter}
}

// Handle 处理一次 CPE POST：解析 SOAP、更新会话、返回下行 XML（noContent 为 true 时 body 为 nil）、会话 Cookie（sid）、
// SOAP Fault 时是否在 HTTP 层关闭连接、是否应以 HTTP 204 无正文响应（与 nil body 配套）、错误。
// clientIP 用于可选的按 IP 会话回退（空 POST 且无 Cookie 时）；cookie 优先。
// 当 CPE 上行 SOAP Fault 时 closeAfter 为 true，HTTP 响应将带 Connection: close，避免 keep-alive 上与部分 CPE 反复纠缠。
func (p *Processor) Handle(ctx context.Context, body []byte, cookie, clientIP string) ([]byte, string, bool, bool, error) {
	parsed, err := ParseMessage(body)
	if err != nil {
		return nil, "", false, false, err
	}
	httpBodyEmpty := len(bytes.TrimSpace(body)) == 0
	sid, sess := p.Reg.GetOrCreateByCookieOrIP(
		cookie, clientIP, configs.ClientIpSessionFallback(), httpBodyEmpty)
	ns := parsed.CWMPNS
	switch parsed.Kind {
	case KindInform:
		b, s, nc, e := p.handleInform(ctx, sess, sid, parsed, ns)
		return b, s, false, nc, e
	case KindGetParameterNamesResponse:
		b, s, nc, e := p.handleGPNResp(ctx, sess, sid, parsed, ns)
		return b, s, false, nc, e
	case KindGetParameterValuesResponse:
		b, s, nc, e := p.handleGPVResp(ctx, sess, sid, parsed, ns)
		return b, s, false, nc, e
	case KindSetParameterValuesResponse:
		b, s, nc, e := p.handleSPVResp(ctx, sess, sid, parsed, ns)
		return b, s, false, nc, e
	case KindGetRPCMethodsResponse:
		b, s, nc, e := p.handleGRMResp(ctx, sess, sid, parsed, ns)
		return b, s, false, nc, e
	case KindAddObjectResponse:
		b, s, nc, e := p.handleAddObjectResp(ctx, sess, sid, parsed, ns)
		return b, s, false, nc, e
	case KindDeleteObjectResponse:
		b, s, nc, e := p.handleDeleteObjectResp(ctx, sess, sid, parsed, ns)
		return b, s, false, nc, e
	case KindSOAPFault:
		b, s, nc, e := p.handleSOAPFault(ctx, sess, sid, parsed, ns)
		return b, s, true, nc, e
	case KindEmpty:
		b, s, nc, e := p.handleEmpty(ctx, sess, sid, parsed, ns)
		return b, s, false, nc, e
	default:
		return p.emptyResponse(parsed, ns), sid, false, false, nil
	}
}

// handleInform 处理 Inform：绑定序列号、回复 InformResponse，并在队列非空时同包下发下一条 RPC。
// 返回值 noContent 恒为 false（Inform 响应始终为 SOAP）。
func (p *Processor) handleInform(
	ctx context.Context,
	sess *session.DeviceSession,
	sid string,
	parsed *ParsedMessage,
	ns string,
) ([]byte, string, bool, error) {
	if parsed.Inform == nil {
		return BuildSOAPResponse(ns, parsed.CPEHeaderID), sid, false, nil
	}
	sn := strings.TrimSpace(parsed.Inform.DeviceId.SerialNumber)
	p.Reg.MergeSerialIntoHTTPSession(sess, sn, ns)
	sess.Lock()
	sess.LastCPEMsgID = parsed.CPEHeaderID
	sess.Unlock()
	acsMaxEnv := configs.InformResponseMaxEnvelopes()
	logger.Infof("traceId %s Inform sn=%s oui=%s cpeMaxEnv=%d acsInformRespMaxEnv=%d",
		logger.GetTraceId(ctx), sn, parsed.Inform.DeviceId.OUI, parsed.Inform.MaxEnvelopes, acsMaxEnv)
	// Inform.MaxEnvelopes：CPE 声明其在单次 ACS→CPE 的 HTTP 响应中最多可接收的 CWMP 报文条数。
	cpeMaxEnv := parsed.Inform.MaxEnvelopes
	if cpeMaxEnv <= 0 {
		cpeMaxEnv = 1
	}
	// InformResponse.MaxEnvelopes：ACS 声明其在单次 CPE→ACS 的 HTTP 请求中最多可接收的 CWMP 报文条数（见 cwmp.informResponseMaxEnvelopes）。
	parts := []string{InformResponseFragment(int(acsMaxEnv))}
	// cpeMaxEnv 为 1 时同包仅能放 InformResponse；若再拼 GPV/SPV 等，部分 CPE 会以 9003/9000 Fault 拒绝。
	if cpeMaxEnv > 1 {
		if frag, hdr, ok := p.nextRPCFragments(sess, ns, true, parsed.CPEHeaderID); ok {
			parts = append(parts, frag...)
			return BuildSOAPResponse(ns, hdr, parts...), sid, false, nil
		}
	}
	return BuildSOAPResponse(ns, parsed.CPEHeaderID, parts...), sid, false, nil
}

// handleGPNResp 处理 GetParameterNamesResponse，记录参数名与可写性后继续下发队列中下一条 RPC。
func (p *Processor) handleGPNResp(
	ctx context.Context,
	sess *session.DeviceSession,
	sid string,
	parsed *ParsedMessage,
	ns string,
) ([]byte, string, bool, error) {
	p.clearAwaiting(sess)
	if parsed.GPNResp != nil {
		for _, it := range parsed.GPNResp.ParameterList.Items {
			logger.Infof("traceId %s GPNResp name=%s writable=%s",
				logger.GetTraceId(ctx), it.Name, it.Writable)
		}
	}
	p.completeSyncGPN(parsed)
	return p.replyWithOptionalNext(ctx, sess, sid, parsed, ns)
}

// handleGPVResp 处理 GetParameterValuesResponse，记录参数后尝试继续下发队列中下一条 RPC。
func (p *Processor) handleGPVResp(
	ctx context.Context,
	sess *session.DeviceSession,
	sid string,
	parsed *ParsedMessage,
	ns string,
) ([]byte, string, bool, error) {
	p.clearAwaiting(sess)
	if parsed.GPVResp != nil {
		items := parsed.GPVResp.ParameterList.Items
		if len(items) == 0 {
			items = parsed.GPVResp.ParameterValueList.Items
		}
		for _, it := range items {
			logger.Infof("traceId %s GPVResp %s=%s", logger.GetTraceId(ctx), it.Name, it.Value)
		}
	}
	p.completeSyncGPV(parsed)
	return p.replyWithOptionalNext(ctx, sess, sid, parsed, ns)
}

// handleSPVResp 处理 SetParameterValuesResponse，记录状态码后继续队列。
func (p *Processor) handleSPVResp(
	ctx context.Context,
	sess *session.DeviceSession,
	sid string,
	parsed *ParsedMessage,
	ns string,
) ([]byte, string, bool, error) {
	p.clearAwaiting(sess)
	if parsed.SPVResp != nil {
		logger.Infof("traceId %s SPVResp status=%d", logger.GetTraceId(ctx), parsed.SPVResp.Status)
	}
	p.completeSyncSPV(parsed)
	return p.replyWithOptionalNext(ctx, sess, sid, parsed, ns)
}

// handleAddObjectResp 处理 AddObjectResponse，记录新建实例号后继续队列。
func (p *Processor) handleAddObjectResp(
	ctx context.Context,
	sess *session.DeviceSession,
	sid string,
	parsed *ParsedMessage,
	ns string,
) ([]byte, string, bool, error) {
	p.clearAwaiting(sess)
	if parsed.AddObjResp != nil {
		logger.Infof("traceId %s AddObjectResponse instance=%d status=%d",
			logger.GetTraceId(ctx), parsed.AddObjResp.InstanceNumber, parsed.AddObjResp.Status)
	}
	p.completeSyncAddObject(parsed)
	return p.replyWithOptionalNext(ctx, sess, sid, parsed, ns)
}

// handleDeleteObjectResp 处理 DeleteObjectResponse，记录状态后继续队列。
func (p *Processor) handleDeleteObjectResp(
	ctx context.Context,
	sess *session.DeviceSession,
	sid string,
	parsed *ParsedMessage,
	ns string,
) ([]byte, string, bool, error) {
	p.clearAwaiting(sess)
	if parsed.DelObjResp != nil {
		logger.Infof("traceId %s DeleteObjectResponse status=%d",
			logger.GetTraceId(ctx), parsed.DelObjResp.Status)
	}
	p.completeSyncDeleteObject(parsed)
	return p.replyWithOptionalNext(ctx, sess, sid, parsed, ns)
}

// handleGRMResp 处理 GetRPCMethodsResponse，随后下发队列中下一条 RPC（若有）。
func (p *Processor) handleGRMResp(
	ctx context.Context,
	sess *session.DeviceSession,
	sid string,
	parsed *ParsedMessage,
	ns string,
) ([]byte, string, bool, error) {
	logger.Infof("traceId %s GetRPCMethodsResponse", logger.GetTraceId(ctx))
	return p.replyWithOptionalNext(ctx, sess, sid, parsed, ns)
}

// handleSOAPFault 处理 CPE 上行的 SOAP Fault（例如不支持某 CWMP 方法时回 9000）。
// 下行仅回空 SOAP Body，不在本包内重复 GetRPCMethods；Handle 会对该响应标记 HTTP Connection: close 以结束本连接。
func (p *Processor) handleSOAPFault(
	ctx context.Context,
	_ *session.DeviceSession,
	sid string,
	parsed *ParsedMessage,
	ns string,
) ([]byte, string, bool, error) {
	logger.Warnf("traceId %s CPE SOAP Fault, response empty SOAP + Connection close",
		logger.GetTraceId(ctx))
	return BuildSOAPResponse(ns, parsed.CPEHeaderID), sid, false, nil
}

// handleEmpty 处理无方法体的 SOAP：优先下发队列；否则按 emptyPostResponseWhenQueueEmpty 处理（GetRPCMethods / 空 SOAP 或 HTTP 204）。
func (p *Processor) handleEmpty(
	ctx context.Context,
	sess *session.DeviceSession,
	sid string,
	parsed *ParsedMessage,
	ns string,
) ([]byte, string, bool, error) {
	if frags, hdr, ok := p.nextRPCFragments(sess, ns, false, parsed.CPEHeaderID); ok {
		return BuildSOAPResponse(ns, hdr, frags...), sid, false, nil
	}
	body, noContent, err := p.emptyPostResponseWhenQueueEmpty(ctx, ns)
	if err != nil {
		return nil, sid, false, err
	}
	return body, sid, noContent, nil
}

// emptyPostResponseWhenQueueEmpty 在 PendingQueue 已空时决定下行内容：
// 1) emptyPostSendGetRPCMethods 为 true → GetRPCMethods；
// 2) 否则空 SOAP Body；若 emptyPostIdleRespondNoContent 为 true 则改为 (nil, true) 由 HTTP 层回 HTTP 204。
func (p *Processor) emptyPostResponseWhenQueueEmpty(
	ctx context.Context,
	ns string,
) ([]byte, bool, error) {
	if configs.EmptyPostSendGetRPCMethods() {
		hdr := uuid.NewString()
		logger.Infof("traceId %s empty CWMP body, send GetRPCMethods", logger.GetTraceId(ctx))
		return BuildSOAPResponse(ns, hdr, GetRPCMethodsFragment()), false, nil
	}
	logger.Infof("traceId %s empty CWMP body, idle tail (empty SOAP or HTTP 204 per emptyPostIdleRespondNoContent)",
		logger.GetTraceId(ctx))
	if configs.EmptyPostIdleRespondNoContent() {
		return nil, true, nil
	}
	hdr := uuid.NewString()
	return BuildSOAPResponse(ns, hdr), false, nil
}

// replyWithOptionalNext 在已处理 CPE 响应后，若队列仍有任务则组包下一条 RPC；
// 否则在无 RPC 可下发时回空 Body 的 SOAP，或在 emptyPostIdleRespondNoContent 时回 (nil, true) 供 HTTP 204。
func (p *Processor) replyWithOptionalNext(
	ctx context.Context,
	sess *session.DeviceSession,
	sid string,
	parsed *ParsedMessage,
	ns string,
) ([]byte, string, bool, error) {
	if frags, hdr, ok := p.nextRPCFragments(sess, ns, false, parsed.CPEHeaderID); ok {
		return BuildSOAPResponse(ns, hdr, frags...), sid, false, nil
	}
	if configs.EmptyPostIdleRespondNoContent() {
		return nil, sid, true, nil
	}
	return BuildSOAPResponse(ns, parsed.CPEHeaderID), sid, false, nil
}

// emptyResponse 对未知 CWMP 方法返回仅含 Header 与空 Body 的 SOAP，避免 CPE 长时间等待。
func (p *Processor) emptyResponse(parsed *ParsedMessage, ns string) []byte {
	return BuildSOAPResponse(ns, parsed.CPEHeaderID)
}

// clearAwaiting 清除上一轮 ACS 下发 RPC 的等待标记。
func (p *Processor) clearAwaiting(sess *session.DeviceSession) {
	sess.Lock()
	defer sess.Unlock()
	sess.AwaitingRPCID = ""
	sess.AwaitingKind = ""
}

// nextRPCFragments 从队列取下一条 RPC 并生成 Body 片段；combinedInform 为 true 时 Header 使用 CPE Inform 的 ID。
func (p *Processor) nextRPCFragments(
	sess *session.DeviceSession,
	ns string,
	combinedInform bool,
	cpeMsgID string,
) ([]string, string, bool) {
	_ = ns
	spinUntilPendingRPCOrBudget(sess, syncEnqueueSpinMaxIters)
	sess.Lock()
	defer sess.Unlock()
	if len(sess.PendingQueue) == 0 {
		return nil, "", false
	}
	rpc := sess.PendingQueue[0]
	var frags []string
	switch rpc.Kind {
	case session.RPCGetParameterNames:
		path := strings.TrimSpace(rpc.ParameterPath)
		if path == "" {
			return nil, "", false
		}
		frags = []string{GetParameterNamesFragment(path, rpc.NextLevel)}
	case session.RPCGetParameterValues:
		if len(rpc.ParameterNames) == 0 {
			return nil, "", false
		}
		frags = []string{GetParameterValuesFragment(rpc.ParameterNames)}
	case session.RPCSetParameterValues:
		pairs := make([]ParameterPair, 0, len(rpc.Parameters))
		for _, pair := range rpc.Parameters {
			pairs = append(pairs, ParameterPair{Name: pair.Name, Value: pair.Value})
		}
		if len(pairs) == 0 {
			return nil, "", false
		}
		frags = []string{SetParameterValuesFragment(pairs, rpc.ID)}
	case session.RPCReboot:
		frags = []string{RebootFragment(rpc.ID)}
	case session.RPCAddObject:
		if strings.TrimSpace(rpc.ObjectName) == "" {
			return nil, "", false
		}
		frags = []string{AddObjectFragment(rpc.ObjectName, rpc.ID)}
	case session.RPCDeleteObject:
		if strings.TrimSpace(rpc.ObjectName) == "" {
			return nil, "", false
		}
		frags = []string{DeleteObjectFragment(rpc.ObjectName)}
	default:
		return nil, "", false
	}
	sess.PendingQueue = sess.PendingQueue[1:]
	// Header ID 优先级：预置 rpc.ID（北向同步 opId）> Inform 同包 cpeMsgID > 新 UUID。
	// 当 rpc.ID 非空时强制使用之，以便 CPE 在 *Response 中回显同一 ID；可能与仅用 Inform ID 的实机习惯不同，见 README。
	var hdr string
	switch {
	case strings.TrimSpace(rpc.ID) != "":
		hdr = strings.TrimSpace(rpc.ID)
	case combinedInform && cpeMsgID != "":
		hdr = cpeMsgID
	default:
		hdr = uuid.NewString()
	}
	sess.AwaitingRPCID = hdr
	sess.AwaitingKind = rpc.Kind
	return frags, hdr, true
}
