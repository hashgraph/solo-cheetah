package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChangeProbe_HasChanged(t *testing.T) {
	t.Run("returns false when file does not exist", func(t *testing.T) {
		probe := &ChangeProbe{
			path:        "/nonexistent/file.yaml",
			lastHash:    "",
			lastModTime: time.Now(),
		}

		changed := probe.HasChanged()

		assert.False(t, changed)
	})

	t.Run("returns false when mod time unchanged", func(t *testing.T) {
		// Create temp config file
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		require.NoError(t, os.WriteFile(configFile, []byte("test: value"), 0644))

		cfg, err := Initialize(configFile)
		require.NoError(t, err)

		probe := NewChangeProbe(cfg)

		// No changes yet
		changed := probe.HasChanged()

		assert.False(t, changed)
	})

	t.Run("returns false when mod time changed but content unchanged", func(t *testing.T) {
		// Create temp config file
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		content := []byte("test: value")
		require.NoError(t, os.WriteFile(configFile, content, 0644))

		cfg, err := Initialize(configFile)
		require.NoError(t, err)

		probe := NewChangeProbe(cfg)
		// Set last mod time to past
		probe.lastModTime = time.Now().Add(-time.Hour)

		// Touch file to update mod time without changing content
		now := time.Now()
		require.NoError(t, os.Chtimes(configFile, now, now))

		changed := probe.HasChanged()

		assert.False(t, changed)
		// Verify mod time was updated
		assert.True(t, probe.lastModTime.After(cfg.LastModTime))
	})

	t.Run("returns true when content changed", func(t *testing.T) {
		// Create temp config file
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		require.NoError(t, os.WriteFile(configFile, []byte("test: value1"), 0644))

		cfg, err := Initialize(configFile)
		require.NoError(t, err)

		probe := NewChangeProbe(cfg)
		probe.lastHash = "old-hash"

		// Modify content
		time.Sleep(10 * time.Millisecond)
		require.NoError(t, os.WriteFile(configFile, []byte("test: value2"), 0644))

		changed := probe.HasChanged()

		assert.True(t, changed)
		// Verify hash was updated
		assert.NotEqual(t, "old-hash", probe.lastHash)
	})

	t.Run("returns false when hash computation fails", func(t *testing.T) {
		// Create temp config file then make it unreadable
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		require.NoError(t, os.WriteFile(configFile, []byte("test: value"), 0644))

		cfg, err := Initialize(configFile)
		require.NoError(t, err)

		probe := NewChangeProbe(cfg)
		probe.lastModTime = time.Now().Add(-time.Hour)

		// Make file unreadable (this might not work on all systems)
		require.NoError(t, os.Chmod(configFile, 0000))
		defer os.Chmod(configFile, 0644) // Restore for cleanup

		changed := probe.HasChanged()

		assert.False(t, changed)
	})
}

