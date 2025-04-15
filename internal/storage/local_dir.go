package storage

import (
	"context"
	"go.uber.org/zap"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/internal/fsx"
	"golang.hedera.com/solo-cheetah/internal/logx"
	"os"
	"path/filepath"
)

type localDirectoryHandler struct {
	id          string
	config      config.LocalDirConfig
	retryConfig config.RetryConfig
}

func (d *localDirectoryHandler) Type() string {
	return TypeLocalDir
}

func (d *localDirectoryHandler) Info() string {
	return d.id
}

func (d *localDirectoryHandler) Put(ctx context.Context, item core.ScannerResult, stored chan<- core.StorageResult) {
	logx.As().Named(logx.Storage).Debug("Copying file to a local directory",
		zap.String("path", item.Path),
		zap.String("type", d.Type()),
		zap.String("uploader", d.Info()))

	var err error
	if !fsx.PathExists(d.config.Path) {
		err = os.MkdirAll(d.config.Path, d.config.Mode)
	}

	dest := filepath.Join(d.config.Path, filepath.Base(item.Path))
	if err == nil {
		err = fsx.Copy(item.Path, dest, d.config.Mode)
	}

	result := core.StorageResult{
		Error:    err,
		Src:      item.Path,
		Dest:     dest,
		Uploader: d.Info(),
		Type:     d.Type(),
	}

	select {
	case stored <- result:
	case <-ctx.Done():
		return
	}
}

func NewLocalDir(id string, config config.LocalDirConfig, retryConfig config.RetryConfig) (core.Storage, error) {
	return &localDirectoryHandler{id: id, config: config, retryConfig: retryConfig}, nil
}
