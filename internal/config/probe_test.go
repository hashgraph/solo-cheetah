package config

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
)

func TestHasConfigChanged(t *testing.T) {
	t.Run("returns false when file does not exist", func(t *testing.T) {
		configMutex.Lock()
		config.Path = "/nonexistent/file.yaml"
		configMutex.Unlock()

		changed := HasChanged()

		assert.False(t, changed)
	})

	t.Run("returns false when mod time unchanged", func(t *testing.T) {
		// Create temp config file
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		require.NoError(t, os.WriteFile(configFile, []byte("test: value"), 0644))

		configMutex.Lock()
		config.Path = configFile
		info, _ := os.Stat(configFile)
		config.LastModTime = info.ModTime()
		configMutex.Unlock()

		// Wait to ensure we're past the mod time
		time.Sleep(10 * time.Millisecond)

		changed := HasChanged()

		assert.False(t, changed)
	})

	t.Run("returns false when mod time changed but content unchanged", func(t *testing.T) {
		// Create temp config file
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		content := []byte("test: value")
		require.NoError(t, os.WriteFile(configFile, content, 0644))

		info, _ := os.Stat(configFile)

		// Get initial hash
		hash, err := fsx.FileSha256(configFile)
		require.NoError(t, err)

		configMutex.Lock()
		config.Path = configFile
		config.LastModTime = info.ModTime().Add(-time.Hour) // Set to past
		config.Hash = hash
		configMutex.Unlock()

		// Touch file to update mod time without changing content
		now := time.Now()
		require.NoError(t, os.Chtimes(configFile, now, now))

		changed := HasChanged()

		assert.False(t, changed)
		// Verify mod time was updated
		configMutex.Lock()
		assert.True(t, config.LastModTime.After(info.ModTime()))
		configMutex.Unlock()
	})

	t.Run("returns true when content changed", func(t *testing.T) {
		// Create temp config file
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		require.NoError(t, os.WriteFile(configFile, []byte("test: value1"), 0644))

		info, _ := os.Stat(configFile)

		configMutex.Lock()
		config.Path = configFile
		config.LastModTime = info.ModTime().Add(-time.Hour)
		config.Hash = "old-hash"
		configMutex.Unlock()

		// Modify content
		time.Sleep(10 * time.Millisecond)
		require.NoError(t, os.WriteFile(configFile, []byte("test: value2"), 0644))

		changed := HasChanged()

		assert.True(t, changed)
		// Verify hash and mod time were updated
		configMutex.Lock()
		assert.NotEqual(t, "old-hash", config.Hash)
		configMutex.Unlock()
	})

	t.Run("returns false when hash computation fails", func(t *testing.T) {
		// Create temp config file then make it unreadable
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		require.NoError(t, os.WriteFile(configFile, []byte("test: value"), 0644))

		info, _ := os.Stat(configFile)

		configMutex.Lock()
		config.Path = configFile
		config.LastModTime = info.ModTime().Add(-time.Hour)
		configMutex.Unlock()

		// Make file unreadable (this might not work on all systems)
		require.NoError(t, os.Chmod(configFile, 0000))
		defer os.Chmod(configFile, 0644) // Restore for cleanup

		changed := HasChanged()

		assert.False(t, changed)
	})
}

func TestProbeConfigChanges(t *testing.T) {
	t.Run("stops when context is cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		ch := make(chan struct{}, 1)

		// Start probe
		go ProbeChanges(ctx, 100*time.Millisecond, ch)

		// Cancel immediately
		cancel()

		// Wait for probe to stop and close channel
		select {
		case <-ch:
			// Channel closed as expected
		case <-time.After(1 * time.Second):
			t.Fatal("Probe did not stop within timeout")
		}
	})

	t.Run("sends signal when config changes", func(t *testing.T) {
		// Setup temp config file
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		require.NoError(t, os.WriteFile(configFile, []byte("test: value1"), 0644))

		info, _ := os.Stat(configFile)

		configMutex.Lock()
		config.Path = configFile
		config.LastModTime = info.ModTime()
		config.Hash = "initial-hash"
		configMutex.Unlock()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch := make(chan struct{}, 1)

		// Start probe with short interval
		go ProbeChanges(ctx, 50*time.Millisecond, ch)

		// Wait for first tick
		time.Sleep(60 * time.Millisecond)

		// Modify config
		require.NoError(t, os.WriteFile(configFile, []byte("test: value2"), 0644))

		// Wait for signal
		select {
		case <-ch:
			// Signal received as expected
		case <-time.After(200 * time.Millisecond):
			t.Fatal("Did not receive config change signal")
		}
	})

	t.Run("skips signal when channel is full", func(t *testing.T) {
		// Setup temp config file
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		require.NoError(t, os.WriteFile(configFile, []byte("test: value1"), 0644))

		info, _ := os.Stat(configFile)

		configMutex.Lock()
		config.Path = configFile
		config.LastModTime = info.ModTime().Add(-time.Hour)
		config.Hash = "old-hash"
		configMutex.Unlock()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch := make(chan struct{}) // Unbuffered - will block

		// Start probe
		go ProbeChanges(ctx, 50*time.Millisecond, ch)

		// Modify config
		require.NoError(t, os.WriteFile(configFile, []byte("test: value2"), 0644))

		// Wait for probe to detect change
		time.Sleep(100 * time.Millisecond)

		// Channel should not be blocked (probe used non-blocking send)
		// Modify config again
		time.Sleep(10 * time.Millisecond)
		require.NoError(t, os.WriteFile(configFile, []byte("test: value3"), 0644))

		// Read first signal
		select {
		case <-ch:
			// First signal received
		case <-time.After(200 * time.Millisecond):
			t.Fatal("Did not receive first config change signal")
		}

		// Second signal should have been skipped (channel was full)
		select {
		case <-ch:
			t.Fatal("Received unexpected second signal")
		case <-time.After(100 * time.Millisecond):
			// Timeout as expected - second signal was skipped
		}
	})

	t.Run("does not send signal when config unchanged", func(t *testing.T) {
		// Setup temp config file
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		content := []byte("test: value")
		require.NoError(t, os.WriteFile(configFile, content, 0644))

		info, _ := os.Stat(configFile)
		hash, _ := fsx.FileSha256(configFile)

		configMutex.Lock()
		config.Path = configFile
		config.LastModTime = info.ModTime()
		config.Hash = hash
		configMutex.Unlock()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch := make(chan struct{}, 1)

		// Start probe
		go ProbeChanges(ctx, 50*time.Millisecond, ch)

		// Wait for several ticks
		time.Sleep(200 * time.Millisecond)

		// Should not receive any signals
		select {
		case <-ch:
			t.Fatal("Received unexpected signal when config unchanged")
		default:
			// No signal as expected
		}
	})

	t.Run("closes channel on exit", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		ch := make(chan struct{})

		// Start probe
		go ProbeChanges(ctx, 100*time.Millisecond, ch)

		// Cancel context
		cancel()

		// Channel should be closed
		_, open := <-ch
		assert.False(t, open, "Channel should be closed after probe exits")
	})
}
