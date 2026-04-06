package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"tr069-acs-server/configs"
	logger "tr069-acs-server/internal/log"
	"tr069-acs-server/internal/session"

	"github.com/gin-gonic/gin"
)

const (
	defaultQueryTreeMaxDepth = 64
	defaultGpvBatchSize      = 32
	maxPerRPCWaitSec         = 30
	minPerRPCWait            = time.Second
)

// QueryTreeRequest 为 POST /api/device/parameters/query-tree 的请求体。
type QueryTreeRequest struct {
	SerialNumber string   `json:"serialNumber"`
	Paths        []string `json:"paths"`
	// TimeoutSec 整体超时秒数；0 或未传时使用 api.maxSyncWaitSec。
	TimeoutSec int `json:"timeoutSec,omitempty"`
	// MaxDepth 对象递归最大深度，默认 64。
	MaxDepth int `json:"maxDepth,omitempty"`
	// GpvBatchSize 单次 GetParameterValues 最多包含的路径条数，默认 32。
	GpvBatchSize int `json:"gpvBatchSize,omitempty"`
}

// QueryTreeBlock 为单个对象下的叶子参数聚合（与北向示例 JSON 对齐）。
type QueryTreeBlock struct {
	ResolvedPath string            `json:"resolved_path"`
	ResultParams map[string]string `json:"result_params"`
}

// QueryTreeErrorItem 记录某路径上 RPC 失败原因（仍可能返回部分 results）。
type QueryTreeErrorItem struct {
	Path string `json:"path"`
	Msg  string `json:"msg"`
}

// queryTreeWalker 持有单次 query-tree 请求的上下文与输出缓冲。
type queryTreeWalker struct {
	h         *ControlHandler
	sn        string
	ctx       context.Context
	results   []QueryTreeBlock
	errs      []QueryTreeErrorItem
	visited   map[string]struct{}
	maxDepth  int
	batchSize int
}

// QueryParametersTree 阻塞式遍历：对 paths 中对象路径（须以 . 结尾）递归 GPN+GPV；叶子路径单次 GPV。
// 响应 200 时含 results 与可选 errors（部分失败不中断时累积）。
func (h *ControlHandler) QueryParametersTree(c *gin.Context) {
	var req QueryTreeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"msg": err.Error()})
		return
	}
	sn := strings.TrimSpace(req.SerialNumber)
	if sn == "" {
		c.JSON(http.StatusBadRequest, gin.H{"msg": "serialNumber required"})
		return
	}
	paths := normalizeInputPaths(req.Paths)
	if len(paths) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"msg": "paths required (non-empty array)"})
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
	timeoutSec := req.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = maxSec
	}
	if timeoutSec > maxSec {
		timeoutSec = maxSec
	}
	maxDepth := req.MaxDepth
	if maxDepth <= 0 {
		maxDepth = defaultQueryTreeMaxDepth
	}
	batch := req.GpvBatchSize
	if batch <= 0 {
		batch = defaultGpvBatchSize
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(timeoutSec)*time.Second)
	defer cancel()
	w := &queryTreeWalker{
		h:         h,
		sn:        sn,
		ctx:       ctx,
		results:   nil,
		errs:      nil,
		visited:   make(map[string]struct{}),
		maxDepth:  maxDepth,
		batchSize: batch,
	}
	for _, p := range paths {
		if strings.HasSuffix(p, ".") {
			w.walkObject(p, 0)
		} else {
			w.queryLeaf(p)
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"serialNumber": sn,
		"results":      w.results,
		"errors":       w.errs,
	})
}

// splitGPNParameterInfos 将 GetParameterNames 返回的 Name 分为子对象路径（尾点）与叶子全路径，供表驱动测试覆盖。
func splitGPNParameterInfos(infos []session.ParameterInfoKV) (subObjs []string, leafFull []string) {
	for _, info := range infos {
		name := strings.TrimSpace(info.Name)
		if name == "" {
			continue
		}
		if strings.HasSuffix(name, ".") {
			subObjs = append(subObjs, name)
		} else {
			leafFull = append(leafFull, name)
		}
	}
	return subObjs, leafFull
}

