package storage

import (
	"context"
	"crypto/md5"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"
	"gocloud.dev/blob/memblob"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
)

type mockBlobClient struct {
	mock.Mock
}

func (m *mockBlobClient) Exists(ctx context.Context, key string) (bool, error) {
	args := m.Called(ctx, key)
	return args.Bool(0), args.Error(1)
}

func (m *mockBlobClient) Attributes(ctx context.Context, key string) (*blob.Attributes, error) {
	args := m.Called(ctx, key)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*blob.Attributes), args.Error(1)
}

func (m *mockBlobClient) Upload(ctx context.Context, key string, r io.Reader, opts *blob.WriterOptions) error {
	args := m.Called(ctx, key, r, opts)
	return args.Error(0)
}

func (m *mockBlobClient) Close() error {
	args := m.Called()
	return args.Error(0)
}

func TestBlobHandler_Initialize(t *testing.T) {
	t.Run("successful initialization", func(t *testing.T) {
		mockClient := new(mockBlobClient)
		h := &blobHandler{
			handler: &handler{
				id:          "blob-handler",
				storageType: TypeBlob,
			},
			client:     mockClient,
			blobConfig: config.BlobConfig{URL: "s3://test-bucket?region=us-east-1"},
		}

		mockClient.On("Exists", mock.Anything, blobProbeKey).Return(false, nil).Once()

		err := h.Initialize(context.Background(), 1)
		assert.NoError(t, err)
		mockClient.AssertExpectations(t)
	})

	t.Run("initialization fails on connectivity error", func(t *testing.T) {
		mockClient := new(mockBlobClient)
		h := &blobHandler{
			handler: &handler{
				id:          "blob-handler",
				storageType: TypeBlob,
			},
			client:     mockClient,
			blobConfig: config.BlobConfig{URL: "s3://test-bucket"},
		}

		mockClient.On("Exists", mock.Anything, blobProbeKey).Return(false, fmt.Errorf("connection refused")).Once()

		err := h.Initialize(context.Background(), 1)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "failed to verify blob bucket connectivity")
		mockClient.AssertExpectations(t)
	})
}

func TestBlobHandler_SyncWithBlob_SkipsExisting(t *testing.T) {
	tempDir := t.TempDir()
	srcFile := filepath.Join(tempDir, "source.txt")
	content := []byte("test content")
	err := os.WriteFile(srcFile, content, 0644)
	require.NoError(t, err)

	localChecksum, err := fsx.FileMD5(srcFile)
	require.NoError(t, err)

	// Convert hex string checksum to raw bytes for blob.Attributes.MD5
	md5Hash := md5.Sum(content)

	mockClient := new(mockBlobClient)
	h := &blobHandler{
		handler: &handler{
			id:          "blob-handler",
			storageType: TypeBlob,
			rootDir:     tempDir,
		},
		client:     mockClient,
		blobConfig: config.BlobConfig{URL: "gs://test-bucket"},
	}

	objectName := "object.txt"
	mockClient.On("Attributes", mock.Anything, objectName).Return(&blob.Attributes{
		MD5:  md5Hash[:],
		Size: int64(len(content)),
	}, nil).Once()

	info, err := h.syncWithBlob(context.Background(), srcFile, objectName)
	assert.NoError(t, err)
	assert.NotNil(t, info)
	assert.Equal(t, objectName, info.Dest)
	assert.Equal(t, localChecksum, info.Checksum)
	mockClient.AssertExpectations(t)
}

func TestBlobHandler_SyncWithBlob_UploadsNewObject(t *testing.T) {
	tempDir := t.TempDir()
	srcFile := filepath.Join(tempDir, "source.txt")
	content := []byte("upload content")
	require.NoError(t, os.WriteFile(srcFile, content, 0644))

	localChecksum, err := fsx.FileMD5(srcFile)
	require.NoError(t, err)

	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	h := &blobHandler{
		handler: &handler{
			id:          "blob-handler",
			storageType: TypeBlob,
			rootDir:     tempDir,
		},
		client:     &blobBucketWrapper{bucket: bucket},
		blobConfig: config.BlobConfig{URL: "mem://test-bucket"},
	}

	ctx := context.Background()
	objectName := "uploaded-object.txt"

	info, err := h.syncWithBlob(ctx, srcFile, objectName)
	require.NoError(t, err)
	require.NotNil(t, info)
	assert.Equal(t, objectName, info.Dest)
	assert.Equal(t, localChecksum, info.Checksum)
	assert.Equal(t, int64(len(content)), info.Size)

	attrs, err := bucket.Attributes(ctx, objectName)
	require.NoError(t, err)
	assert.Equal(t, int64(len(content)), attrs.Size)
}

