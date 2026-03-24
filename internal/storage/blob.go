package storage

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"gocloud.dev/blob"
	// Register blob drivers for URL-based bucket opening.
	// Each import enables the corresponding cloud provider's blob storage support:
	// - s3blob: AWS S3 (supports IRSA, instance profiles, static credentials)
	// - gcsblob: Google Cloud Storage (supports Workload Identity, ADC, service account keys)
	// - azureblob: Azure Blob Storage (supports Managed Identity, workload identity, connection strings)
	_ "gocloud.dev/blob/azureblob"
	_ "gocloud.dev/blob/gcsblob"
	_ "gocloud.dev/blob/s3blob"
	"gocloud.dev/gcerrors"

	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
	"golang.hedera.com/solo-cheetah/pkg/logx"
)

// blobProbeKey is the object key used to verify bucket connectivity during initialization.
// This key is only used for an Exists() check — no object is created.
const blobProbeKey = ".cheetah-probe"

// blobClient abstracts gocloud.dev/blob.Bucket operations for testing.
type blobClient interface {
	Exists(ctx context.Context, key string) (bool, error)
	Attributes(ctx context.Context, key string) (*blob.Attributes, error)
	NewWriter(ctx context.Context, key string, opts *blob.WriterOptions) (*blob.Writer, error)
	Close() error
}

// blobBucketWrapper wraps *blob.Bucket to implement blobClient.
type blobBucketWrapper struct {
	bucket *blob.Bucket
}

func (w *blobBucketWrapper) Exists(ctx context.Context, key string) (bool, error) {
	return w.bucket.Exists(ctx, key)
}

func (w *blobBucketWrapper) Attributes(ctx context.Context, key string) (*blob.Attributes, error) {
	return w.bucket.Attributes(ctx, key)
}

func (w *blobBucketWrapper) NewWriter(ctx context.Context, key string, opts *blob.WriterOptions) (*blob.Writer, error) {
	return w.bucket.NewWriter(ctx, key, opts)
}

func (w *blobBucketWrapper) Close() error {
	return w.bucket.Close()
}

type blobHandler struct {
	*handler
	client     blobClient
	blobConfig config.BlobConfig
}

// sanitizeBlobURL returns only the scheme and host/bucket from a blob URL, stripping query parameters
// that may contain credentials (e.g., s3://bucket?key=...&secret=...).
func sanitizeBlobURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "<invalid-url>"
	}
	return fmt.Sprintf("%s://%s", u.Scheme, u.Host)
}

// Close releases the underlying blob bucket connection.
func (b *blobHandler) Close() error {
	if b.client != nil {
		return b.client.Close()
	}
	return nil
}

// contextReader wraps an io.Reader and checks for context cancellation before each read.
// This ensures that long-running io.Copy operations can be interrupted by context cancellation.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func newContextReader(ctx context.Context, r io.Reader) *contextReader {
	return &contextReader{ctx: ctx, r: r}
}

func (cr *contextReader) Read(p []byte) (int, error) {
	select {
	case <-cr.ctx.Done():
		return 0, cr.ctx.Err()
	default:
		return cr.r.Read(p)
	}
}

// syncWithBlob uploads a file to the cloud bucket. Skips upload if the file already exists with the same MD5.
func (b *blobHandler) syncWithBlob(ctx context.Context, src, objectName string) (*core.UploadInfo, error) {
	logx.As().Info().
		Str("id", b.Info()).
		Str("src", src).
		Str("object", objectName).
		Str("storage_type", b.Type()).
		Msg("Attempting to sync file with blob storage")

	localChecksum, err := fsx.FileMD5(src)
	if err != nil {
		return nil, fmt.Errorf("failed to calculate local checksum: %w", err)
	}

	// Check if object already exists with same checksum
	attrs, err := b.client.Attributes(ctx, objectName)
	if err != nil && gcerrors.Code(err) != gcerrors.NotFound {
		return nil, fmt.Errorf("failed to check existing object %q: %w", objectName, err)
	}
	localMD5Bytes, err2 := hex.DecodeString(localChecksum)
	if err2 != nil {
		return nil, fmt.Errorf("failed to decode local checksum: %w", err2)
	}
	if err == nil && bytes.Equal(attrs.MD5, localMD5Bytes) {
		logx.As().Info().
			Str("id", b.Info()).
			Str("src", src).
			Str("object", objectName).
			Str("md5", localChecksum).
			Msg("File already exists in bucket, skipping upload")
		return &core.UploadInfo{
			Src:          src,
			Dest:         objectName,
			ChecksumType: "md5",
			Checksum:     localChecksum,
			Size:         attrs.Size,
			LastModified: attrs.ModTime,
		}, nil
	}

	// Upload the file
	f, err := os.Open(src)
	if err != nil {
		return nil, fmt.Errorf("failed to open source file: %w", err)
	}
	defer f.Close()

	md5Bytes, err := hex.DecodeString(localChecksum)
	if err != nil {
		return nil, fmt.Errorf("failed to decode local checksum: %w", err)
	}

	w, err := b.client.NewWriter(ctx, objectName, &blob.WriterOptions{
		ContentMD5: md5Bytes,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create blob writer: %w", err)
	}

	h := md5.New()
	written, err := io.Copy(io.MultiWriter(w, h), newContextReader(ctx, f))
	if err != nil {
		// Attempt to close writer to clean up any partial upload before returning error
		_ = w.Close()
		return nil, fmt.Errorf("failed to write to blob: %w", err)
	}

	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("failed to close blob writer: %w", err)
	}

	uploadedMD5 := fmt.Sprintf("%x", h.Sum(nil))
	if uploadedMD5 != localChecksum {
		// Re-check in case file changed during upload
		latestChecksum, err := fsx.FileMD5(src)
		if err != nil {
			return nil, fmt.Errorf("failed to recalculate local checksum: %w", err)
		}
		if uploadedMD5 != latestChecksum {
			return nil, fmt.Errorf("checksum mismatch after upload: expected %s, got %s", latestChecksum, uploadedMD5)
		}
	}

	localInfo, err := os.Stat(src)
	if err != nil {
		return nil, fmt.Errorf("failed to stat source file: %w", err)
	}

	logx.As().Info().
		Str("id", b.Info()).
		Str("src", src).
		Str("object", objectName).
		Str("checksum", uploadedMD5).
		Str("storage_type", b.Type()).
		Str("size", fmt.Sprintf("%d bytes", written)).
		Msg("File uploaded successfully to blob storage")

	return &core.UploadInfo{
		Src:          src,
		Dest:         objectName,
		ChecksumType: "md5",
		Checksum:     uploadedMD5,
		Size:         written,
		LastModified: localInfo.ModTime(),
	}, nil
}

