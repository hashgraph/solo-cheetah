package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.hedera.com/solo-cheetah/internal/core"
)

func Test_handler_Put(t *testing.T) {
	// Setup: Create a temporary directory and files
	tempDir := t.TempDir()
	defer func() {
		_ = os.RemoveAll(tempDir)
	}()

	markerFile := filepath.Join(tempDir, "file.mf")
	err := os.WriteFile(markerFile, []byte("test content"), 0644)
	assert.NoError(t, err)

	dataFile := filepath.Join(tempDir, "file.data")
	err = os.WriteFile(dataFile, []byte("test content"), 0644)
	assert.NoError(t, err)

	// Mock syncFile function
	mockSyncFile := func(ctx context.Context, src string, dest string) (*core.UploadInfo, error) {
		return &core.UploadInfo{Src: src, Dest: dest}, nil
	}

	// Create a handler instance
	h := &handler{
		id:          "test-handler",
		storageType: "local",
		rootDir:     tempDir,
		pathPrefix:  "uploads",
		syncFile:    mockSyncFile,
	}

	// Create a context and result channel
	ctx := context.Background()
	stored := make(chan core.StorageResult, 1)

	// Execute the Put function
	go func() {
		defer close(stored)
		h.Put(ctx, core.ScannerResult{Path: markerFile}, asCandidates(dataFile, markerFile), stored)
	}()

	// Verify the result
	for result := range stored {
		require.NoError(t, result.Error)
	}
}

func Test_handler_Put_Missing_File(t *testing.T) {
	// Setup: Create a temporary directory and files
	tempDir := t.TempDir()
	defer func() {
		_ = os.RemoveAll(tempDir)
	}()

	markerFile := filepath.Join(tempDir, "file.mf")
	err := os.WriteFile(markerFile, []byte("test content"), 0644)
	assert.NoError(t, err)

	// Mock syncFile function
	mockSyncFile := func(ctx context.Context, src string, dest string) (*core.UploadInfo, error) {
		return &core.UploadInfo{Src: src, Dest: dest}, nil
	}

	// Create a handler instance
	h := &handler{
		id:          "test-handler",
		storageType: "local",
		rootDir:     tempDir,
		pathPrefix:  "uploads",
		syncFile:    mockSyncFile,
	}

	// Create a context and result channel
	ctx := context.Background()
	stored := make(chan core.StorageResult, 1)

	// Execute the Put function
	go func() {
		defer close(stored)
		h.Put(ctx, core.ScannerResult{Path: markerFile}, asCandidates(markerFile, filepath.Join(tempDir, "file.data")), stored)
	}()

	// Verify the result
	for result := range stored {
		require.Error(t, result.Error)
		assert.Contains(t, result.Error.Error(), "candidate file is missing")
		assert.Contains(t, result.MarkerPath, "file.mf")
	}
}

func Test_handler_Put_Upload_Failed(t *testing.T) {
	// Setup: Create a temporary directory and files
	tempDir := t.TempDir()
	defer func() {
		_ = os.RemoveAll(tempDir)
	}()

	markerFile := filepath.Join(tempDir, "file.mf")
	err := os.WriteFile(markerFile, []byte("test content"), 0644)
	assert.NoError(t, err)
	err = os.WriteFile(filepath.Join(tempDir, "file.data"), []byte("test content"), 0644)
	assert.NoError(t, err)

	// Mock syncFile function
	mockSyncFile := func(ctx context.Context, src string, dest string) (*core.UploadInfo, error) {
		if strings.HasSuffix(src, ".mf") {
			return &core.UploadInfo{Src: src, Dest: dest}, nil
		}
		return nil, fmt.Errorf("failed to upload file: %s", src)
	}

	// Create a handler instance
	h := &handler{
		id:          "test-handler",
		storageType: "local",
		rootDir:     tempDir,
		pathPrefix:  "uploads",
		syncFile:    mockSyncFile,
	}

	// Create a context and result channel
	ctx := context.Background()
	stored := make(chan core.StorageResult, 1)

	// Execute the Put function
	go func() {
		defer close(stored)
		h.Put(ctx, core.ScannerResult{Path: markerFile}, asCandidates(markerFile, filepath.Join(tempDir, "file.data")), stored)
	}()

	// Verify the result
	for result := range stored {
		require.Error(t, result.Error)
		assert.Contains(t, result.Error.Error(), "failed to upload file")
		assert.Contains(t, result.MarkerPath, "file.mf")
	}
}

