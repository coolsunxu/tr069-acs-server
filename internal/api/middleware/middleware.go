package middleware

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"time"

	logger "tr069-acs-server/internal/log"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/spf13/cast"
)

const stackBufSize = 64 << 10

type bodyLogWriter struct {
	gin.ResponseWriter
	body *bytes.Buffer
}

// Write 将响应体写入底层 Writer 与缓存，供访问日志使用。
func (w bodyLogWriter) Write(b []byte) (int, error) {
	if _, err := w.body.Write(b); err != nil {
		logger.Warn("body write error:", err)
	}
	return w.ResponseWriter.Write(b)
}

// RecoverMiddleware 捕获 panic 并返回 500，避免进程崩溃。
func RecoverMiddleware(c *gin.Context) {
	defer func() {
		if err := recover(); err != nil {
			buf := make([]byte, stackBufSize)
			buf = buf[:runtime.Stack(buf, false)]
			logger.Infof("traceId %s http: panic serving err: %v\n%s",
				logger.GetTraceId(c.Request.Context()), err, buf)
			c.JSON(http.StatusInternalServerError, gin.H{"msg": "internal server error"})
		}
	}()
	c.Next()
}

// Trace 为每个请求注入 trace_id 到 Request.Context。
func Trace(c *gin.Context) {
	ctx := context.WithValue(c.Request.Context(), "trace_id", uuid.NewString())
	c.Request = c.Request.WithContext(ctx)
	c.Next()
}

// AccessLogger 记录请求方法、URI、体与响应摘要及耗时（管理 API 使用；CWMP 路由勿挂此中间件以免大 Body 刷屏）。
func AccessLogger(c *gin.Context) {
	blw := &bodyLogWriter{body: bytes.NewBuffer(nil), ResponseWriter: c.Writer}
	c.Writer = blw
	startTime := time.Now()
	var bodyBytes []byte
	if c.Request.Body != nil {
		bodyBytes, _ = io.ReadAll(c.Request.Body)
	}
	c.Request.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))
	c.Next()
	latency := time.Since(startTime)
	msg := fmt.Sprintf("traceId %s method:%v uri:%v req_body:%v resp:%v status_code:%v latency:%v",
		logger.GetTraceId(c.Request.Context()),
		c.Request.Method,
		c.Request.RequestURI,
		cast.ToString(bodyBytes),
		blw.body.String(),
		c.Writer.Status(),
		latency,
	)
	logger.Info(msg)
}
