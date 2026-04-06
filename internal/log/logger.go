package logger

import (
	"context"
	"os"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

var logger *zap.SugaredLogger

// InitLogger 初始化全局 zap SugaredLogger，输出 JSON 到标准输出。
func InitLogger() {
	encoderCfg := zapcore.EncoderConfig{
		TimeKey:        "ts",
		LevelKey:       "level",
		NameKey:        "logger",
		CallerKey:      "caller",
		FunctionKey:    zapcore.OmitKey,
		MessageKey:     "msg",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.LowercaseLevelEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
		EncodeTime: func(t time.Time, enc zapcore.PrimitiveArrayEncoder) {
			enc.AppendString(t.Format("2006-01-02 15:04:05"))
		},
	}
	core := zapcore.NewCore(
		zapcore.NewJSONEncoder(encoderCfg),
		zapcore.AddSync(os.Stdout),
		zapcore.DebugLevel,
	)
	log := zap.New(core, zap.AddCaller())
	logger = log.Sugar()
}

// Sync 将缓冲日志刷出，进程退出前宜调用一次。
func Sync() {
	_ = logger.Sync()
}

// Debugf 以 printf 风格输出 Debug 日志。
func Debugf(format string, args ...interface{}) { logger.Debugf(format, args...) }

// Infof 以 printf 风格输出 Info 日志。
func Infof(format string, args ...interface{}) { logger.Infof(format, args...) }

// Warnf 以 printf 风格输出 Warn 日志。
func Warnf(format string, args ...interface{}) { logger.Warnf(format, args...) }

// Errorf 以 printf 风格输出 Error 日志。
func Errorf(format string, args ...interface{}) { logger.Errorf(format, args...) }

// Fatalf 以 printf 风格输出 Fatal 日志并退出进程。
func Fatalf(format string, args ...interface{}) { logger.Fatalf(format, args...) }

// Warn 以 println 风格输出 Warn 日志。
func Warn(args ...interface{}) { logger.Warn(args...) }

// Info 以 println 风格输出 Info 日志。
func Info(args ...interface{}) { logger.Info(args...) }

// Fatal 以 println 风格输出 Fatal 日志并退出进程。
func Fatal(args ...interface{}) { logger.Fatal(args...) }

// GetTraceId 从 context 中读取 trace_id，不存在则返回空字符串。
func GetTraceId(ctx context.Context) string {
	traceId, ok := ctx.Value("trace_id").(string)
	if ok {
		return traceId
	}
	return ""
}