const (
	blobInitBaseDelay = time.Second
	blobInitMaxDelay  = 30 * time.Second
)

// Initialize verifies the bucket is accessible, retrying up to maxAttempts with exponential backoff.
func (b *blobHandler) Initialize(ctx context.Context, maxAttempts int) error {
	if maxAttempts <= 0 {
		return fmt.Errorf("blob initialization requires at least 1 attempt; got %d", maxAttempts)
	}

	var err error
	delay := blobInitBaseDelay
	for i := 0; i < maxAttempts; i++ {
		_, err = b.client.Exists(ctx, blobProbeKey)
		if err == nil {
			logx.As().Info().
				Str("id", b.Info()).
				Str("storage_type", b.Type()).
				Str("url", sanitizeBlobURL(b.blobConfig.URL)).
				Int("attempt", i).
				Msg("Blob storage handler initialized successfully")
			return nil
		}

		logx.As().Warn().
			Str("id", b.Info()).
			Str("storage_type", b.Type()).
			Int("attempt", i).
			Int("max_attempts", maxAttempts).
			Dur("retry_delay", delay).
			Err(err).
			Msg("Blob bucket not accessible, retrying...")

		core.ApplyDelay(ctx, delay)

		// Exponential backoff: double the delay, capped at blobInitMaxDelay
		delay *= 2
		if delay > blobInitMaxDelay {
			delay = blobInitMaxDelay
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("context cancelled during blob initialization: %w", ctx.Err())
		default:
		}
	}

	return fmt.Errorf("failed to verify blob bucket connectivity after %d attempts: %w", maxAttempts, err)
}

// NewBlob creates a new cloud storage handler using gocloud.dev/blob.
//
// The URL scheme determines the cloud provider:
//   - "s3://bucket-name?region=us-east-1" for AWS S3
//   - "gs://bucket-name" for Google Cloud Storage
//   - "azblob://container-name" for Azure Blob Storage
//
// Credentials are resolved automatically via each provider's default chain:
//   - AWS: IRSA → EC2 instance profile → env vars → shared credentials
//   - GCP: Workload Identity → ADC → service account key
//   - Azure: Managed Identity → Workload Identity → env vars → CLI
//
// Parameters:
//   - id: Unique identifier for this storage handler
//   - blobConfig: Blob configuration (URL, prefix)
//   - rootDir: Root directory for calculating relative paths
//
// Returns:
//   - core.Storage: Initialized blob storage handler
//   - error: Any error during initialization
func NewBlob(ctx context.Context, id string, blobConfig config.BlobConfig, rootDir string) (core.Storage, error) {
	if err := config.ValidateBlobConfig(blobConfig); err != nil {
		return nil, fmt.Errorf("invalid blob configuration: %w", err)
	}

	bucket, err := blob.OpenBucket(ctx, blobConfig.URL)
	if err != nil {
		return nil, fmt.Errorf("failed to open blob bucket %q: %w", sanitizeBlobURL(blobConfig.URL), err)
	}

	// Apply prefix if configured — normalize to avoid double slashes
	if blobConfig.Prefix != "" {
		prefix := strings.TrimRight(blobConfig.Prefix, "/") + "/"
		bucket = blob.PrefixedBucket(bucket, prefix)
	}

	storageType := TypeBlob
	b := &blobHandler{
		handler: &handler{
			id:          id,
			storageType: storageType,
			pathPrefix:  "",
			rootDir:     rootDir,
		},
		client:     &blobBucketWrapper{bucket: bucket},
		blobConfig: blobConfig,
	}

	b.handler.syncFile = b.syncWithBlob

	return b, nil
}
