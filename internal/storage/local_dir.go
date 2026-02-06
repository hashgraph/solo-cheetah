package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
	"golang.hedera.com/solo-cheetah/pkg/logx"
)

type localDirectoryHandler struct {
	*handler
	dirConfig   config.LocalDirConfig
	retryConfig config.RetryConfig
}

func (d *localDirectoryHandler) ensureDirExists(ctx context.Context) error {
	// Check if context is cancelled before starting
	if err := ctx.Err(); err != nil {
		return err
	}

	info, exists := fsx.PathExists(d.dirConfig.Path)
	if exists {
		if !info.IsDir() {
			return fmt.Errorf("path exists but is not a directory: %s", d.dirConfig.Path)
		}

		logx.As().Trace().
			Str("storage_type", d.Type()).
			Str("path", d.dirConfig.Path).
			Msg("Directory already exists")

		return nil
	}

	// Check context again before creating directory
	if err := ctx.Err(); err != nil {
		return err
	}

	logx.As().Debug().
		Str("storage_type", d.Type()).
		Str("path", d.dirConfig.Path).
		Msg("Directory does not exist, creating it")

	if err := os.MkdirAll(d.dirConfig.Path, d.dirConfig.Mode); err != nil {
		logx.As().Error().
			Str("storage_type", d.Type()).
			Str("path", d.dirConfig.Path).
			Err(err).
			Msg("Failed to create directory")
		return fmt.Errorf("failed to create directory: %w", err)
	}

	logx.As().Debug().
		Str("storage_type", d.Type()).
		Str("path", d.dirConfig.Path).
		Msg("Directory created successfully")
	return nil
}

// syncWithDir copies a file to the local directory. It skips copying if the file already exists with the same checksum.
func (d *localDirectoryHandler) syncWithDir(ctx context.Context, src string, dest string) (*core.UploadInfo, error) {
	var err error
	var localChecksum, remoteChecksum string

	// prepend the root directory to the destination path
	dest = filepath.Join(d.dirConfig.Path, dest)

	logx.As().Debug().
		Str("src", src).
		Str("dest", dest).
		Str("id", d.Info()).
		Msg("Starting file synchronization with local directory")

	info, exists := fsx.PathExists(src)
	if !exists {
		logx.As().Error().
			Str("src", src).
			Msg("Source file does not exist")
		return nil, fmt.Errorf("source file does not exist: %w", err)
	}

	localChecksum, err = fsx.FileMD5(src)
	if err != nil {
		logx.As().Error().
			Str("src", src).
			Err(err).
			Msg("Failed to calculate local file checksum")
		return nil, fmt.Errorf("failed to calculate local checksum: %w", err)
	}

	logx.As().Debug().Str("src", src).Str("dest", dest).
		Str("local_checksum", localChecksum).
		Str("id", d.Info()).
		Msg("Computed local file checksum")

	if destInfo, exists := fsx.PathExists(dest); exists {
		remoteChecksum, err = fsx.FileMD5(dest)
		if err != nil {
			logx.As().Error().
				Str("dest", dest).
				Err(err).
				Msg("Failed to calculate remote file checksum")
			return nil, fmt.Errorf("failed to calculate remote checksum: %w", err)
		}

		logx.As().Debug().
			Str("src", src).
			Str("dest", dest).
			Str("local_checksum", localChecksum).
			Str("remote_checksum", remoteChecksum).
			Str("id", d.Info()).
			Msg("Computed remote file checksum")

		if localChecksum == remoteChecksum {
			logx.As().Info().
				Str("src", src).
				Str("dest", dest).
				Str("local_checksum", localChecksum).
				Str("remote_checksum", remoteChecksum).
				Str("storage_type", d.Type()).
				Str("id", d.Info()).
				Msg("File already exists in the local directory, skipping copy")
			return d.prepareUploadInfo(src, dest, remoteChecksum, destInfo)
		}
	}

	destDir := filepath.Dir(dest)
	if _, exists := fsx.PathExists(destDir); !exists {
		logx.As().Debug().
			Str("storage_type", d.Type()).
			Str("path", destDir).
			Str("id", d.Info()).
			Msg("Destination directory does not exist, creating it")

		if err := os.MkdirAll(destDir, d.dirConfig.Mode); err != nil {
			logx.As().Error().
				Str("storage_type", d.Type()).
				Str("path", destDir).
				Str("id", d.Info()).
				Err(err).
				Msg("Failed to create destination directory")
			return nil, fmt.Errorf("failed to create destination directory: %w", err)
		}
	}

	logx.As().Debug().
		Str("src", src).
		Str("dest", dest).
		Str("checksum", localChecksum).
		Str("storage_type", d.Type()).
		Str("id", d.Info()).
		Msg("Copying file to the local directory")

	if err = fsx.Copy(src, dest, d.dirConfig.Mode); err != nil {
		logx.As().Error().
			Str("src", src).
			Str("dest", dest).
			Err(err).
			Msg("Failed to copy file to the local directory")
		return nil, fmt.Errorf("failed to copy file: %w", err)
	}

	logx.As().Info().
		Str("src", src).
		Str("dest", dest).
		Str("checksum", localChecksum).
		Str("storage_type", d.Type()).
		Str("size", fmt.Sprintf("%d bytes", info.Size())).
		Str("id", d.Info()).
		Msg("File copied successfully to the local directory")

	return d.prepareUploadInfo(src, dest, localChecksum, info)
}

