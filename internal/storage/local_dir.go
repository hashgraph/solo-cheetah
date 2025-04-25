package storage

import (
	"context"
	"fmt"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/internal/fsx"
	"golang.hedera.com/solo-cheetah/internal/logx"
	"os"
	"path/filepath"
)

type localDirectoryHandler struct {
	*handler
	dirConfig   config.LocalDirConfig
	retryConfig config.RetryConfig
}

func (d *localDirectoryHandler) ensureDirExists(ctx context.Context) error {
	if _, exists := fsx.PathExists(d.dirConfig.Path); exists {
		logx.As().Debug().
			Str("storage_type", d.Type()).
			Str("path", d.dirConfig.Path).
			Msg("Directory exists and already checked")
		return nil
	}

	logx.As().Info().
		Str("storage_type", d.Type()).
		Str("path", d.dirConfig.Path).
		Msg("Creating directory")

	if err := os.MkdirAll(d.dirConfig.Path, d.dirConfig.Mode); err != nil {
		return err
	}

	return nil
}

func (d *localDirectoryHandler) syncWithDir(ctx context.Context, src string, dest string) (*core.UploadInfo, error) {
	var err error
	var localChecksum string
	var remoteChecksum string

	info, exists := fsx.PathExists(src)
	if !exists {
		return nil, fmt.Errorf("failed to get source file info: %w", err)
	}

	localChecksum, err = fsx.FileMD5(src)
	if err != nil {
		return nil, err
	}

	destPath := filepath.Join(d.dirConfig.Path, dest)
	if destInfo, exists := fsx.PathExists(destPath); exists {
		remoteChecksum, err = fsx.FileMD5(src)
		if err != nil {
			return nil, fmt.Errorf("failed to calculate remote checksum: %w", err)
		}

		if localChecksum == remoteChecksum {
			logx.As().Info().
				Str("src", src).
				Str("dest", destPath).
				Str("md5", remoteChecksum).
				Str("storage_type", d.Type()).
				Msg(fmt.Sprintf("File already exists in %s, skipping copying to local dir", d.Type()))

			return d.prepareUploadInfo(src, destPath, remoteChecksum, destInfo)
		}
	}

	logx.As().Info().
		Str("src", src).
		Str("dest", destPath).
		Str("Checksum", localChecksum).
		Str("storage_type", d.Type()).
		Str("dir", d.dirConfig.Path).
		Msg("Copying file to the local directory")

	if err = fsx.Copy(src, destPath, d.dirConfig.Mode); err != nil {
		return nil, err
	}

	logx.As().Info().
		Str("src", src).
		Str("dest", destPath).
		Str("Checksum", localChecksum).
		Str("storage_type", d.Type()).
		Str("dir", d.dirConfig.Path).
		Msg("File copied to the local directory")

	return d.prepareUploadInfo(src, destPath, localChecksum, info)
}

func (d *localDirectoryHandler) prepareUploadInfo(src string, dest string, checksum string, info os.FileInfo) (*core.UploadInfo, error) {
	return &core.UploadInfo{
		Src:          src,
		Dest:         dest,
		ChecksumType: "md5",
		Checksum:     checksum,
		Size:         info.Size(),
		LastModified: info.ModTime(),
	}, nil

}

func NewLocalDir(id string, config config.LocalDirConfig, retryConfig config.RetryConfig, fileExtensions []string) (core.Storage, error) {
	l := &localDirectoryHandler{
		handler: &handler{
			id:             id,
			storageType:    TypeLocalDir,
			fileExtensions: fileExtensions,
		},
		dirConfig:   config,
		retryConfig: retryConfig,
	}

	// Initialize the handler functions
	l.handler.preSync = l.ensureDirExists
	l.handler.syncFile = l.syncWithDir

	return l, nil
}
