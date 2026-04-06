package handler

import (
	"bytes"
	"io"
	"net/http"
	"strconv"
	"strings"

	"tr069-acs-server/configs"
	"tr069-acs-server/internal/cwmp"
	logger "tr069-acs-server/internal/log"
	"tr069-acs-server/internal/session"

	"github.com/gin-gonic/gin"
)

const cwmpLogBodyMax = 2048

// CwmpHTTPHandler CWMP HTTP 入口：读取 SOAP、绑定会话 Cookie、返回 text/xml。
type CwmpHTTPHandler struct {
	Proc *cwmp.Processor
}

// NewCwmpHTTPHandler 创建 CWMP 处理器。
func NewCwmpHTTPHandler(proc *cwmp.Processor) *CwmpHTTPHandler {
	return &CwmpHTTPHandler{Proc: proc}
}

// HandlePOST 处理 CPE 的 HTTP POST（CWMP）。
func (h *CwmpHTTPHandler) HandlePOST(c *gin.Context) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		logger.Warnf("traceId %s read cwmp body err: %v", logger.GetTraceId(c.Request.Context()), err)
		c.Status(http.StatusBadRequest)
		return
	}
	logCWMPBody(c, body)
	cookie, _ := c.Cookie(session.CookieSessionName)
	clientIP := c.ClientIP()
	ctx := c.Request.Context()
	resp, sid, closeAfterFault, noContent, err := h.Proc.Handle(ctx, body, cookie, clientIP)
	if err != nil {
		logger.Warnf("traceId %s cwmp process err: %v", logger.GetTraceId(ctx), err)
		c.Status(http.StatusBadRequest)
		return
	}
	h.Proc.Reg.BindCWMPClientIP(clientIP, sid)
	if noContent {
		writeCwmpNoContentResponse(c, sid, closeAfterFault)
		logger.Infof("traceId %s cwmp resp HTTP 204 No Content cookieInbound=%t clientIP=%s connectionClose=%v",
			logger.GetTraceId(ctx), cookie != "", clientIP, closeAfterFault)
		return
	}
	closeConn := closeAfterFault ||
		(configs.CloseConnectionAfterRpcResponse() && cwmp.ResponseCarriesDownstreamRPC(resp))
	writeCwmpXMLResponse(c, sid, resp, closeConn)
	logger.Infof("traceId %s cwmp resp len=%d cookieInbound=%t clientIP=%s connectionClose=%v",
		logger.GetTraceId(ctx), len(resp), cookie != "", clientIP, closeConn)
	if len(resp) > 0 && bytes.Contains(resp, []byte("GetParameterValues")) {
		logger.Infof("traceId %s cwmp outbound GetParameterValues (soap-env envelope), len=%d",
			logger.GetTraceId(ctx), len(resp))
	}
}

// writeCwmpNoContentResponse 在「无下行 CWMP RPC、仅结束会话」场景写入 HTTP 204：无正文、仍下发会话 Cookie，可选 Connection: close（与 SOAP Fault 路径一致）。
func writeCwmpNoContentResponse(c *gin.Context, sid string, closeConn bool) {
	c.SetCookie(session.CookieSessionName, sid, 86400*7, "/", "", false, true)
	h := c.Writer.Header()
	h.Del("Content-Type")
	h.Del("Content-Length")
	if closeConn {
		h.Set("Connection", "close")
	} else {
		h.Set("Connection", "keep-alive")
	}
	c.Status(http.StatusNoContent)
}

// writeCwmpXMLResponse 写入 CWMP 下行：显式 Content-Length，可选 Connection: close（避免部分 CPE 在 keep-alive 上卡住不发下一 POST）。
func writeCwmpXMLResponse(c *gin.Context, sid string, resp []byte, closeConn bool) {
	c.SetCookie(session.CookieSessionName, sid, 86400*7, "/", "", false, true)
	h := c.Writer.Header()
	h.Set("Content-Type", "text/xml; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(len(resp)))
	if closeConn {
		h.Set("Connection", "close")
	} else {
		h.Set("Connection", "keep-alive")
	}
	c.Writer.WriteHeader(http.StatusOK)
	if _, err := c.Writer.Write(resp); err != nil {
		logger.Warnf("traceId %s cwmp write response err: %v", logger.GetTraceId(c.Request.Context()), err)
	}
}

func logCWMPBody(c *gin.Context, body []byte) {
	s := string(body)
	if len(s) > cwmpLogBodyMax {
		s = s[:cwmpLogBodyMax] + "...(truncated)"
	}
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	logger.Infof("traceId %s cwmp req len=%d body=%s", logger.GetTraceId(c.Request.Context()), len(body), s)
}
