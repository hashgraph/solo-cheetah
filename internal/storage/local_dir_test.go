package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
)

func TestLocalDirectoryHandler_EnsureDirExists(t *testing.T) {
	tempDir := t.TempDir()

	h, err := newLocalDir("test", config.LocalDirConfig{
		Path: tempDir,
		Mode: 0755,
	}, config.RetryConfig{Limit: 1}, tempDir)
	assert.NoError(t, err)

	// Test when directory already exists
	err = h.ensureDirExists(context.Background())
	assert.NoError(t, err)

	// Test when directory does not exist
	nonExistentDir := filepath.Join(tempDir, "newDir")
	h.dirConfig.Path = nonExistentDir
	err = h.ensureDirExists(context.Background())
	assert.NoError(t, err)

	// Verify directory was created
	_, exists := fsx.PathExists(nonExistentDir)
	assert.True(t, exists)
}

func TestLocalDirectoryHandler_SyncWithDir(t *testing.T) {
	tempDir := t.TempDir()
	destDir := filepath.Join(tempDir, "dest")
	defer func() {
		_ = os.RemoveAll(tempDir)
		_ = os.RemoveAll(destDir)
	}()
	srcFile := filepath.Join(tempDir, "source.txt")
	destFile := "destination.txt"

	// Create a source file
	err := os.WriteFile(srcFile, []byte("test content"), 0644)
	assert.NoError(t, err)

	h, err := newLocalDir("test", config.LocalDirConfig{
		Path: destDir,
		Mode: 0755,
	}, config.RetryConfig{Limit: 1}, tempDir)
	assert.NoError(t, err)

	// Test file synchronization
	uploadInfo, err := h.syncWithDir(context.Background(), srcFile, destFile)
	assert.NoError(t, err)
	assert.NotNil(t, uploadInfo)

	// Verify file was copied
	destPath := filepath.Join(destDir, destFile)
	_, exists := fsx.PathExists(destPath)
	assert.True(t, exists)

	// Test skipping copy if file already exists with the same checksum
	uploadInfo, err = h.syncWithDir(context.Background(), srcFile, destFile)
	assert.NoError(t, err)
	assert.NotNil(t, uploadInfo)
	assert.Equal(t, srcFile, uploadInfo.Src)
	assert.Equal(t, destPath, uploadInfo.Dest)
}

func TestLocalDirectoryHandler_Initialize(t *testing.T) {
	t.Run("successful initialization with existing directory", func(t *testing.T) {
		tempDir := t.TempDir()

		h, err := newLocalDir("test", config.LocalDirConfig{
			Path: tempDir,
			Mode: 0755,
		}, config.RetryConfig{Limit: 1}, tempDir)
		assert.NoError(t, err)

		err = h.Initialize(context.Background(), 1)
		assert.NoError(t, err)

		// Verify directory still exists
		_, exists := fsx.PathExists(tempDir)
		assert.True(t, exists)
	})

	t.Run("successful initialization with non-existing directory", func(t *testing.T) {
		tempDir := t.TempDir()
		targetDir := filepath.Join(tempDir, "new", "nested", "directory")

		h, err := newLocalDir("test", config.LocalDirConfig{
			Path: targetDir,
			Mode: 0755,
		}, config.RetryConfig{Limit: 1}, tempDir)
		assert.NoError(t, err)

		// Verify directory doesn't exist initially
		_, exists := fsx.PathExists(targetDir)
		assert.False(t, exists)

		err = h.Initialize(context.Background(), 1)
		assert.NoError(t, err)

		// Verify directory was created
		_, exists = fsx.PathExists(targetDir)
		assert.True(t, exists)
	})

	t.Run("initialization creates with new path", func(t *testing.T) {
		tempDir := t.TempDir()

		// Create a file that will conflict with directory creation
		conflictFile := filepath.Join(tempDir, "conflict")
		err := os.WriteFile(conflictFile, []byte("test"), 0644)
		assert.NoError(t, err)

		// Try to create directory at the same path as the file
		h, err := newLocalDir("test", config.LocalDirConfig{
			Path: conflictFile, // This path already exists as a file
			Mode: 0755,
		}, config.RetryConfig{Limit: 1}, tempDir)
		assert.NoError(t, err)

		err = h.Initialize(context.Background(), 1)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "path exists but is not a directory")
	})

	t.Run("initialization with context cancellation", func(t *testing.T) {
		tempDir := t.TempDir()
		targetDir := filepath.Join(tempDir, "test")

		h, err := newLocalDir("test", config.LocalDirConfig{
			Path: targetDir,
			Mode: 0755,
		}, config.RetryConfig{Limit: 1}, tempDir)
		assert.NoError(t, err)

		ctx, cancel := context.WithCancel(context.Background())
		cancel() // Cancel context immediately

		err = h.Initialize(ctx, 1)
		require.Error(t, err)
		assert.True(t, errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded))
	})
}
