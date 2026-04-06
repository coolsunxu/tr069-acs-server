package configs

import (
	logger "tr069-acs-server/internal/log"

	"github.com/spf13/viper"
)

// InitConfig 尝试从 configPath 读取 JSON 并合并到 GlobalConfig。
// 文件不存在、无法读取或 JSON 无法解析时，记录 Warn 并使用 newDefaultGlobalConfig()，不返回错误（进程不应因此退出）。
//
// 参数:
//   - configPath: 配置文件路径，例如 ./configs/config.json
//
// 返回值:
//   - 恒为 nil（保留返回值便于调用方未来扩展）。
func InitConfig(configPath string) error {
	cfg := newDefaultGlobalConfig()
	viper.Reset()
	viper.SetConfigFile(configPath)
	viper.SetConfigType("json")
	if err := viper.ReadInConfig(); err != nil {
		logger.Warnf("load config file %s: %v — using built-in defaults", configPath, err)
		GlobalConfig = newDefaultGlobalConfig()
		EnsureCwmpConfig()
		EnsureApiConfig()
		return nil
	}
	if err := viper.Unmarshal(&cfg); err != nil {
		logger.Warnf("parse config file %s: %v — using built-in defaults", configPath, err)
		GlobalConfig = newDefaultGlobalConfig()
		EnsureCwmpConfig()
		EnsureApiConfig()
		return nil
	}
	GlobalConfig = cfg
	EnsureCwmpConfig()
	EnsureApiConfig()
	return nil
}
