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

// emptyMD5 is MD5 of zero bytes; some backends return this regardless of content.
var emptyMD5 = md5.Sum(nil)

// blobClient abstracts gocloud.dev/blob.Bucket operations for testing.
type blobClient interface {
	Exists(ctx context.Context, key string) (bool, error)
	Attributes(ctx context.Context, key string) (*blob.Attributes, error)
	Upload(ctx context.Context, key string, r io.Reader, opts *blob.WriterOptions) error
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

func (w *blobBucketWrapper) Upload(ctx context.Context, key string, r io.Reader, opts *blob.WriterOptions) error {
	return w.bucket.Upload(ctx, key, r, opts)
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

const maxUploadVerifyRetries = 2

// syncWithBlob uploads a file to the cloud bucket. Skips upload if the file already exists with the same MD5.
func (b *blobHandler) syncWithBlob(ctx context.Context, src, objectName string) (*core.UploadInfo, error) {
	logx.As().Info().
		Str("id", b.Info()).
		Str("src", src).
		Str("object", objectName).
		Str("storage_type", b.Type()).
		Msg("Attempting to sync file with blob storage")

	var lastErr error
	for attempt := 0; attempt <= maxUploadVerifyRetries; attempt++ {
		if attempt > 0 {
			logx.As().Warn().
				Str("id", b.Info()).
				Str("src", src).
				Str("object", objectName).
				Int("attempt", attempt+1).
				Err(lastErr).
				Msg("Retrying upload after post-upload verification mismatch")
		}

		info, mismatch, err := b.uploadAndVerify(ctx, src, objectName)
		if err != nil && !mismatch {
			return nil, err
		}
		if err == nil {
			return info, nil
		}
		lastErr = err
	}

	return nil, fmt.Errorf("upload verification failed after %d attempts: %w", maxUploadVerifyRetries+1, lastErr)
}

// uploadAndVerify performs a single upload attempt with post-upload verification.
// Returns mismatch=true for retriable verification failures.
func (b *blobHandler) uploadAndVerify(ctx context.Context, src, objectName string) (*core.UploadInfo, bool, error) {
	f, err := os.Open(src)
	if err != nil {
		return nil, false, fmt.Errorf("failed to open source file: %w", err)
	}
	defer fsx.CloseFile(f)

	fi, err := f.Stat()
	if err != nil {
		return nil, false, fmt.Errorf("failed to stat source file: %w", err)
	}

	hash := md5.New()
	if _, err := io.Copy(hash, newContextReader(ctx, f)); err != nil {
		return nil, false, fmt.Errorf("failed to calculate local checksum: %w", err)
	}
	localMD5Bytes := hash.Sum(nil)
	localChecksum := hex.EncodeToString(localMD5Bytes)

	attrs, err := b.client.Attributes(ctx, objectName)
	if err != nil && gcerrors.Code(err) != gcerrors.NotFound {
		return nil, false, fmt.Errorf("failed to check existing object %q: %w", objectName, err)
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
		}, false, nil
	}

	// Seek back to start; *os.File is seekable so the SDK avoids buffer pool allocation.
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, false, fmt.Errorf("failed to seek source file: %w", err)
	}

	err = b.client.Upload(ctx, objectName, f, &blob.WriterOptions{
		ContentType: "application/octet-stream",
	})
	if err != nil {
		return nil, false, fmt.Errorf("failed to upload to blob storage: %w", err)
	}

	// Post-upload verification: compare remote size and MD5 against local.
	remoteAttrs, err := b.client.Attributes(ctx, objectName)
	if err != nil {
		logx.As().Warn().
			Str("id", b.Info()).
			Str("object", objectName).
			Err(err).
			Msg("Failed to verify remote attributes after upload, skipping server-side validation")
	} else {
		if remoteAttrs.Size != fi.Size() {
			logx.As().Warn().
				Str("id", b.Info()).
				Str("src", src).
				Str("object", objectName).
				Int64("file_size_in_bucket", remoteAttrs.Size).
				Int64("file_size_local", fi.Size()).
				Msg("Size mismatch after upload")
			return nil, true, fmt.Errorf(
				"size mismatch after upload: file_size_in_bucket = %d, file_size_local = %d",
				remoteAttrs.Size, fi.Size(),
			)
		}
		if len(remoteAttrs.MD5) > 0 && !bytes.Equal(remoteAttrs.MD5, emptyMD5[:]) && !bytes.Equal(remoteAttrs.MD5, localMD5Bytes) {
			remoteMD5 := hex.EncodeToString(remoteAttrs.MD5)
			logx.As().Warn().
				Str("id", b.Info()).
				Str("src", src).
				Str("object", objectName).
				Str("expected_md5", localChecksum).
				Str("actual_md5", remoteMD5).
				Int64("file_size_in_bucket", remoteAttrs.Size).
				Int64("file_size_local", fi.Size()).
				Msg("Checksum mismatch after upload")
			return nil, true, fmt.Errorf(
				"checksum mismatch after upload: expected %s, got %s (file_size_in_bucket = %d, file_size_local = %d)",
				localChecksum, remoteMD5, remoteAttrs.Size, fi.Size(),
			)
		}
	}

	logx.As().Info().
		Str("id", b.Info()).
		Str("src", src).
		Str("object", objectName).
		Str("checksum", localChecksum).
		Str("storage_type", b.Type()).
		Str("size", fmt.Sprintf("%d bytes", fi.Size())).
		Msg("File uploaded successfully to blob storage")

	return &core.UploadInfo{
		Src:          src,
		Dest:         objectName,
		ChecksumType: "md5",
		Checksum:     localChecksum,
		Size:         fi.Size(),
		LastModified: fi.ModTime(),
	}, false, nil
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