func TestBlobHandler_SyncWithBlob_UploadError(t *testing.T) {
	tempDir := t.TempDir()
	srcFile := filepath.Join(tempDir, "source.txt")
	require.NoError(t, os.WriteFile(srcFile, []byte("content"), 0644))

	// Get a real NotFound error from memblob so gcerrors.Code recognizes it
	memBucket := memblob.OpenBucket(nil)
	_, notFoundErr := memBucket.Attributes(context.Background(), "nonexistent")
	memBucket.Close()

	mockClient := new(mockBlobClient)
	h := &blobHandler{
		handler: &handler{
			id:          "blob-handler",
			storageType: TypeBlob,
			rootDir:     tempDir,
		},
		client:     mockClient,
		blobConfig: config.BlobConfig{URL: "gs://test-bucket"},
	}

	objectName := "object-upload-error.txt"
	mockClient.On("Attributes", mock.Anything, objectName).Return(nil, notFoundErr).Once()
	mockClient.On("Upload", mock.Anything, objectName, mock.Anything, mock.Anything).Return(fmt.Errorf("upload failed")).Once()

	info, err := h.syncWithBlob(context.Background(), srcFile, objectName)
	assert.Error(t, err)
	assert.Nil(t, info)
	assert.Contains(t, err.Error(), "failed to upload to blob storage")
	mockClient.AssertExpectations(t)
}

func TestBlobHandler_SyncWithBlob_AttributesNonNotFoundError(t *testing.T) {
	tempDir := t.TempDir()
	srcFile := filepath.Join(tempDir, "source.txt")
	require.NoError(t, os.WriteFile(srcFile, []byte("content"), 0644))

	mockClient := new(mockBlobClient)
	h := &blobHandler{
		handler: &handler{
			id:          "blob-handler",
			storageType: TypeBlob,
			rootDir:     tempDir,
		},
		client:     mockClient,
		blobConfig: config.BlobConfig{URL: "gs://test-bucket"},
	}

	objectName := "object.txt"
	mockClient.On("Attributes", mock.Anything, objectName).Return(nil, fmt.Errorf("permission denied")).Once()

	info, err := h.syncWithBlob(context.Background(), srcFile, objectName)
	assert.Error(t, err)
	assert.Nil(t, info)
	assert.Contains(t, err.Error(), "failed to check existing object")
	mockClient.AssertExpectations(t)
}

func TestBlobHandler_Initialize_MaxAttemptsZero(t *testing.T) {
	h := &blobHandler{
		handler: &handler{
			id:          "blob-handler",
			storageType: TypeBlob,
		},
		client:     new(mockBlobClient),
		blobConfig: config.BlobConfig{URL: "s3://test-bucket"},
	}

	err := h.Initialize(context.Background(), 0)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "at least 1 attempt")
}

func TestBlobHandler_Close(t *testing.T) {
	t.Run("closes underlying client", func(t *testing.T) {
		mockClient := new(mockBlobClient)
		mockClient.On("Close").Return(nil).Once()

		h := &blobHandler{
			handler: &handler{id: "blob-handler", storageType: TypeBlob},
			client:  mockClient,
		}

		err := h.Close()
		assert.NoError(t, err)
		mockClient.AssertExpectations(t)
	})

	t.Run("nil client returns nil", func(t *testing.T) {
		h := &blobHandler{
			handler: &handler{id: "blob-handler", storageType: TypeBlob},
			client:  nil,
		}

		err := h.Close()
		assert.NoError(t, err)
	})
}

func TestBlobHandler_SyncWithBlob_ChecksumMismatchRetriesThenFails(t *testing.T) {
	tempDir := t.TempDir()
	srcFile := filepath.Join(tempDir, "source.txt")
	content := []byte("original content")
	require.NoError(t, os.WriteFile(srcFile, content, 0644))

	memBucket := memblob.OpenBucket(nil)
	_, notFoundErr := memBucket.Attributes(context.Background(), "nonexistent")
	memBucket.Close()

	wrongMD5 := md5.Sum([]byte("different content"))

	mockClient := new(mockBlobClient)
	h := &blobHandler{
		handler: &handler{
			id:          "blob-handler",
			storageType: TypeBlob,
			rootDir:     tempDir,
		},
		client:     mockClient,
		blobConfig: config.BlobConfig{URL: "gs://test-bucket"},
	}

	objectName := "object-mismatch.txt"
	// Each retry cycle: pre-upload Attributes (not found) → Upload → post-upload Attributes (wrong MD5)
	// Total attempts = 1 initial + maxUploadVerifyRetries retries = 3
	for i := 0; i < maxUploadVerifyRetries+1; i++ {
		mockClient.On("Attributes", mock.Anything, objectName).Return(nil, notFoundErr).Once()
		mockClient.On("Upload", mock.Anything, objectName, mock.Anything, mock.Anything).Return(nil).Once()
		mockClient.On("Attributes", mock.Anything, objectName).Return(&blob.Attributes{
			Size: int64(len(content)),
			MD5:  wrongMD5[:],
		}, nil).Once()
	}

	info, err := h.syncWithBlob(context.Background(), srcFile, objectName)
	assert.Error(t, err)
	assert.Nil(t, info)
	assert.Contains(t, err.Error(), "upload verification failed after")
	assert.Contains(t, err.Error(), "checksum mismatch after upload")
	mockClient.AssertExpectations(t)
}

