package configs

import (
	"crypto/tls"
	"time"
)

const (
	// DefaultCWMPPortPlaintext CWMP 明文 HTTP 默认监听端口。
	DefaultCWMPPortPlaintext int32 = 8000
	// DefaultCWMPPortTLS CWMP HTTPS 默认监听端口。
	DefaultCWMPPortTLS int32 = 443
	// DefaultApiHTTPPort 北向命令 API 默认监听端口（与 CWMP 分离）。
	DefaultApiHTTPPort int32 = 8083
	// DefaultMaxSyncWaitSec 北向同步等待 waitTimeoutSec 的配置上限默认值（秒）。
	DefaultMaxSyncWaitSec int32 = 120
	// DefaultInformResponseMaxEnvelopes 下行 InformResponse 中 MaxEnvelopes 的默认值（TR-069：ACS 单次可接收的 CPE 上行报文条数）。
	DefaultInformResponseMaxEnvelopes int32 = 1
)

// GlobalConfig 全局运行时配置：init 时取内置默认；InitConfig 成功时由配置文件覆盖。
var GlobalConfig BaseConfig

// newDefaultGlobalConfig 返回与仓库 configs/config.json 一致的内置默认配置（各指针字段均非 nil）。
// 若修改默认行为，请同步更新 configs/config.json，避免文档与示例偏离。
func newDefaultGlobalConfig() BaseConfig {
	return BaseConfig{
		Host:     "0.0.0.0",
		CwmpPath: "/",
		HttpServerConfig: &HttpServerConfig{
			HttpPort:    DefaultCWMPPortPlaintext,
			ApiHttpPort: DefaultApiHTTPPort,
			IdleTimeout: 60,
		},
		AcsTlsConfig: &AcsTlsConfig{
			UseTls:       false,
			CertFilePath: "./CertWork/server.crt",
			KeyFilePath:  "./CertWork/server.key",
			CaFilePath:   "./CertWork/ca.crt",
			ClientAuth:   tls.NoClientCert,
		},
		Cwmp: &CwmpConfig{
			InformResponseMaxEnvelopes:      DefaultInformResponseMaxEnvelopes,
			EmptyPostSendGetRPCMethods:      false,
			IdleTimeoutSec:                  0,
			CloseConnectionAfterRpcResponse: false,
			ClientIpSessionFallback:         true,
			EmptyPostIdleRespondNoContent:   true,
		},
		Api: &ApiConfig{MaxSyncWaitSec: DefaultMaxSyncWaitSec},
	}
}

func init() {
	GlobalConfig = newDefaultGlobalConfig()
}

// BaseConfig 描述 ACS HTTP 服务、CWMP 路径与 TLS 相关参数。
type BaseConfig struct {
	Host     string `mapstructure:"host"`
	// CwmpPath 为 CPE POST 的 URL 路径，默认 "/"（无 /cwmp 后缀）；兼容旧设备可设为 "/cwmp"。
	CwmpPath         string            `mapstructure:"cwmpPath"`
	HttpServerConfig *HttpServerConfig `mapstructure:"httpServerConfig"`
	AcsTlsConfig     *AcsTlsConfig     `mapstructure:"acsTlsConfig"`
	// Cwmp 为 CWMP 会话相关可选行为（空 POST、空闲超时等）。
	Cwmp *CwmpConfig `mapstructure:"cwmp"`
	// Api 为北向 HTTP API 相关限制（如同步等待上限）。
	Api *ApiConfig `mapstructure:"api"`
}

// ApiConfig 控制北向管理 API 的行为边界。
type ApiConfig struct {
	// MaxSyncWaitSec 为 waitTimeoutSec 可生效的最大秒数；请求超过此值时截断到此上限，防止长时间占满 goroutine。
	MaxSyncWaitSec int32 `mapstructure:"maxSyncWaitSec"`
}

// CwmpConfig 控制 CWMP 与部分 CPE 兼容性行为。
type CwmpConfig struct {
	// EmptyPostSendGetRPCMethods 为 true 时，Inform 后 CPE 空 POST 回复 GetRPCMethods；默认 false（回空 SOAP），
	// 因部分 CPE 对首条空 POST 上的 GetRPCMethods 不响应，导致长时间无业务报文直至连接被空闲超时关闭。
	EmptyPostSendGetRPCMethods bool `mapstructure:"emptyPostSendGetRPCMethods"`
	// EmptyPostIdleRespondNoContent 为 true 时，在本应下行「仅空 Body 的 SOAP Envelope」且无 Connection fault 的场景下，改为 HTTP 204 且无响应体（与 FreeACS 对 Empty 决策返回 NO_CONTENT 接近），
	// 便于 genieacs-sim 等将响应视为无 XML 并结束本会话、等待周期 Inform，避免 200+空 SOAP 触发的紧循环空 POST。部分实体 CPE 可能要求始终收到 SOAP，默认 false；联调模拟器建议 true。
	EmptyPostIdleRespondNoContent bool `mapstructure:"emptyPostIdleRespondNoContent"`
	// InformResponseMaxEnvelopes 写入 InformResponse.MaxEnvelopes：ACS 在单次 CPE HTTP 请求中最多可接收的 CWMP 报文条数（与 Inform 中 CPE 声明的 MaxEnvelopes 语义不同）。未配置或小于 1 时按 DefaultInformResponseMaxEnvelopes。
	InformResponseMaxEnvelopes int32 `mapstructure:"informResponseMaxEnvelopes"`
	// IdleTimeoutSec CWMP HTTP 连接在 keep-alive 下的空闲超时（秒）。0 表示使用内置长超时（24h），避免与通用 httpServerConfig.idleTimeout（如 60）混用导致会话过早 FIN。
	IdleTimeoutSec int32 `mapstructure:"idleTimeoutSec"`
	// CloseConnectionAfterRpcResponse 为 true 时，若响应内含 ACS 下发的 RPC（如 GetParameterValues），则回复 Connection: close，
	// 促使部分嵌入式 CPE 在新连接上继续发 GetParameterValuesResponse（默认 false，单机排障可改为 true）。
	CloseConnectionAfterRpcResponse bool `mapstructure:"closeConnectionAfterRpcResponse"`
	// ClientIpSessionFallback 为 true 且请求无 Cookie、HTTP body 为空时，按客户端 IP 复用 BindCWMPClientIP 登记的会话（NAT 下多 CPE 勿开）。
	ClientIpSessionFallback bool `mapstructure:"clientIpSessionFallback"`
}

