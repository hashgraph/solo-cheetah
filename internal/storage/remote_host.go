package storage

import (
	"context"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
)

type remoteHostHandler struct {
	id          string
	config      config.RemoteHostConfig
	retryConfig config.RetryConfig
}

func (r *remoteHostHandler) Type() string {
	return TypeRemoteHost
}

func (r *remoteHostHandler) Info() string {
	return r.id
}

func (r *remoteHostHandler) Put(ctx context.Context, item core.ScannerResult, stored chan<- core.StorageResult) {
	panic("implement me")
}

func NewRemoteHost(id string, config config.RemoteHostConfig, retryConfig config.RetryConfig) (core.Storage, error) {
	panic("remote-host support is not implemented yet")
}