func TestBlobHandler_SyncWithBlob_MismatchSucceedsOnRetry(t *testing.T) {
	tempDir := t.TempDir()
	srcFile := filepath.Join(tempDir, "source.txt")
	content := []byte("original content")
	require.NoError(t, os.WriteFile(srcFile, content, 0644))

	localChecksum, err := fsx.FileMD5(srcFile)
	require.NoError(t, err)
	correctMD5 := md5.Sum(content)

	memBucket := memblob.OpenBucket(nil)
	_, notFoundErr := memBucket.Attributes(context.Background(), "nonexistent")
	memBucket.Close()

	wrongMD5 := md5.Sum([]byte("different content"))

	mockClient := new(mockBlobClient)
	h := &blobHandler{
		handler: &handler{
			id:          "blob-handler",
			storageType: TypeBlob,
			rootDir:     tempDir,
		},
		client:     mockClient,
		blobConfig: config.BlobConfig{URL: "gs://test-bucket"},
	}

	objectName := "object-retry-success.txt"
	// First attempt: mismatch
	mockClient.On("Attributes", mock.Anything, objectName).Return(nil, notFoundErr).Once()
	mockClient.On("Upload", mock.Anything, objectName, mock.Anything, mock.Anything).Return(nil).Once()
	mockClient.On("Attributes", mock.Anything, objectName).Return(&blob.Attributes{
		Size: int64(len(content)),
		MD5:  wrongMD5[:],
	}, nil).Once()
	// Second attempt: succeeds
	mockClient.On("Attributes", mock.Anything, objectName).Return(nil, notFoundErr).Once()
	mockClient.On("Upload", mock.Anything, objectName, mock.Anything, mock.Anything).Return(nil).Once()
	mockClient.On("Attributes", mock.Anything, objectName).Return(&blob.Attributes{
		Size: int64(len(content)),
		MD5:  correctMD5[:],
	}, nil).Once()

	info, err := h.syncWithBlob(context.Background(), srcFile, objectName)
	require.NoError(t, err)
	require.NotNil(t, info)
	assert.Equal(t, localChecksum, info.Checksum)
	assert.Equal(t, int64(len(content)), info.Size)
	mockClient.AssertExpectations(t)
}

func TestBlobHandler_SyncWithBlob_SizeMismatchRetriesThenFails(t *testing.T) {
	tempDir := t.TempDir()
	srcFile := filepath.Join(tempDir, "source.txt")
	content := []byte("original content")
	require.NoError(t, os.WriteFile(srcFile, content, 0644))

	memBucket := memblob.OpenBucket(nil)
	_, notFoundErr := memBucket.Attributes(context.Background(), "nonexistent")
	memBucket.Close()

	mockClient := new(mockBlobClient)
	h := &blobHandler{
		handler: &handler{
			id:          "blob-handler",
			storageType: TypeBlob,
			rootDir:     tempDir,
		},
		client:     mockClient,
		blobConfig: config.BlobConfig{URL: "gs://test-bucket"},
	}

	objectName := "object-size-mismatch.txt"
	for i := 0; i < maxUploadVerifyRetries+1; i++ {
		mockClient.On("Attributes", mock.Anything, objectName).Return(nil, notFoundErr).Once()
		mockClient.On("Upload", mock.Anything, objectName, mock.Anything, mock.Anything).Return(nil).Once()
		mockClient.On("Attributes", mock.Anything, objectName).Return(&blob.Attributes{
			Size: 999,
		}, nil).Once()
	}

	info, err := h.syncWithBlob(context.Background(), srcFile, objectName)
	assert.Error(t, err)
	assert.Nil(t, info)
	assert.Contains(t, err.Error(), "upload verification failed after")
	assert.Contains(t, err.Error(), "size mismatch after upload")
	mockClient.AssertExpectations(t)
}

func TestSanitizeBlobURL(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{"S3 with query params", "s3://my-bucket?region=us-east-1&key=secret", "s3://my-bucket"},
		{"GCS plain", "gs://my-bucket", "gs://my-bucket"},
		{"Azure", "azblob://my-container", "azblob://my-container"},
		{"Invalid URL", "://invalid", "<invalid-url>"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := sanitizeBlobURL(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestContextReader_CancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	r := newContextReader(ctx, strings.NewReader("test data"))
	buf := make([]byte, 10)
	_, err := r.Read(buf)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestContextReader_NormalRead(t *testing.T) {
	ctx := context.Background()
	data := "hello world"
	r := newContextReader(ctx, strings.NewReader(data))

	buf := make([]byte, len(data))
	n, err := r.Read(buf)
	assert.NoError(t, err)
	assert.Equal(t, len(data), n)
	assert.Equal(t, data, string(buf))
}
