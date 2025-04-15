package logx

import (
	"fmt"
	"golang.hedera.com/solo-cheetah/internal/config"
	"os"
	"strings"
	"time"
)
import "go.uber.org/zap"
import "go.uber.org/zap/zapcore"

var logger *zap.Logger
var startTime time.Time
var pid = os.Getpid()

const (
	Upload    string = "upload"
	Scanner   string = "scanner"
	Processor string = "processor"
	Storage   string = "storage"
)

func Initialize() error {
	return InitializeWithOptions(config.Get().Log)
}

func InitializeWithOptions(cfg *config.LoggingConfig) error {
	fileEncoder := zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig())
	consoleEncoder := zapcore.NewConsoleEncoder(consoleEncoderConfig())

	if _, err := os.Stat(cfg.Path); os.IsNotExist(err) {
		err = os.Mkdir(cfg.Path, 0755)
		if err != nil {
			return err
		}
	}

	f, err := os.OpenFile(cfg.Path+"/"+cfg.FileName, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0666)
	if err != nil {
		return err
	}

	level := asLevel(cfg)
	core := zapcore.NewTee(
		zapcore.NewCore(consoleEncoder, zapcore.AddSync(os.Stdout), level),
		zapcore.NewCore(fileEncoder, zapcore.AddSync(f), level),
	)

	logger = zap.New(core).With(zap.Int("pid", pid))
	zap.ReplaceGlobals(logger)

	return nil
}

func Fallback() {
	FallbackWithOptions(config.Get().Log)
}

func FallbackWithOptions(cfg *config.LoggingConfig) {
	consoleEncoder := zapcore.NewConsoleEncoder(consoleEncoderConfig())
	core := zapcore.NewCore(consoleEncoder, zapcore.AddSync(os.Stdout), asLevel(cfg))
	logger = zap.New(core).With(zap.Int("pid", pid))
	zap.ReplaceGlobals(logger)
}

func As() *zap.Logger {
	return logger
}

func consoleEncoderConfig() zapcore.EncoderConfig {
	pe := zap.NewProductionEncoderConfig()

	pe.EncodeTime = func(t time.Time, enc zapcore.PrimitiveArrayEncoder) {
		zapcore.ISO8601TimeEncoder(t.UTC(), enc)
	}

	pe.EncodeName = func(loggerName string, enc zapcore.PrimitiveArrayEncoder) {
		enc.AppendString(fmt.Sprintf("%-10s", strings.ToUpper(loggerName)))
	}

	pe.EncodeLevel = zapcore.CapitalLevelEncoder

	return pe
}

func asLevel(cfg *config.LoggingConfig) zap.AtomicLevel {
	level, err := zap.ParseAtomicLevel(cfg.Level)
	if err != nil {
		level = zap.NewAtomicLevelAt(zapcore.InfoLevel)
	}

	return level
}

func StartTimer() {
	startTime = time.Now()
}

func ExecutionTime() string {
	return time.Since(startTime).Round(time.Second).String()
}

func GetPid() int {
	return pid
}

func Flush() {
	_ = logger.Sync()
}
