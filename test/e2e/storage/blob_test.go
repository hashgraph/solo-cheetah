package storage

import (
	"context"
	"os"
	"path"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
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

// blobTestHandler reuses the MinIO client for verification since blob uses s3:// URL pointing at MinIO.
type blobTestHandler struct {
	dataDir    string
	filesDir   string
	blobConfig *config.BlobConfig
	// MinIO client for verification only
	minioClient *minio.Client
	bucketName  string
}

func (h *blobTestHandler) initMinioClient(t *testing.T) {
	client, err := minio.New("localhost:9000", &minio.Options{
		Creds:  credentials.NewStaticV4("solo-cheetah", "changeme", ""),
		Secure: false,
	})
	require.NoError(t, err)
	h.minioClient = client
}

func (h *blobTestHandler) verifyFile(t *testing.T, filePath string, cleanUp bool) {
	_, name, ext := fsx.SplitFilePath(filePath)
	objectName := fsx.CombineFilePath(h.blobConfig.Prefix, name, ext)
	attr, err := h.minioClient.StatObject(context.Background(), h.bucketName, objectName, minio.StatObjectOptions{})
	require.NoError(t, err)

	localChecksum, err := fsx.FileMD5(filePath)
	require.NoError(t, err)
	require.Equal(t, localChecksum, attr.ETag)

	if cleanUp {
		err = h.minioClient.RemoveObject(context.Background(), h.bucketName, objectName, minio.RemoveObjectOptions{})
		require.NoError(t, err)
	}
}

func (h *blobTestHandler) createMockFile(t *testing.T, filePath string) string {
	content := []byte("This is a test file for Blob integration testing.")
	if _, exists := fsx.PathExists(filePath); !exists {
		f, err := os.Create(filePath)
		require.NoError(t, err)
		_, err = f.Write(content)
		require.NoError(t, err)
		fsx.CloseFile(f)
	}
	return filePath
}

func TestBlob_Put(t *testing.T) {
	blobURL := os.Getenv("BLOB_URL")
	if blobURL == "" {
		blobURL = "s3://cheetah?region=us-east-1&endpoint=http://localhost:9000&use_path_style=true&disable_https=true"
	}

	dataDir := "../../data"
	filesDir := path.Join(dataDir, "tmp")
	require.NoError(t, os.MkdirAll(filesDir, 0755))

	blobCfg := &config.BlobConfig{
		Enabled: true,
		URL:     blobURL,
		Prefix:  "blob/e2e-test",
	}

	h := &blobTestHandler{
		dataDir:    dataDir,
		filesDir:   filesDir,
		blobConfig: blobCfg,
		bucketName: "cheetah",
	}
	h.initMinioClient(t)

	handler, err := storage.NewBlob("blob-1", *blobCfg, filesDir)
	require.NoError(t, err)

	err = handler.Initialize(context.Background(), 1)
	require.NoError(t, err)

	file1 := h.createMockFile(t, path.Join(h.filesDir, "blob_file1.mf"))
	file2 := h.createMockFile(t, path.Join(h.filesDir, "blob_file1.txt"))
	files := []string{file1, file2}
	marker := core.ScannerResult{Path: path.Join(h.filesDir, "blob_file1.mf")}

	stored := make(chan core.StorageResult)
	go func() {
		defer close(stored)
		handler.Put(context.Background(), marker, files, stored)
	}()

	for result := range stored {
		require.NoError(t, result.Error)
	}

	for _, file := range files {
		h.verifyFile(t, file, true)
		fsx.RemoveFile(file)
	}
}

// TestBlobCloud_Put tests blob upload against a real cloud bucket (GCS, S3, or Azure).
// Skipped unless BLOB_CLOUD_URL is set. Verification uses gocloud.dev/blob directly.
//
// Usage:
//
//	GCS:   BLOB_CLOUD_URL="gs://solo-cheetah-blob-test" go test -v -run TestBlobCloud_Put ./test/e2e/storage/
//	AWS:   BLOB_CLOUD_URL="s3://solo-cheetah-blob-test?region=us-east-1" go test -v -run TestBlobCloud_Put ./test/e2e/storage/
//	Azure: BLOB_CLOUD_URL="azblob://solo-cheetah-blob-test" go test -v -run TestBlobCloud_Put ./test/e2e/storage/
func TestBlobCloud_Put(t *testing.T) {
	cloudURL := os.Getenv("BLOB_CLOUD_URL")
	if cloudURL == "" {
		t.Skip("BLOB_CLOUD_URL not set, skipping cloud blob test")
	}

	dataDir := "../../data"
	filesDir := path.Join(dataDir, "tmp")
	require.NoError(t, os.MkdirAll(filesDir, 0755))

	prefix := "blob/cloud-e2e-test"
	blobCfg := &config.BlobConfig{
		Enabled: true,
		URL:     cloudURL,
		Prefix:  prefix,
	}

	handler, err := storage.NewBlob("blob-cloud", *blobCfg, filesDir)
	require.NoError(t, err)

	err = handler.Initialize(context.Background(), 1)
	require.NoError(t, err)

	// Create test files
	file1 := path.Join(filesDir, "cloud_test1.mf")
	file2 := path.Join(filesDir, "cloud_test1.txt")
	for _, f := range []string{file1, file2} {
		err := os.WriteFile(f, []byte("cloud blob e2e test content"), 0644)
		require.NoError(t, err)
	}
	defer func() {
		fsx.RemoveFile(file1)
		fsx.RemoveFile(file2)
	}()

	files := []string{file1, file2}
	marker := core.ScannerResult{Path: file1}

	stored := make(chan core.StorageResult)
	go func() {
		defer close(stored)
		handler.Put(context.Background(), marker, files, stored)
	}()

	for result := range stored {
		require.NoError(t, result.Error)
	}

	// Verify using gocloud.dev/blob directly
	bucket, err := blob.OpenBucket(context.Background(), cloudURL)
	require.NoError(t, err)
	defer bucket.Close()

	for _, file := range files {
		_, name, ext := fsx.SplitFilePath(file)
		key := prefix + "/" + name + ext

		exists, err := bucket.Exists(context.Background(), key)
		require.NoError(t, err)
		require.True(t, exists, "expected %s to exist in bucket", key)

		// Cleanup
		err = bucket.Delete(context.Background(), key)
		require.NoError(t, err)
	}
}
