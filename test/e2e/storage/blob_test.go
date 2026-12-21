package storage

import (
	"context"
	"os"
	"path"
	"testing"

	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"
	_ "gocloud.dev/blob/azureblob"
	_ "gocloud.dev/blob/gcsblob"
	_ "gocloud.dev/blob/s3blob"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/internal/storage"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
)

// TestBlob_Put tests blob upload and verification using gocloud.dev/blob.
//
// Uses BLOB_URL env var (defaults to local MinIO). For cloud providers:
//
//	GCS:   BLOB_URL="gs://solo-cheetah-blob-test" go test -v -run TestBlob_Put ./test/e2e/storage/
//	AWS:   BLOB_URL="s3://solo-cheetah-blob-test?region=us-east-1" go test -v -run TestBlob_Put ./test/e2e/storage/
//	Azure: BLOB_URL="azblob://solo-cheetah-blob-test" go test -v -run TestBlob_Put ./test/e2e/storage/
func TestBlob_Put(t *testing.T) {
	blobURL := os.Getenv("BLOB_URL")
	if blobURL == "" {
		blobURL = "s3://cheetah?region=us-east-1&endpoint=http://localhost:9000&use_path_style=true&disable_https=true"
	}

	dataDir := "../../data"
	filesDir := path.Join(dataDir, "tmp")
	require.NoError(t, os.MkdirAll(filesDir, 0755))

	prefix := "blob/e2e-test"
	blobCfg := config.BlobConfig{
		Enabled: true,
		URL:     blobURL,
		Prefix:  prefix,
	}

	handler, err := storage.NewBlob(context.Background(), "blob-1", blobCfg, filesDir)
	require.NoError(t, err)

	err = handler.Initialize(context.Background(), 1)
	require.NoError(t, err)

	// Create test files
	file1 := path.Join(filesDir, "blob_file1.mf")
	file2 := path.Join(filesDir, "blob_file1.txt")
	for _, f := range []string{file1, file2} {
		require.NoError(t, os.WriteFile(f, []byte("blob e2e test content"), 0644))
	}
	defer func() {
		fsx.RemoveFile(file1)
		fsx.RemoveFile(file2)
	}()

	// Upload
	files := []string{file1, file2}
	marker := core.ScannerResult{Path: file1}

	stored := make(chan core.StorageResult)
	go func() {
		defer close(stored)
		handler.Put(context.Background(), marker, asCandidates(files), stored)
	}()

	for result := range stored {
		require.NoError(t, result.Error)
	}

	// Verify using gocloud.dev/blob directly
	bucket, err := blob.OpenBucket(context.Background(), blobURL)
	require.NoError(t, err)
	defer bucket.Close()

	for _, file := range files {
		_, name, ext := fsx.SplitFilePath(file)
		key := prefix + "/" + name + ext

		exists, err := bucket.Exists(context.Background(), key)
		require.NoError(t, err)
		require.True(t, exists, "expected %s to exist in bucket", key)

		err = bucket.Delete(context.Background(), key)
		require.NoError(t, err)
	}
}
