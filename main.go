package main

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"tr069-acs-server/configs"
	"tr069-acs-server/internal/api/router"
	"tr069-acs-server/internal/cwmp"
	"tr069-acs-server/internal/handler"
	logger "tr069-acs-server/internal/log"
	"tr069-acs-server/internal/session"

	"github.com/gin-gonic/gin"
	"github.com/spf13/cobra"
)

// rootCmd 为 Cobra 根命令：加载配置并启动 HTTP(S) ACS。
var rootCmd = &cobra.Command{
	Use:   "tr069-acs-server",
	Short: "TR-069 ACS (CWMP over HTTP)",
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		logger.InitLogger()
		configPath := "./configs/config.json"
		_ = configs.InitConfig(configPath)
		applyTLSFlagIfChanged(cmd)
		applyCwmpPathFlagIfChanged(cmd)
		configs.FinalizeHTTPPorts()
		applyPortFlagsIfChanged(cmd)
		reconcileCWMPPortWithTLS(cmd)
		wd, _ := os.Getwd()
		cfgAbs, _ := filepath.Abs(configPath)
		logger.Infof("configs host=%s cwmpPath=%s cwmpPort=%d apiPort=%d tls=%v",
			configs.GlobalConfig.Host,
			configs.GlobalConfig.CwmpPath,
			configs.GlobalConfig.HttpServerConfig.HttpPort,
			configs.GlobalConfig.HttpServerConfig.ApiHttpPort,
			configs.GlobalConfig.AcsTlsConfig.UseTls,
		)
		logger.Infof("startup cwd=%s configFile=%s", wd, cfgAbs)
	},
	Run: func(cmd *cobra.Command, args []string) {
		startServer()
	},
}

func init() {
	rootCmd.Flags().IntP("http-port", "H", 0, "CWMP listen port; 0=use config (default plaintext 8000, TLS 443 if httpPort omitted)")
	rootCmd.Flags().IntP("api-http-port", "A", 0, "northbound API listen port; 0=use config (default 8083)")
	rootCmd.Flags().StringP("cwmp-path", "a", "/", "CWMP HTTP path (default /, no URL suffix; overrides cwmpPath)")
	rootCmd.Flags().BoolP("use-tls", "t", false, "enable HTTPS for CWMP listener (overrides acsTlsConfig.useTls)")
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		return
	}
}

// applyCwmpPathFlagIfChanged 仅在传入 -a/--cwmp-path 时覆盖配置中的 cwmpPath。
func applyCwmpPathFlagIfChanged(cmd *cobra.Command) {
	if f := cmd.Flags().Lookup("cwmp-path"); f != nil && f.Changed {
		v, _ := cmd.Flags().GetString("cwmp-path")
		if v != "" {
			configs.GlobalConfig.CwmpPath = v
		}
	}
}

// applyTLSFlagIfChanged 仅在传入 -t/--use-tls 时覆盖配置文件中的 useTls（未传则沿用配置）。
func applyTLSFlagIfChanged(cmd *cobra.Command) {
	if f := cmd.Flags().Lookup("use-tls"); f != nil && f.Changed {
		v, _ := cmd.Flags().GetBool("use-tls")
		configs.GlobalConfig.AcsTlsConfig.UseTls = v
	}
}

// reconcileCWMPPortWithTLS 启用 TLS 且 CWMP 仍为明文默认端口 8000、且未显式 -H 时，切换为默认 443。
func reconcileCWMPPortWithTLS(cmd *cobra.Command) {
	if !configs.GlobalConfig.AcsTlsConfig.UseTls {
		return
	}
	if f := cmd.Flags().Lookup("http-port"); f != nil && f.Changed {
		return
	}
	if configs.GlobalConfig.HttpServerConfig.HttpPort == configs.DefaultCWMPPortPlaintext {
		configs.GlobalConfig.HttpServerConfig.HttpPort = configs.DefaultCWMPPortTLS
	}
}

// applyPortFlagsIfChanged 仅在命令行显式传入 -H/-A 时覆盖配置中的 CWMP/API 端口。
func applyPortFlagsIfChanged(cmd *cobra.Command) {
	if f := cmd.Flags().Lookup("http-port"); f != nil && f.Changed {
		v, _ := cmd.Flags().GetInt("http-port")
		if v > 0 && v <= 65535 {
			configs.GlobalConfig.HttpServerConfig.HttpPort = int32(v)
		}
	}
	if f := cmd.Flags().Lookup("api-http-port"); f != nil && f.Changed {
		v, _ := cmd.Flags().GetInt("api-http-port")
		if v > 0 && v <= 65535 {
			configs.GlobalConfig.HttpServerConfig.ApiHttpPort = int32(v)
		}
	}
}