// asCandidates returns the upload candidates for files uploaded as found.
func asCandidates(paths ...string) []core.UploadCandidate {
	candidates := make([]core.UploadCandidate, 0, len(paths))
	for _, p := range paths {
		candidates = append(candidates, core.NewUploadCandidate(p))
	}
	return candidates
}

// TestHandler_Put_ConvertedCandidate checks that a converted candidate is read from Src, stored under the destination
// computed from Name, and reported with its Origin.
func TestHandler_Put_ConvertedCandidate(t *testing.T) {
	rootDir := t.TempDir()
	stagingDir := t.TempDir()

	staged := filepath.Join(stagingDir, "cheetah-123.zstd")
	require.NoError(t, os.WriteFile(staged, []byte("zstd"), 0o600))
	origin := filepath.Join(rootDir, "sub", "2026-12-17T00_00_00Z.rcd.gz")
	name := filepath.Join(rootDir, "sub", "2026-12-17T00_00_00Z.rcd.zstd")

	var gotSrc, gotDest string
	h := &handler{
		id:          "test-handler",
		storageType: "local",
		rootDir:     rootDir,
		pathPrefix:  "uploads",
		syncFile: func(ctx context.Context, src string, dest string) (*core.UploadInfo, error) {
			gotSrc, gotDest = src, dest
			return &core.UploadInfo{Src: src, Dest: dest}, nil
		},
	}

	stored := make(chan core.StorageResult, 1)
	h.Put(context.Background(), core.ScannerResult{Path: origin},
		[]core.UploadCandidate{{Src: staged, Name: name, Origin: origin}}, stored)
	result := <-stored

	require.NoError(t, result.Error)
	require.Len(t, result.UploadResults, 1)
	assert.Equal(t, staged, gotSrc)
	assert.Equal(t, filepath.Join("uploads", "sub", "2026-12-17T00_00_00Z.rcd.zstd"), gotDest)
	assert.Equal(t, origin, result.UploadResults[0].Origin)
}

// TestHandler_Put_KeyedCandidate checks that a candidate with a Key is stored at the Key under the prefix, not at the
// path computed from its Name.
func TestHandler_Put_KeyedCandidate(t *testing.T) {
	rootDir := t.TempDir()
	staged := filepath.Join(t.TempDir(), "cheetah-1.zstd")
	require.NoError(t, os.WriteFile(staged, []byte("zstd"), 0o600))
	origin := filepath.Join(rootDir, "block-0.0.3", "000000000000000000000000000000000123.blk.gz")
	name := filepath.Join(rootDir, "block-0.0.3", "000000000000000000000000000000000123.blk.zstd")

	var gotDest string
	h := &handler{
		id:          "test-handler",
		storageType: "local",
		rootDir:     rootDir,
		pathPrefix:  "testnet",
		syncFile: func(ctx context.Context, src string, dest string) (*core.UploadInfo, error) {
			gotDest = dest
			return &core.UploadInfo{Src: src, Dest: dest}, nil
		},
	}

	stored := make(chan core.StorageResult, 1)
	h.Put(context.Background(), core.ScannerResult{Path: origin}, []core.UploadCandidate{
		{Src: staged, Name: name, Origin: origin, Key: "block/0000/0000/0000/0000/123.blk.zstd"},
	}, stored)
	result := <-stored

	require.NoError(t, result.Error)
	assert.Equal(t, "testnet/block/0000/0000/0000/0000/123.blk.zstd", gotDest)
	assert.Equal(t, origin, result.UploadResults[0].Origin)
}
