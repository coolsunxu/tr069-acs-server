package router

import (
	"tr069-acs-server/internal/api/middleware"
	"tr069-acs-server/internal/handler"

	"github.com/gin-gonic/gin"
)

// RegisterCwmpRoute 注册 CWMP 设备侧路径（不使用 AccessLogger，避免大 XML 重复刷日志）。
// cwmpPath 为空时默认为根路径 "/"，即 ACS URL 无额外后缀（如 https://host:443/）。
func RegisterCwmpRoute(engine *gin.Engine, cwmpPath string, h *handler.CwmpHTTPHandler) {
	if cwmpPath == "" {
		cwmpPath = "/"
	}
	g := engine.Group("")
	g.Use(middleware.Trace)
	g.POST(cwmpPath, h.HandlePOST)
}

// RegisterApiRouter 注册北向管理 API。
func RegisterApiRouter(g *gin.RouterGroup, ctl *handler.ControlHandler) {
	g.Use(middleware.Trace)
	g.Use(middleware.RecoverMiddleware)
	g.Use(middleware.AccessLogger)
	g.POST("/device/enqueue", ctl.Enqueue)
	g.POST("/device/parameters/query-tree", ctl.QueryParametersTree)
}