// normalizeInputPaths 去空白并去掉空串。
func normalizeInputPaths(paths []string) []string {
	var out []string
	for _, p := range paths {
		t := strings.TrimSpace(p)
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

// perRPCWait 单次同步 RPC 等待上限：取 min(30s, context 剩余截止时间)，且至少 minPerRPCWait，避免单步占满整体 deadline。
func (w *queryTreeWalker) perRPCWait() time.Duration {
	d := maxPerRPCWaitSec * time.Second
	if dl, ok := w.ctx.Deadline(); ok {
		rem := time.Until(dl)
		if rem < minPerRPCWait {
			return minPerRPCWait
		}
		if rem < d {
			d = rem
		}
	}
	return d
}

func (w *queryTreeWalker) appendErr(path, msg string) {
	w.errs = append(w.errs, QueryTreeErrorItem{Path: path, Msg: msg})
}

// walkObject 对对象路径 P 执行 GPN(NextLevel=true)，本层叶子 GPV 后递归子对象。
func (w *queryTreeWalker) walkObject(objectPath string, depth int) {
	if depth > w.maxDepth {
		w.appendErr(objectPath, fmt.Sprintf("maxDepth %d exceeded", w.maxDepth))
		return
	}
	if _, dup := w.visited[objectPath]; dup {
		return
	}
	w.visited[objectPath] = struct{}{}
	gpnRPC := session.QueuedRPC{
		Kind:          session.RPCGetParameterNames,
		ParameterPath: objectPath,
		NextLevel:     true,
	}
	res, err := w.h.syncEnqueueAndWait(w.ctx, w.sn, gpnRPC, w.perRPCWait())
	if err != nil {
		w.appendErr(objectPath, syncErrMsg(err))
		return
	}
	if !res.OK {
		w.appendErr(objectPath, "GetParameterNames failed")
		return
	}
	subObjs, leafFull := splitGPNParameterInfos(res.ParameterInfos)
	params := w.gpvBatchesMerged(objectPath, leafFull)
	w.results = append(w.results, QueryTreeBlock{
		ResolvedPath: objectPath,
		ResultParams: params,
	})
	for _, sub := range subObjs {
		w.walkObject(sub, depth+1)
	}
}

// gpvBatchesMerged 对叶子全路径分批 GPV，合并为 短名->值（短名相对 objectPath）。
func (w *queryTreeWalker) gpvBatchesMerged(objectPath string, leafFull []string) map[string]string {
	out := make(map[string]string)
	for i := 0; i < len(leafFull); i += w.batchSize {
		end := i + w.batchSize
		if end > len(leafFull) {
			end = len(leafFull)
		}
		chunk := leafFull[i:end]
		gpvRPC := session.QueuedRPC{
			Kind:           session.RPCGetParameterValues,
			ParameterNames: chunk,
		}
		res, err := w.h.syncEnqueueAndWait(w.ctx, w.sn, gpvRPC, w.perRPCWait())
		if err != nil {
			w.appendErr(objectPath, fmt.Sprintf("GetParameterValues: %v", err))
			continue
		}
		if !res.OK {
			w.appendErr(objectPath, "GetParameterValues failed")
			continue
		}
		for _, kv := range res.Parameters {
			short := shortParamNameUnderObject(kv.Name, objectPath)
			if prev, ok := out[short]; ok && prev != kv.Value {
				logger.Warnf("traceId %s query-tree short key collision %q (overwrite)", logger.GetTraceId(w.ctx), short)
			}
			out[short] = kv.Value
		}
	}
	return out
}

// queryLeaf 对单条叶子全路径执行 GPV，结果挂到其父对象路径块。
func (w *queryTreeWalker) queryLeaf(leafPath string) {
	parent, short, ok := parentObjectPathAndShortName(leafPath)
	if !ok {
		w.appendErr(leafPath, "invalid leaf path (need at least one dot)")
		return
	}
	gpvRPC := session.QueuedRPC{
		Kind:           session.RPCGetParameterValues,
		ParameterNames: []string{leafPath},
	}
	res, err := w.h.syncEnqueueAndWait(w.ctx, w.sn, gpvRPC, w.perRPCWait())
	if err != nil {
		w.appendErr(leafPath, syncErrMsg(err))
		return
	}
	if !res.OK || len(res.Parameters) == 0 {
		w.appendErr(leafPath, "GetParameterValues failed or empty")
		return
	}
	val := ""
	for _, kv := range res.Parameters {
		if kv.Name == leafPath || len(res.Parameters) == 1 {
			val = kv.Value
			break
		}
	}
	if val == "" && len(res.Parameters) > 0 {
		val = res.Parameters[0].Value
	}
	w.results = append(w.results, QueryTreeBlock{
		ResolvedPath: parent,
		ResultParams: map[string]string{short: val},
	})
}

func syncErrMsg(err error) string {
	if errors.Is(err, errSyncWaitTimeout) {
		return "wait timeout"
	}
	if err != nil {
		return err.Error()
	}
	return "unknown error"
}

// parentObjectPathAndShortName 从叶子全路径解析父对象路径（带尾点）与叶子短名。
// 若路径以 `.` 开头（如 `.Enable`），父对象路径为 `.`。
func parentObjectPathAndShortName(leafFull string) (parent string, short string, ok bool) {
	i := strings.LastIndex(leafFull, ".")
	if i < 0 {
		return "", "", false
	}
	if i == 0 {
		return ".", leafFull[1:], true
	}
	parentBase := leafFull[:i]
	return parentBase + ".", leafFull[i+1:], true
}

// shortParamNameUnderObject 将全路径转为相对 objectPath 的短名；无法前缀匹配时退回最后一段。
func shortParamNameUnderObject(fullPath, objectPath string) string {
	if strings.HasPrefix(fullPath, objectPath) {
		return strings.TrimPrefix(fullPath, objectPath)
	}
	i := strings.LastIndex(fullPath, ".")
	if i < 0 {
		return fullPath
	}
	return fullPath[i+1:]
}