// prepareUploadInfo prepares the upload information for a file.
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

func (d *localDirectoryHandler) Initialize(ctx context.Context, maxAttempts int) error {
	return d.ensureDirExists(ctx)
}

// NewLocalDir creates a new local directory storage handler for file system-based storage.
//
// The handler provides:
//   - Local file system backup (usually used for testing, but can be used to create extra backup other than cloud upload)
//   - Copy files to a different directory on the same or different file system
//   - Air-gapped environment support (secure environments without internet access)
//   - Development and testing without cloud dependencies
//
// The handler automatically:
//   - Creates the destination directory if it doesn't exist
//   - Applies configured directory permissions
//   - Maintains relative path structure from rootDir
//   - Implements retry logic for transient file system errors
//   - Verifies file integrity using MD5 checksums
//   - Skips redundant copies if file already exists with matching checksum
//
// Parameters:
//   - id: Unique identifier for this storage handler (used for logging)
//   - config: Local directory configuration (path, permissions mode)
//   - retryConfig: Retry configuration (max attempts, delays, backoff multiplier)
//   - rootDir: Root directory for calculating relative paths of files to copy
//
// Returns:
//   - core.Storage: Initialized local directory storage handler ready to copy files
//   - error: Any error encountered during initialization
//
// Directory Permissions:
//   - The mode field in config specifies Unix file permissions (e.g., 0755)
//   - Applied when creating new directories
//   - Format: octal notation (leading 0 required)
//
// Air-Gapped Environment Support:
//
//	LocalDir enables secure data transfer in environments without internet access:
//	1. In the secure environment (no internet):
//	   - Configure LocalDir to copy files to a local/mounted storage device
//	   - Files are copied using only file system operations (no network calls)
//	   - Target can be: local disk, NFS mount, USB drive, SAN, NAS
//	2. Physical transfer:
//	   - Transport the storage device to a cloud-connected location
//	3. In the connected environment:
//	   - Upload files from the storage device to cloud storage
//	This provides a physical "air gap" between secure and internet-connected environments.
//
// Example (Standard Usage):
//
//	localHandler, err := NewLocalDir("local-1",
//	    config.LocalDirConfig{
//	        Path: "/backup/streams",
//	        Mode: 0755,
//	    },
//	    retryConfig,
//	    "/data/streams")
//
// Example (Air-Gapped Environment):
//
//	// Secure environment without internet access
//	localHandler, err := NewLocalDir("airgap-backup",
//	    config.LocalDirConfig{
//	        Path: "/mnt/external-drive/backups",  // Mounted USB/SAN/NAS
//	        Mode: 0755,
//	    },
//	    retryConfig,
//	    "/data/streams")
//	// Files copied to external storage, then physically transported
//
// Use Cases:
//   - Backup files locally before uploading to cloud
//   - Copy files between network file systems
//   - Development/testing without cloud storage
//   - Air-gapped deployments (secure environments requiring physical data transfer)
//   - Regulatory compliance scenarios requiring data isolation
func NewLocalDir(id string, config config.LocalDirConfig, retryConfig config.RetryConfig, rootDir string) (core.Storage, error) {
	return newLocalDir(id, config, retryConfig, rootDir)
}

func newLocalDir(id string, config config.LocalDirConfig, retryConfig config.RetryConfig, rootDir string) (*localDirectoryHandler, error) {
	l := &localDirectoryHandler{
		handler: &handler{
			id:          id,
			storageType: TypeLocalDir,
			rootDir:     rootDir,
		},
		dirConfig:   config,
		retryConfig: retryConfig,
	}

	// Initialize the handler functions
	l.handler.preSync = l.ensureDirExists
	l.handler.syncFile = l.syncWithDir

	logx.As().Trace().
		Str("id", l.Info()).
		Str("storage_type", TypeLocalDir).
		Str("path", config.Path).
		Msg("Local directory storage handler created successfully")

	return l, nil
}