// AcsTlsConfig 与设备侧 HTTPS 监听相关的证书与客户端校验策略。
type AcsTlsConfig struct {
	UseTls       bool               `mapstructure:"useTls"`
	CertFilePath string             `mapstructure:"certFilePath"`
	KeyFilePath  string             `mapstructure:"keyFilePath"`
	CaFilePath   string             `mapstructure:"caFilePath"`
	ClientAuth   tls.ClientAuthType `mapstructure:"clientAuth"`
}

// HttpServerConfig 描述 CWMP 与北向 API 的监听端口及空闲超时（秒）。
// HttpPort 为 CPE 侧 CWMP；ApiHttpPort 为北向 /api；二者相等时进程内合并为单一监听。
type HttpServerConfig struct {
	HttpPort    int32 `mapstructure:"httpPort"`
	ApiHttpPort int32 `mapstructure:"apiHttpPort"`
	IdleTimeout int32 `mapstructure:"idleTimeout"`
}

// FinalizeHTTPPorts 在配置加载后补齐端口：httpPort 为 0 时按是否 TLS 取 8000 或 443；apiHttpPort 为 0 时取 8083。
func FinalizeHTTPPorts() {
	if GlobalConfig.HttpServerConfig == nil {
		return
	}
	h := GlobalConfig.HttpServerConfig
	if h.HttpPort == 0 {
		if GlobalConfig.AcsTlsConfig != nil && GlobalConfig.AcsTlsConfig.UseTls {
			h.HttpPort = DefaultCWMPPortTLS
		} else {
			h.HttpPort = DefaultCWMPPortPlaintext
		}
	}
	if h.ApiHttpPort == 0 {
		h.ApiHttpPort = DefaultApiHTTPPort
	}
}

// EnsureCwmpConfig 保证 GlobalConfig.Cwmp 非 nil（配置文件未写 cwmp 节时）。
func EnsureCwmpConfig() {
	if GlobalConfig.Cwmp == nil {
		GlobalConfig.Cwmp = &CwmpConfig{}
	}
}

// EnsureApiConfig 保证 GlobalConfig.Api 非 nil，并补齐默认 maxSyncWaitSec。
func EnsureApiConfig() {
	if GlobalConfig.Api == nil {
		GlobalConfig.Api = &ApiConfig{MaxSyncWaitSec: DefaultMaxSyncWaitSec}
		return
	}
	if GlobalConfig.Api.MaxSyncWaitSec <= 0 {
		GlobalConfig.Api.MaxSyncWaitSec = DefaultMaxSyncWaitSec
	}
}

// MaxSyncWaitSec 返回北向同步等待允许的最大秒数（配置 api.maxSyncWaitSec，缺省 120）。
func MaxSyncWaitSec() int32 {
	EnsureApiConfig()
	return GlobalConfig.Api.MaxSyncWaitSec
}

// CWMPIdleTimeout 返回 CWMP 监听使用的 http.Server IdleTimeout。
func CWMPIdleTimeout() time.Duration {
	EnsureCwmpConfig()
	sec := GlobalConfig.Cwmp.IdleTimeoutSec
	if sec <= 0 {
		return 24 * time.Hour
	}
	return time.Duration(sec) * time.Second
}

// EmptyPostSendGetRPCMethods 是否对 Inform 后的空 POST 回复 GetRPCMethods。
func EmptyPostSendGetRPCMethods() bool {
	EnsureCwmpConfig()
	return GlobalConfig.Cwmp.EmptyPostSendGetRPCMethods
}

// EmptyPostIdleRespondNoContent 是否在「空闲且无下行 RPC」时用 HTTP 204 代替空 SOAP Envelope。
func EmptyPostIdleRespondNoContent() bool {
	EnsureCwmpConfig()
	return GlobalConfig.Cwmp.EmptyPostIdleRespondNoContent
}

// InformResponseMaxEnvelopes 返回下行 InformResponse 中应携带的 MaxEnvelopes（ACS 侧容量，至少为 1）。
func InformResponseMaxEnvelopes() int32 {
	EnsureCwmpConfig()
	v := GlobalConfig.Cwmp.InformResponseMaxEnvelopes
	if v < 1 {
		return DefaultInformResponseMaxEnvelopes
	}
	return v
}

// CloseConnectionAfterRpcResponse 是否在含下行 RPC 的 CWMP 响应上使用 Connection: close。
func CloseConnectionAfterRpcResponse() bool {
	EnsureCwmpConfig()
	return GlobalConfig.Cwmp.CloseConnectionAfterRpcResponse
}

// ClientIpSessionFallback 是否在无 Cookie 的空 POST 上按客户端 IP 回退会话。
func ClientIpSessionFallback() bool {
	EnsureCwmpConfig()
	return GlobalConfig.Cwmp.ClientIpSessionFallback
}