// startServer 启动 CWMP 与北向 /api；两端口相同时合并为单一 Gin 监听。
func startServer() {
	reg := session.NewRegistry()
	waiter := session.NewSyncWaitRegistry()
	proc := cwmp.NewProcessor(reg, waiter)
	cwmpH := handler.NewCwmpHTTPHandler(proc)
	ctl := handler.NewControlHandler(reg, waiter)

	host := configs.GlobalConfig.Host
	cwmpPort := configs.GlobalConfig.HttpServerConfig.HttpPort
	apiPort := configs.GlobalConfig.HttpServerConfig.ApiHttpPort

	if apiPort == cwmpPort {
		runCombinedServer(host, cwmpPort, cwmpH, ctl)
		return
	}

	cwmpEngine := gin.New()
	router.RegisterCwmpRoute(cwmpEngine, configs.GlobalConfig.CwmpPath, cwmpH)
	cwmpAddr := fmt.Sprintf("%s:%d", host, cwmpPort)
	cwmpSrv := newHTTPServer(cwmpEngine, cwmpAddr, true, configs.CWMPIdleTimeout())

	apiEngine := gin.New()
	router.RegisterApiRouter(apiEngine.Group("/api"), ctl)
	apiAddr := fmt.Sprintf("%s:%d", host, apiPort)
	apiIdle := time.Duration(configs.GlobalConfig.HttpServerConfig.IdleTimeout) * time.Second
	apiSrv := newHTTPServer(apiEngine, apiAddr, false, apiIdle)

	scheme := "http"
	if configs.GlobalConfig.AcsTlsConfig.UseTls {
		scheme = "https"
	}
	logger.Infof("CWMP %s://%s%s (TLS=%v)", scheme, cwmpAddr, configs.GlobalConfig.CwmpPath,
		configs.GlobalConfig.AcsTlsConfig.UseTls)
	logger.Infof("northbound API http://%s/api/*", apiAddr)

	errCh := make(chan error, 2)
	go func() { errCh <- listenCWMP(cwmpSrv) }()
	go func() { errCh <- apiSrv.ListenAndServe() }()
	err := <-errCh
	if err != nil && err != http.ErrServerClosed {
		logger.Fatalf("http server: %v", err)
	}
}

// runCombinedServer 在单端口上同时提供 CWMP 与 /api。
func runCombinedServer(host string, port int32, cwmpH *handler.CwmpHTTPHandler, ctl *handler.ControlHandler) {
	engine := gin.New()
	router.RegisterCwmpRoute(engine, configs.GlobalConfig.CwmpPath, cwmpH)
	router.RegisterApiRouter(engine.Group("/api"), ctl)
	addr := fmt.Sprintf("%s:%d", host, port)
	srv := newHTTPServer(engine, addr, true, configs.CWMPIdleTimeout())
	scheme := "http"
	if configs.GlobalConfig.AcsTlsConfig.UseTls {
		scheme = "https"
	}
	logger.Infof("combined listener %s://%s cwmp=%s and /api (TLS=%v)",
		scheme, addr, configs.GlobalConfig.CwmpPath, configs.GlobalConfig.AcsTlsConfig.UseTls)
	var err error
	if configs.GlobalConfig.AcsTlsConfig.UseTls {
		err = srv.ListenAndServeTLS(
			configs.GlobalConfig.AcsTlsConfig.CertFilePath,
			configs.GlobalConfig.AcsTlsConfig.KeyFilePath,
		)
	} else {
		err = srv.ListenAndServe()
	}
	if err != nil && err != http.ErrServerClosed {
		logger.Fatalf("http server: %v", err)
	}
}

// listenCWMP 启动 CWMP 侧监听（是否 TLS 由 acsTlsConfig 决定）。
func listenCWMP(srv *http.Server) error {
	if configs.GlobalConfig.AcsTlsConfig.UseTls {
		return srv.ListenAndServeTLS(
			configs.GlobalConfig.AcsTlsConfig.CertFilePath,
			configs.GlobalConfig.AcsTlsConfig.KeyFilePath,
		)
	}
	return srv.ListenAndServe()
}

// newHTTPServer 构造 http.Server；applyTLS 为 true 时设置 TLSConfig。idleTimeout 为 keep-alive 空闲上限（CWMP 宜使用较长值）。
func newHTTPServer(h http.Handler, addr string, applyTLS bool, idleTimeout time.Duration) *http.Server {
	srv := &http.Server{
		Addr:        addr,
		Handler:     h,
		IdleTimeout: idleTimeout,
	}
	if applyTLS {
		srv.TLSConfig = buildTLSConfigIfNeeded()
	}
	return srv
}

// buildTLSConfigIfNeeded 在启用 TLS 时返回最小 TLS 1.2 配置（客户端校验策略来自配置）。
func buildTLSConfigIfNeeded() *tls.Config {
	if !configs.GlobalConfig.AcsTlsConfig.UseTls {
		return nil
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		ClientAuth: configs.GlobalConfig.AcsTlsConfig.ClientAuth,
	}
}
