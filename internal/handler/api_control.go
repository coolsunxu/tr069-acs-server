package handler

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"tr069-acs-server/configs"
	logger "tr069-acs-server/internal/log"
	"tr069-acs-server/internal/session"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// errSyncWaitTimeout 表示同步等待 CPE 回包超时（未收到 Complete）。
var errSyncWaitTimeout = errors.New("sync wait timeout")

// errSyncNoWaiter 表示未配置 SyncWaitRegistry，无法同步 RPC。
var errSyncNoWaiter = errors.New("sync wait registry not configured")

// ControlHandler 北向管理 API：按序列号向设备 RPC 队列入队，可选同步等待 CPE 回包。
type ControlHandler struct {
	Reg    *session.Registry
	Waiter *session.SyncWaitRegistry
}

// NewControlHandler 创建管理 API 处理器；waiter 可为 nil（此时仅支持异步入队，带 waitTimeoutSec 将报错）。
func NewControlHandler(reg *session.Registry, waiter *session.SyncWaitRegistry) *ControlHandler {
	return &ControlHandler{Reg: reg, Waiter: waiter}
}

// EnqueueRequest 为 POST /api/device/enqueue 的 JSON 体。
type EnqueueRequest struct {
	SerialNumber   string                `json:"serialNumber"`
	RPC            session.QueuedRPCKind `json:"rpc"`
	ParameterNames []string              `json:"parameterNames,omitempty"`
	Parameters     []session.ParamKV     `json:"parameters,omitempty"`
	ObjectName     string                `json:"objectName,omitempty"`
	ParameterPath  string                `json:"parameterPath,omitempty"`
	NextLevel      bool                  `json:"nextLevel,omitempty"`
	// WaitTimeoutSec 大于 0 时阻塞直至 CPE 对该次 RPC 回包（Header ID 与下发一致）或超时；0 或未传表示异步。
	WaitTimeoutSec int `json:"waitTimeoutSec,omitempty"`
}

// Enqueue 将一条 RPC 写入指定序列号设备的队列；waitTimeoutSec>0 时阻塞至回包或返回 504。
func (h *ControlHandler) Enqueue(c *gin.Context) {
	var req EnqueueRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"msg": err.Error()})
		return
	}
	sn := strings.TrimSpace(req.SerialNumber)
	if sn == "" {
		c.JSON(http.StatusBadRequest, gin.H{"msg": "serialNumber required"})
		return
	}
	if err := validateEnqueue(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"msg": err.Error()})
		return
	}
	if req.WaitTimeoutSec < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"msg": "waitTimeoutSec must be >= 0"})
		return
	}
	if req.WaitTimeoutSec > 0 {
		h.handleSyncEnqueue(c, sn, &req)
		return
	}
	h.enqueueAsync(c, sn, &req)
}