func TestChangeProbe_ProbeChanges(t *testing.T) {
	t.Run("stops when context is cancelled", func(t *testing.T) {
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		require.NoError(t, os.WriteFile(configFile, []byte("test: value"), 0644))

		cfg, err := Initialize(configFile)
		require.NoError(t, err)

		probe := NewChangeProbe(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		ch := make(chan struct{}, 1)

		// Start probe
		go probe.ProbeChanges(ctx, 100*time.Millisecond, ch)

		// Cancel immediately
		cancel()

		// Wait for probe to stop and close channel
		select {
		case _, ok := <-ch:
			if ok {
				t.Fatal("Expected channel to be closed")
			}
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

		cfg, err := Initialize(configFile)
		require.NoError(t, err)

		probe := NewChangeProbe(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch := make(chan struct{}, 1)

		// Start probe with short interval
		go probe.ProbeChanges(ctx, 50*time.Millisecond, ch)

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

		cfg, err := Initialize(configFile)
		require.NoError(t, err)

		probe := NewChangeProbe(cfg)
		// Set last mod time to past to ensure change detection
		probe.lastModTime = time.Now().Add(-time.Hour)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch := make(chan struct{}) // Unbuffered - will block

		// Start probe
		go probe.ProbeChanges(ctx, 50*time.Millisecond, ch)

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

		cfg, err := Initialize(configFile)
		require.NoError(t, err)

		probe := NewChangeProbe(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch := make(chan struct{}, 1)

		// Start probe
		go probe.ProbeChanges(ctx, 50*time.Millisecond, ch)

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
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		require.NoError(t, os.WriteFile(configFile, []byte("test: value"), 0644))

		cfg, err := Initialize(configFile)
		require.NoError(t, err)

		probe := NewChangeProbe(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		ch := make(chan struct{})

		// Start probe
		go probe.ProbeChanges(ctx, 100*time.Millisecond, ch)

		// Cancel context
		cancel()

		// Channel should be closed
		_, open := <-ch
		assert.False(t, open, "Channel should be closed after probe exits")
	})

	t.Run("handles rapid config changes", func(t *testing.T) {
		// Setup temp config file
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		require.NoError(t, os.WriteFile(configFile, []byte("test: value1"), 0644))

		cfg, err := Initialize(configFile)
		require.NoError(t, err)

		probe := NewChangeProbe(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch := make(chan struct{}, 10) // Buffered to capture multiple signals

		// Start probe with short interval
		go probe.ProbeChanges(ctx, 20*time.Millisecond, ch)

		// Wait for first tick
		time.Sleep(25 * time.Millisecond)

		// Make multiple rapid changes
		for i := 2; i <= 5; i++ {
			content := []byte(fmt.Sprintf("test: value%d", i))
			require.NoError(t, os.WriteFile(configFile, content, 0644))
			time.Sleep(5 * time.Millisecond)
		}

		// Wait for probe to detect changes
		time.Sleep(100 * time.Millisecond)

		// Should receive at least one signal
		signalCount := 0
		timeout := time.After(100 * time.Millisecond)
	drainLoop:
		for {
			select {
			case <-ch:
				signalCount++
			case <-timeout:
				break drainLoop
			}
		}

		assert.Greater(t, signalCount, 0, "Should receive at least one change signal")
	})

	t.Run("continues running after non-fatal errors", func(t *testing.T) {
		// Create config file in a directory that will be removed
		tmpDir := t.TempDir()
		subDir := filepath.Join(tmpDir, "subdir")
		require.NoError(t, os.Mkdir(subDir, 0755))
		configFile := filepath.Join(subDir, "config.yaml")
		require.NoError(t, os.WriteFile(configFile, []byte("test: value1"), 0644))

		cfg, err := Initialize(configFile)
		require.NoError(t, err)

		probe := NewChangeProbe(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch := make(chan struct{}, 1)

		// Start probe
		go probe.ProbeChanges(ctx, 50*time.Millisecond, ch)

		// Wait for initial tick
		time.Sleep(60 * time.Millisecond)

		// Remove the directory (this will cause file access errors)
		os.RemoveAll(subDir)

		// Probe should continue running despite errors
		time.Sleep(150 * time.Millisecond)

		// Cancel and verify probe stops normally
		cancel()

		select {
		case _, ok := <-ch:
			assert.False(t, ok, "Channel should be closed")
		case <-time.After(500 * time.Millisecond):
			t.Fatal("Probe did not stop after context cancellation")
		}
	})
}

func TestNewChangeProbe(t *testing.T) {
	t.Run("creates probe with config values", func(t *testing.T) {
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		require.NoError(t, os.WriteFile(configFile, []byte("test: value"), 0644))

		cfg, err := Initialize(configFile)
		require.NoError(t, err)

		probe := NewChangeProbe(cfg)

		assert.NotNil(t, probe)
		assert.Equal(t, cfg.Path, probe.path)
		assert.Equal(t, cfg.Hash, probe.lastHash)
		assert.Equal(t, cfg.LastModTime, probe.lastModTime)
	})
}
