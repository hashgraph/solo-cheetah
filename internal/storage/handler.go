package storage

import (
	"context"
	"errors"
	"fmt"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/internal/fsx"
	"golang.hedera.com/solo-cheetah/internal/logx"
	"sync"
)

type handler struct {
	id string

	storageType string

	fileExtensions []string

	// pathPrefix is the prefix for the destination path
	pathPrefix string

	// preSync is a function that checks if the destination path is valid
	preSync func(ctx context.Context) error

	// syncFile is a function that synchronizes the file to the storage
	syncFile func(ctx context.Context, src string, dest string) (*core.UploadInfo, error)
}

func (u *handler) Info() string {
	return u.id
}

func (u *handler) Type() string {
	return u.storageType
}

func (u *handler) Put(ctx context.Context, marker core.ScannerResult, stored chan<- core.StorageResult) {
	log := logx.As().With().
		Str("marker", marker.Path).
		Str("storage_type", u.Type()).
		Str("handler", u.Info()).
		Logger()

	log.Debug().Str("storage_type", u.Type()).Msg("Uploading candidate file")

	_, err := u.runParallel(ctx, marker.Path, u.fileExtensions)
	result := core.StorageResult{Error: err, Src: marker.Path, Handler: u.Info(), Type: u.Type()}

	select {
	case stored <- result:
		if err == nil {
			log.Debug().Str("storage_type", u.Type()).Msg("Successfully uploaded to storage")
		} else {
			log.Error().Err(err).Str("storage_type", u.Type()).Msg("Failed to upload to storage")
		}
	case <-ctx.Done():
		log.Warn().Str("storage_type", u.Type()).Msg("Context canceled while uploading storage")
	}
}

func (u *handler) runParallel(ctx context.Context, markerFile string, candidateExtensions []string) ([]*core.UploadInfo, error) {
	if markerFile == "" || len(candidateExtensions) == 0 {
		return nil, errors.New("invalid marker file or candidate extensions")
	}

	if err := u.preSync(ctx); err != nil {
		return nil, err
	}

	dir, fileName, _ := fsx.SplitFilePath(markerFile)
	var results []*core.UploadInfo
	var mu sync.Mutex
	var wg sync.WaitGroup
	errChan := make(chan error, len(candidateExtensions))

	for _, ext := range candidateExtensions {
		wg.Add(1)
		go func(ext string) {
			defer wg.Done()
			src := fsx.CombineFilePath(dir, fileName, ext)
			dest := fsx.CombineFilePath(u.pathPrefix, fileName, ext)
			result, err := u.syncFile(ctx, src, dest)
			if err != nil {
				errChan <- fmt.Errorf("failed to upload file %s: %w", src, err)
				return
			}

			mu.Lock()
			results = append(results, result)
			mu.Unlock()
		}(ext)
	}

	wg.Wait()
	close(errChan)

	if len(errChan) > 0 {
		return nil, <-errChan
	}

	return results, nil
}