// enqueueAsync 异步入队：立即返回 200，与未支持同步等待前的行为一致。
func (h *ControlHandler) enqueueAsync(c *gin.Context, sn string, req *EnqueueRequest) {
	rpc := buildQueuedRPC(req)
	if err := h.Reg.EnqueueRPC(sn, rpc); err != nil {
		logger.Errorf("traceId %s enqueue err: %v", logger.GetTraceId(c.Request.Context()), err)
		c.JSON(http.StatusInternalServerError, gin.H{"msg": "enqueue failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"msg": "ok", "serialNumber": sn, "rpc": req.RPC})
}

// handleSyncEnqueue 注册 opId、入队并 select：收到 Complete 则 200+result，否则超时 504。
func (h *ControlHandler) handleSyncEnqueue(c *gin.Context, sn string, req *EnqueueRequest) {
	if req.RPC == session.RPCReboot {
		c.JSON(http.StatusBadRequest, gin.H{
			"msg": "Reboot does not support waitTimeoutSec; omit it or set 0 for async only",
		})
		return
	}
	if h.Waiter == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"msg": "sync wait registry not configured"})
		return
	}
	maxSec := int(configs.MaxSyncWaitSec())
	if maxSec <= 0 {
		maxSec = int(configs.DefaultMaxSyncWaitSec)
	}
	waitSec := req.WaitTimeoutSec
	if waitSec > maxSec {
		waitSec = maxSec
	}
	rpc := buildQueuedRPC(req)
	res, opID, err := h.syncEnqueueAndWaitWithID(c.Request.Context(), sn, rpc, time.Duration(waitSec)*time.Second)
	if err != nil {
		if errors.Is(err, errSyncWaitTimeout) {
			c.JSON(http.StatusGatewayTimeout, gin.H{
				"msg":          "wait timeout",
				"serialNumber": sn,
				"opId":         opID,
			})
			return
		}
		logger.Errorf("traceId %s sync enqueue err: %v", logger.GetTraceId(c.Request.Context()), err)
		c.JSON(http.StatusInternalServerError, gin.H{"msg": "enqueue failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"msg":          "ok",
		"serialNumber": sn,
		"rpc":          req.RPC,
		"opId":         opID,
		"result":       res,
	})
}

// syncEnqueueAndWait 将已填好 Kind 与参数的 rpc 入队，阻塞至 Complete 或 wait 超时或 ctx 取消。
// rpc.ID 由本函数写入；返回的 SyncResult 为 CPE 回包结构化结果。
func (h *ControlHandler) syncEnqueueAndWait(ctx context.Context, sn string, rpc session.QueuedRPC, wait time.Duration) (session.SyncResult, error) {
	res, _, err := h.syncEnqueueAndWaitWithID(ctx, sn, rpc, wait)
	return res, err
}

// syncEnqueueAndWaitWithID 与 syncEnqueueAndWait 相同，额外返回分配的 opId（用于超时响应等）。
func (h *ControlHandler) syncEnqueueAndWaitWithID(
	ctx context.Context,
	sn string,
	rpc session.QueuedRPC,
	wait time.Duration,
) (session.SyncResult, string, error) {
	var zero session.SyncResult
	if h.Waiter == nil {
		return zero, "", errSyncNoWaiter
	}
	opID := uuid.NewString()
	rpc.ID = opID
	ch, cancel := h.Waiter.Register(opID)
	defer cancel()
	if err := h.Reg.EnqueueRPC(sn, rpc); err != nil {
		return zero, opID, err
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case res := <-ch:
		return res, opID, nil
	case <-timer.C:
		return zero, opID, errSyncWaitTimeout
	case <-ctx.Done():
		return zero, opID, ctx.Err()
	}
}

// buildQueuedRPC 根据请求构造入队 RPC；同步路径下由调用方设置 ID。
func buildQueuedRPC(req *EnqueueRequest) session.QueuedRPC {
	return session.QueuedRPC{
		Kind:           req.RPC,
		ParameterNames: req.ParameterNames,
		Parameters:     req.Parameters,
		ObjectName:     strings.TrimSpace(req.ObjectName),
		ParameterPath:  strings.TrimSpace(req.ParameterPath),
		NextLevel:      req.NextLevel,
	}
}

func validateEnqueue(req *EnqueueRequest) error {
	switch req.RPC {
	case session.RPCGetParameterNames:
		if strings.TrimSpace(req.ParameterPath) == "" {
			return errNeedParameterPath
		}
	case session.RPCGetParameterValues:
		if len(req.ParameterNames) == 0 {
			return errNeedParamNames
		}
	case session.RPCSetParameterValues:
		if len(req.Parameters) == 0 {
			return errNeedParameters
		}
	case session.RPCReboot:
		return nil
	case session.RPCAddObject, session.RPCDeleteObject:
		if strings.TrimSpace(req.ObjectName) == "" {
			return errNeedObjectName
		}
		return nil
	default:
		return errUnknownRPC
	}
	return nil
}

var (
	errNeedParameterPath = errString("parameterPath required for GetParameterNames")
	errNeedParamNames    = errString("parameterNames required for GetParameterValues")
	errNeedParameters    = errString("parameters required for SetParameterValues")
	errNeedObjectName    = errString("objectName required for AddObject and DeleteObject")
	errUnknownRPC        = errString("unknown rpc")
)

type errString string

func (e errString) Error() string { return string(e) }
