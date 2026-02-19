package sniff

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.hedera.com/solo-cheetah/pkg/logx"
)

const (
	// testPortReleaseTimeout is the timeout used in tests for port release verification.
	// Set to 5s for fast test feedback. Production uses 30s default for reliability.
	testPortReleaseTimeout = 5 * time.Second
)

func TestMain(m *testing.M) {
	// Initialize logger once for all tests
	err := logx.Initialize(logx.LoggingConfig{
		Level:          "error", // Reduce log noise in tests
		ConsoleLogging: false,   // Silent in tests
	})
	if err != nil {
		panic(err)
	}

	// Run all tests
	code := m.Run()
	os.Exit(code)
}

func TestSniffer_New(t *testing.T) {
	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "1s",
		Directory:          "/tmp/test",
		ServerHost:         "localhost",
		ServerPort:         8080,
		EnablePprofServer:  true,
		PprofPort:          8081,
		FileLogging:        false,
		MaxSize:            100,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)

	assert.NotNil(t, sniffer)
	assert.Equal(t, &config, sniffer.opts)
	assert.Nil(t, sniffer.nextRotationHour)
	assert.Nil(t, sniffer.lastSnapshot)
	assert.Nil(t, sniffer.ctx)
	assert.Nil(t, sniffer.cancel)
	assert.Nil(t, sniffer.pprofServer)
}

func TestSniffer_Start_Disabled(t *testing.T) {
	config := ProfilingConfig{
		Enabled:            false,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx := context.Background()

	err := sniffer.Start(ctx)

	assert.NoError(t, err)
	assert.Nil(t, sniffer.ctx)
	assert.Nil(t, sniffer.cancel)
}

func TestSniffer_Start_NilContext(t *testing.T) {
	config := ProfilingConfig{
		Enabled:            true,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)

	err := sniffer.Start(nil)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "sniffer context is nil")
}

func TestSniffer_Start_Enabled(t *testing.T) {
	tmpDir := t.TempDir()

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          tmpDir,
		ServerHost:         "127.0.0.1",
		ServerPort:         0,     // Use random port to avoid conflicts
		EnablePprofServer:  false, // Disable to avoid port conflicts in tests
		FileLogging:        false, // Disable file logging for this test
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err := sniffer.Start(ctx)

	assert.NoError(t, err)
	assert.NotNil(t, sniffer.ctx)
	assert.NotNil(t, sniffer.cancel)

	// Stop the sniffer
	sniffer.Stop()
}

func TestSniffer_Start_WithFileLogging(t *testing.T) {
	tmpDir := t.TempDir()

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "50ms",
		Directory:          tmpDir,
		ServerHost:         "127.0.0.1",
		ServerPort:         0, // Use random port
		EnablePprofServer:  false,
		FileLogging:        true,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err := sniffer.Start(ctx)
	assert.NoError(t, err)

	// Wait for some stats to be written
	time.Sleep(200 * time.Millisecond)

	// Stop the sniffer
	sniffer.Stop()

	// Check if stats file was created
	statsFile := filepath.Join(tmpDir, "stats.json")
	assert.FileExists(t, statsFile)

	// Check if file contains valid JSON
	data, err := os.ReadFile(statsFile)
	require.NoError(t, err, "Should be able to read stats file")
	require.NotEmpty(t, data, "Stats file should not be empty")

	// The stats file contains multiple JSON objects (one per interval), separated by newlines
	// We need to parse the first complete JSON object
	lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
	require.NotEmpty(t, lines, "Stats file should contain at least one line")

	// Find the first non-empty line and parse it as JSON
	var firstValidLine []byte
	for _, line := range lines {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			firstValidLine = trimmed
			break
		}
	}
	require.NotEmpty(t, firstValidLine, "Should find at least one valid JSON line")

	var stats Stats
	err = json.Unmarshal(firstValidLine, &stats)
	require.NoError(t, err, "Should be able to unmarshal stats JSON from first line")

	assert.NotEmpty(t, stats.Timestamp)
	assert.NotNil(t, stats.MemStats)
	assert.NotNil(t, stats.CPUStats)
}

func TestSniffer_Start_WithSnapshotServer(t *testing.T) {
	tmpDir := t.TempDir()

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "50ms",
		Directory:          tmpDir,
		ServerHost:         "127.0.0.1",
		ServerPort:         0, // Use random port
		EnablePprofServer:  false,
		FileLogging:        true,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	err := sniffer.Start(ctx)
	assert.NoError(t, err)

	// Wait for some stats to be captured
	time.Sleep(150 * time.Millisecond)

	// Check if snapshot is available
	sniffer.mu.Lock()
	snapshot := sniffer.lastSnapshot
	sniffer.mu.Unlock()

	assert.NotNil(t, snapshot)

	// Stop the sniffer
	sniffer.Stop()
}

func TestSniffer_Stop_Multiple(t *testing.T) {
	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          t.TempDir(),
		ServerHost:         "127.0.0.1",
		ServerPort:         0,
		EnablePprofServer:  false,
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	err := sniffer.Start(ctx)
	assert.NoError(t, err)

	// Stop multiple times should not panic
	assert.NotPanics(t, func() {
		sniffer.Stop()
		sniffer.Stop()
		sniffer.Stop()
	})
}

func TestSniffer_Stop_BeforeStart(t *testing.T) {
	config := ProfilingConfig{
		Enabled:            true,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)

	// Stop before start should not panic
	assert.NotPanics(t, func() {
		sniffer.Stop()
	})
}

func TestSniffer_CanRestartAfterStop(t *testing.T) {
	tmpDir := t.TempDir()

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          tmpDir,
		ServerHost:         "127.0.0.1",
		ServerPort:         0,
		EnablePprofServer:  false,
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// First Start() should succeed
	err := sniffer.Start(ctx)
	assert.NoError(t, err)

	// Stop the sniffer
	sniffer.Stop()

	// Second Start() should also succeed - Sniffer is reusable!
	err = sniffer.Start(ctx)
	assert.NoError(t, err, "Sniffer should be reusable after Stop()")

	// Clean up
	sniffer.Stop()
}

func TestSniffer_PreventsConcurrentStart(t *testing.T) {
	tmpDir := t.TempDir()

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          tmpDir,
		ServerHost:         "127.0.0.1",
		ServerPort:         0, // Use ephemeral port
		EnablePprofServer:  false,
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// First Start() should succeed
	err := sniffer.Start(ctx)
	require.NoError(t, err, "First Start() should succeed")

	// Second concurrent Start() should fail
	err = sniffer.Start(ctx)
	assert.Error(t, err, "Concurrent Start() should be prevented")
	assert.Contains(t, err.Error(), "already started", "Error should indicate sniffer is already running")

	// After Stop(), Start() should work again
	sniffer.Stop()
	err = sniffer.Start(ctx)
	assert.NoError(t, err, "Start() should work after Stop()")

	// Clean up
	sniffer.Stop()
}

func TestSniffer_MultipleInstances(t *testing.T) {
	tmpDir1 := t.TempDir()
	tmpDir2 := t.TempDir()

	config1 := ProfilingConfig{
		Enabled:           true,
		Interval:          "100ms",
		Directory:         tmpDir1,
		ServerHost:        "127.0.0.1",
		ServerPort:        0, // Random port
		EnablePprofServer: false,
		FileLogging:       false,
		MaxSize:           1,
	}

	config2 := ProfilingConfig{
		Enabled:           true,
		Interval:          "100ms",
		Directory:         tmpDir2,
		ServerHost:        "127.0.0.1",
		ServerPort:        0, // Random port
		EnablePprofServer: false,
		FileLogging:       false,
		MaxSize:           1,
	}

	// Create two independent sniffer instances
	sniffer1 := New(config1)
	sniffer2 := New(config2)

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	// Start both sniffers - should work without conflicts
	err1 := sniffer1.Start(ctx)
	err2 := sniffer2.Start(ctx)

	assert.NoError(t, err1)
	assert.NoError(t, err2)

	// Both should be running independently
	assert.NotNil(t, sniffer1.ctx)
	assert.NotNil(t, sniffer2.ctx)

	// Stop both
	sniffer1.Stop()
	sniffer2.Stop()
}

func TestSniffer_ConcurrentAccess(t *testing.T) {
	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "10ms",
		Directory:          t.TempDir(),
		ServerHost:         "127.0.0.1",
		ServerPort:         0,
		EnablePprofServer:  false,
		FileLogging:        true,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	err := sniffer.Start(ctx)
	assert.NoError(t, err)

	// Simulate concurrent access to lastSnapshot
	done := make(chan bool, 10)

	// Multiple goroutines reading snapshot
	for i := 0; i < 5; i++ {
		go func() {
			for j := 0; j < 10; j++ {
				sniffer.mu.Lock()
				_ = sniffer.lastSnapshot
				sniffer.mu.Unlock()
				time.Sleep(5 * time.Millisecond)
			}
			done <- true
		}()
	}

	// Wait for all readers
	for i := 0; i < 5; i++ {
		select {
		case <-done:
		case <-time.After(1 * time.Second):
			t.Fatal("Concurrent read test timed out")
		}
	}

	sniffer.Stop()
}

func TestSniffer_InvalidInterval(t *testing.T) {
	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "invalid-duration",
		Directory:          t.TempDir(),
		ServerHost:         "127.0.0.1",
		ServerPort:         0,
		EnablePprofServer:  false,
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx := context.Background()

	err := sniffer.Start(ctx)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "error parsing watch interval")
}

func TestSniffer_DirectoryCreation(t *testing.T) {
	tmpDir := t.TempDir()
	nonExistentDir := filepath.Join(tmpDir, "subdir", "deep", "path")

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          nonExistentDir,
		ServerHost:         "127.0.0.1",
		ServerPort:         0,
		EnablePprofServer:  false,
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	err := sniffer.Start(ctx)
	assert.NoError(t, err)

	// Check that directory was created
	assert.DirExists(t, nonExistentDir)

	sniffer.Stop()
}

func TestSniffer_Stats_Collection(t *testing.T) {
	config := ProfilingConfig{Enabled: true}
	sniffer := New(config)

	// Allocate memory that we want to keep alive during the test
	data := make([]byte, 2*1024*1024) // 2MB allocation
	for i := range data {
		data[i] = byte(i % 256) // Initialize to prevent further optimizations
	}

	memStats, cpuStats := sniffer.collectStats()

	// Verify memory stats using non-rounded fields first
	assert.NotNil(t, memStats)
	assert.Greater(t, memStats.Alloc, uint64(0), "Raw allocated bytes should always be > 0")
	assert.Greater(t, memStats.Sys, uint64(0), "System memory should always be > 0")

	// MiB fields can legitimately be 0 when rounded down, so use >= 0
	assert.GreaterOrEqual(t, memStats.AllocMiB, uint64(0), "AllocMiB can be 0 when allocation < 1MiB")
	assert.GreaterOrEqual(t, memStats.SysMiB, memStats.AllocMiB, "SysMiB should be >= AllocMiB")

	// Test memory allocation invariants
	assert.GreaterOrEqual(t, memStats.Mallocs, memStats.Frees, "Mallocs should be >= Frees")
	assert.Equal(t, memStats.Mallocs-memStats.Frees, memStats.LiveObjects, "LiveObjects = Mallocs - Frees")

	// Heap stats relationships
	assert.GreaterOrEqual(t, memStats.HeapSys, memStats.HeapAlloc, "HeapSys should be >= HeapAlloc")
	assert.Equal(t, memStats.HeapIdle+memStats.HeapInuse, memStats.HeapSys, "HeapIdle + HeapInuse = HeapSys")

	// Verify CPU stats
	assert.NotNil(t, cpuStats)
	assert.Greater(t, cpuStats.NumGoroutines, 0, "Should have at least one goroutine")
	assert.Greater(t, cpuStats.NumCPU, 0, "Should have at least one CPU")
	assert.GreaterOrEqual(t, cpuStats.NumCgoCalls, int64(0), "CGO calls count should be >= 0")

	// Keep the allocated data until the end to ensure it affects memory stats
	runtime.KeepAlive(data)
}

func TestSniffer_ResourceCleanup(t *testing.T) {
	tmpDir := t.TempDir()

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "50ms",
		Directory:          tmpDir,
		ServerHost:         "127.0.0.1",
		ServerPort:         0, // Use ephemeral port
		EnablePprofServer:  true,
		PprofPort:          0, // Use ephemeral port
		FileLogging:        true,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	// Start sniffer
	err := sniffer.Start(ctx)
	assert.NoError(t, err)

	// Verify resources are allocated
	assert.NotNil(t, sniffer.ctx)
	assert.NotNil(t, sniffer.cancel)

	// Wait for servers to start and files to be created
	time.Sleep(100 * time.Millisecond)

	// Verify file was created (indicates file logging is active)
	statsFile := filepath.Join(tmpDir, "stats.json")
	assert.Eventually(t, func() bool {
		_, err := os.Stat(statsFile)
		return err == nil
	}, 200*time.Millisecond, 10*time.Millisecond)

	// Stop sniffer
	ctx = sniffer.ctx // Capture context before Stop() clears it
	sniffer.Stop()

	// 1. Verify context cancellation
	if ctx != nil {
		select {
		case <-ctx.Done():
			// Expected - context was canceled
		case <-time.After(100 * time.Millisecond):
			t.Error("Context was not canceled after Stop()")
		}
	} else {
		t.Error("Context should have been set before Stop()")
	}

	// 2. Verify HTTP servers are shut down by creating multiple sniffer instances sequentially
	// If ports weren't properly released, subsequent instances would fail
	time.Sleep(100 * time.Millisecond) // Give servers time to shut down

	// Test that we can create and start multiple sniffers in succession
	// This validates that ports are properly released
	for i := 0; i < 3; i++ {
		snifferTest := New(config) // Each gets its own dynamic ports
		ctxTest, cancelTest := context.WithTimeout(context.Background(), 500*time.Millisecond)

		err := snifferTest.Start(ctxTest)
		assert.NoError(t, err, "Should be able to start sniffer instance %d after proper cleanup", i+1)

		snifferTest.Stop()
		cancelTest()

		// Brief pause between iterations to ensure complete cleanup
		time.Sleep(50 * time.Millisecond)
	}

	// 3. Verify internal state is cleared
	sniffer.mu.Lock()
	pprofServer := sniffer.pprofServer
	sniffer.mu.Unlock()
	assert.Nil(t, pprofServer, "pprofServer should be nil after Stop()")
}

func TestSniffer_WriteStatsToFile(t *testing.T) {
	tempDir := t.TempDir()
	statsFile := filepath.Join(tempDir, "stats.json")
	f, err := os.Create(statsFile)
	assert.NoError(t, err)
	defer f.Close()

	encoder := json.NewEncoder(f)

	sniffer := New(ProfilingConfig{})

	memStats := &MemStats{AllocMiB: 10, SysMiB: 30, NumGC: 5}
	cpuStats := &CPUStats{NumGoroutines: 10, NumCPU: 4, NumCgoCalls: 100}

	// Write stats to file
	err = sniffer.writeStatsToFile(encoder, memStats, cpuStats)
	assert.NoError(t, err)

	// Verify lastSnapshot was set
	sniffer.mu.Lock()
	snapshot := sniffer.lastSnapshot
	sniffer.mu.Unlock()

	assert.NotNil(t, snapshot)
	assert.Equal(t, memStats, snapshot.MemStats)
	assert.Equal(t, cpuStats, snapshot.CPUStats)

	// Verify the file content
	f.Close()
	content, err := os.ReadFile(statsFile)
	assert.NoError(t, err)
	assert.Contains(t, string(content), `"alloc_mib"`)
	assert.Contains(t, string(content), `"num_gc"`)
}

// Benchmark tests
func BenchmarkSniffer_CollectStats(b *testing.B) {
	config := ProfilingConfig{Enabled: true}
	sniffer := New(config)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sniffer.collectStats()
	}
}

func BenchmarkSniffer_WriteStats(b *testing.B) {
	config := ProfilingConfig{Enabled: true}
	sniffer := New(config)

	// Create temporary file
	tmpFile, err := os.CreateTemp("", "bench-stats-*.json")
	require.NoError(b, err)
	defer os.Remove(tmpFile.Name())
	defer tmpFile.Close()

	encoder := json.NewEncoder(tmpFile)
	memStats, cpuStats := sniffer.collectStats()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		err := sniffer.writeStatsToFile(encoder, memStats, cpuStats)
		require.NoError(b, err)
	}
}

func TestSniffer_SynchronousShutdown(t *testing.T) {
	tmpDir := t.TempDir()

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "50ms",
		Directory:          tmpDir,
		ServerHost:         "127.0.0.1",
		ServerPort:         0, // Use ephemeral port
		EnablePprofServer:  true,
		PprofPort:          0, // Use ephemeral port
		FileLogging:        true,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err := sniffer.Start(ctx)
	assert.NoError(t, err)

	// Wait for components to start
	time.Sleep(100 * time.Millisecond)

	// Measure shutdown time
	start := time.Now()
	ctx = sniffer.ctx // Capture context before Stop() clears it
	sniffer.Stop()
	elapsed := time.Since(start)

	// Shutdown should be reasonably fast
	assert.Less(t, elapsed, 500*time.Millisecond, "Shutdown should be reasonably fast and synchronous")

	// Verify all resources are cleaned up immediately
	sniffer.mu.Lock()
	pprofServer := sniffer.pprofServer
	sniffer.mu.Unlock()
	assert.Nil(t, pprofServer, "pprofServer should be nil immediately after Stop()")

	// Context should be canceled
	if ctx != nil {
		select {
		case <-ctx.Done():
			// Expected
		default:
			t.Error("Context should be canceled after Stop()")
		}
	} else {
		t.Error("Context should have been set before Stop()")
	}
}

// TestSniffer_Start_PartialFailureCleanup verifies that Start() cleans up resources
// when startCapturingStats() fails after servers have been started
func TestSniffer_Start_PartialFailureCleanup(t *testing.T) {
	// Reserve free ports for testing port cleanup
	snapshotListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "Should be able to reserve snapshot server port")
	snapshotPort := snapshotListener.Addr().(*net.TCPAddr).Port
	snapshotListener.Close()

	pprofListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "Should be able to reserve pprof server port")
	pprofPort := pprofListener.Addr().(*net.TCPAddr).Port
	pprofListener.Close()

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "invalid-duration", // This will cause startCapturingStats() to fail
		Directory:          t.TempDir(),
		ServerHost:         "127.0.0.1",
		ServerPort:         snapshotPort, // Use reserved port
		EnablePprofServer:  true,
		PprofPort:          pprofPort, // Use reserved port
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// Start should fail due to invalid interval
	err = sniffer.Start(ctx)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "error parsing watch interval")

	// Verify that resources are properly cleaned up after failure
	assert.Nil(t, sniffer.cancel, "Context cancel function should be cleaned up")

	sniffer.mu.Lock()
	pprofServer := sniffer.pprofServer
	sniffer.mu.Unlock()
	assert.Nil(t, pprofServer, "pprofServer should be nil after cleanup")

	// Verify that ports are released by trying to bind to the same ports again
	// If servers were still running, this would fail with address-in-use error
	testListener1, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", snapshotPort))
	if err == nil {
		testListener1.Close()
	}
	assert.NoError(t, err, "Snapshot server port should be released after cleanup")

	testListener2, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", pprofPort))
	if err == nil {
		testListener2.Close()
	}
	assert.NoError(t, err, "Pprof server port should be released after cleanup")

	// Also verify that we can start a new sniffer after cleanup
	config.Interval = "100ms" // Fix the interval
	config.ServerPort = 0     // Use dynamic ports for new instance
	config.PprofPort = 0      // Use dynamic ports for new instance
	sniffer2 := New(config)

	err = sniffer2.Start(ctx)
	assert.NoError(t, err, "Should be able to start new sniffer after cleanup")
	sniffer2.Stop()
}

// TestSniffer_Start_EarlyFailureCleanup verifies cleanup when Start() fails early
func TestSniffer_Start_EarlyFailureCleanup(t *testing.T) {
	// Create a temp directory and make it read-only to force directory creation failure
	tmpDir := t.TempDir()
	readOnlyDir := filepath.Join(tmpDir, "readonly")
	err := os.Mkdir(readOnlyDir, 0755)
	require.NoError(t, err)

	// Make the directory read-only (remove write permissions)
	err = os.Chmod(readOnlyDir, 0444)
	require.NoError(t, err)

	// Restore permissions when test finishes
	t.Cleanup(func() {
		os.Chmod(readOnlyDir, 0755) // Restore permissions for cleanup
	})

	// Try to create a subdirectory inside the read-only directory
	invalidDir := filepath.Join(readOnlyDir, "cannot", "be", "created")

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          invalidDir, // This will cause directory creation to fail
		ServerHost:         "127.0.0.1",
		ServerPort:         0,
		EnablePprofServer:  false,
		FileLogging:        true, // Enable file logging to trigger directory creation
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// Start should fail due to directory creation failure
	err = sniffer.Start(ctx)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to create output directory")

	// Verify that cancel is properly cleaned up after early failure
	assert.Nil(t, sniffer.cancel, "Context cancel function should be cleaned up")
}

// TestSniffer_Start_SnapshotPortAlreadyInUse verifies that Start() fails when snapshot port is already in use
func TestSniffer_Start_SnapshotPortAlreadyInUse(t *testing.T) {
	// Reserve a port by keeping a listener open
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "Should be able to reserve a port")
	defer listener.Close()

	reservedPort := listener.Addr().(*net.TCPAddr).Port

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          t.TempDir(),
		ServerHost:         "127.0.0.1",
		ServerPort:         reservedPort, // Use the already-in-use port
		EnablePprofServer:  false,
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// Start should fail because port is already in use
	err = sniffer.Start(ctx)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to bind snapshot server")

	// Verify resources are cleaned up
	assert.Nil(t, sniffer.cancel, "Context cancel function should be cleaned up")

	sniffer.mu.Lock()
	pprofServer := sniffer.pprofServer
	sniffer.mu.Unlock()
	assert.Nil(t, pprofServer, "pprofServer should be nil after cleanup")
}

// TestSniffer_Start_PprofPortAlreadyInUse verifies that Start() fails when pprof port is already in use
func TestSniffer_Start_PprofPortAlreadyInUse(t *testing.T) {
	// Reserve two ports - one for snapshot (will succeed) and one for pprof (will be blocked)
	snapshotListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "Should be able to reserve snapshot port")
	defer snapshotListener.Close()
	snapshotPort := snapshotListener.Addr().(*net.TCPAddr).Port
	snapshotListener.Close() // Release for sniffer to use

	pprofListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "Should be able to reserve pprof port")
	defer pprofListener.Close()
	pprofPort := pprofListener.Addr().(*net.TCPAddr).Port
	// Keep this listener open to block the port

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          t.TempDir(),
		ServerHost:         "127.0.0.1",
		ServerPort:         snapshotPort,
		EnablePprofServer:  true,
		PprofPort:          pprofPort, // Use the already-in-use port
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// Start should fail because pprof port is already in use
	err = sniffer.Start(ctx)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to bind pprof server")

	// Verify resources are cleaned up (including snapshot server that started successfully)
	assert.Nil(t, sniffer.cancel, "Context cancel function should be cleaned up")

	sniffer.mu.Lock()
	pprofServer := sniffer.pprofServer
	sniffer.mu.Unlock()
	assert.Nil(t, pprofServer, "pprofServer should be nil after cleanup")

	// Verify snapshot port is also released (since Start() calls Stop() on failure)
	testListener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", snapshotPort))
	if err == nil {
		testListener.Close()
	}
	assert.NoError(t, err, "Snapshot server port should be released after cleanup")
}

// TestSniffer_VerifyPortsReleased_Success verifies that verifyPortsReleased succeeds when ports are released
func TestSniffer_VerifyPortsReleased_Success(t *testing.T) {
	// Get free ports
	snapshotListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	snapshotPort := snapshotListener.Addr().(*net.TCPAddr).Port
	snapshotListener.Close() // Release immediately

	pprofListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	pprofPort := pprofListener.Addr().(*net.TCPAddr).Port
	pprofListener.Close() // Release immediately

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          t.TempDir(),
		ServerHost:         "127.0.0.1",
		ServerPort:         snapshotPort,
		EnablePprofServer:  true,
		PprofPort:          pprofPort,
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err = sniffer.Start(ctx)
	require.NoError(t, err)

	// Stop and verify ports are released
	start := time.Now()
	sniffer.Stop()
	elapsed := time.Since(start)

	// verifyPortsReleased should complete quickly since ports are released properly
	assert.Less(t, elapsed, 1*time.Second, "Port verification should complete quickly when ports are released")

	// Verify ports are actually available
	testListener1, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", snapshotPort))
	if err == nil {
		testListener1.Close()
	}
	assert.NoError(t, err, "Snapshot port should be available after Stop()")

	testListener2, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", pprofPort))
	if err == nil {
		testListener2.Close()
	}
	assert.NoError(t, err, "Pprof port should be available after Stop()")
}

// TestSniffer_VerifyPortsReleased_WithTimeout verifies warning is logged when ports aren't released quickly
func TestSniffer_VerifyPortsReleased_WithTimeout(t *testing.T) {
	// This test simulates a scenario where ports may not be released immediately
	// We'll test the verifyPortsReleased method directly with held ports

	snapshotListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	snapshotPort := snapshotListener.Addr().(*net.TCPAddr).Port
	defer snapshotListener.Close()

	pprofListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	pprofPort := pprofListener.Addr().(*net.TCPAddr).Port
	defer pprofListener.Close()

	config := ProfilingConfig{
		ServerHost:         "127.0.0.1",
		ServerPort:         snapshotPort,
		EnablePprofServer:  true,
		PprofPort:          pprofPort,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)

	// Call verifyPortsReleased with ports that are currently in use
	// This should timeout and log a warning (we can't easily capture the log in test,
	// but we can verify it doesn't hang indefinitely)
	maxWait := 2 * time.Second
	start := time.Now()
	sniffer.verifyPortsReleased(snapshotPort, pprofPort, "127.0.0.1", true, maxWait)
	elapsed := time.Since(start)

	// Should timeout after maxWait duration
	assert.GreaterOrEqual(t, elapsed, maxWait, "Should wait for maxWait duration")
	assert.Less(t, elapsed, 3*time.Second, "Should not wait significantly longer than maxWait")
}

// TestSniffer_VerifyPortsReleased_EmptyServerHost verifies early return when serverHost is empty
func TestSniffer_VerifyPortsReleased_EmptyServerHost(t *testing.T) {
	config := ProfilingConfig{
		ServerHost:         "", // Empty host
		ServerPort:         8080,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)

	// Should return immediately without checking ports
	start := time.Now()
	sniffer.verifyPortsReleased(8080, 8081, "", false, 1*time.Second)
	elapsed := time.Since(start)

	assert.Less(t, elapsed, 100*time.Millisecond, "Should return immediately with empty serverHost")
}

// TestSniffer_VerifyPortsReleased_NoPorts verifies early return when no ports need checking
func TestSniffer_VerifyPortsReleased_NoPorts(t *testing.T) {
	config := ProfilingConfig{
		ServerHost:         "127.0.0.1",
		ServerPort:         0, // Invalid port
		EnablePprofServer:  false,
		PprofPort:          0,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)

	// Should return immediately since no valid ports to check
	start := time.Now()
	sniffer.verifyPortsReleased(0, 0, "127.0.0.1", false, 1*time.Second)
	elapsed := time.Since(start)

	assert.Less(t, elapsed, 100*time.Millisecond, "Should return immediately with no ports to check")
}

// TestSniffer_VerifyPortsReleased_OnlySnapshotPort verifies checking only snapshot port
func TestSniffer_VerifyPortsReleased_OnlySnapshotPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close() // Release immediately

	config := ProfilingConfig{
		ServerHost:         "127.0.0.1",
		ServerPort:         port,
		EnablePprofServer:  false, // Disable pprof
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)

	// Should only check snapshot port
	start := time.Now()
	sniffer.verifyPortsReleased(port, 0, "127.0.0.1", false, 1*time.Second)
	elapsed := time.Since(start)

	// Should complete quickly since port is available
	assert.Less(t, elapsed, 500*time.Millisecond, "Should complete quickly when checking only snapshot port")
}

// TestSniffer_VerifyPortsReleased_OnlyPprofPort verifies checking only pprof port
func TestSniffer_VerifyPortsReleased_OnlyPprofPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close() // Release immediately

	config := ProfilingConfig{
		ServerHost:         "127.0.0.1",
		ServerPort:         0, // Invalid snapshot port
		EnablePprofServer:  true,
		PprofPort:          port,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)

	// Should only check pprof port
	start := time.Now()
	sniffer.verifyPortsReleased(0, port, "127.0.0.1", true, 1*time.Second)
	elapsed := time.Since(start)

	// Should complete quickly since port is available
	assert.Less(t, elapsed, 500*time.Millisecond, "Should complete quickly when checking only pprof port")
}

// TestSniffer_HotReload_PortsReleasedProperly verifies ports are released during hot reload
func TestSniffer_HotReload_PortsReleasedProperly(t *testing.T) {
	// Get free ports for initial configuration
	snapshotListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	snapshotPort := snapshotListener.Addr().(*net.TCPAddr).Port
	snapshotListener.Close()

	pprofListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	pprofPort := pprofListener.Addr().(*net.TCPAddr).Port
	pprofListener.Close()

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          t.TempDir(),
		ServerHost:         "127.0.0.1",
		ServerPort:         snapshotPort,
		EnablePprofServer:  true,
		PprofPort:          pprofPort,
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer1 := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Start first sniffer
	err = sniffer1.Start(ctx)
	require.NoError(t, err)

	// Wait for servers to start
	time.Sleep(200 * time.Millisecond)

	// Simulate hot reload: stop first sniffer and verify ports are released
	sniffer1.Stop()

	// Immediately try to start a new sniffer with same ports (simulating hot reload)
	// This should work because Stop() ensures ports are released
	config2 := config // Copy config
	config2.Directory = t.TempDir()
	sniffer2 := New(config2)

	err = sniffer2.Start(ctx)
	assert.NoError(t, err, "Should be able to start new sniffer with same ports after Stop()")

	// Clean up
	sniffer2.Stop()
}

// TestSniffer_ShutdownTimeout_SnapshotServer verifies that snapshot server shutdown
// completes successfully and does not hang indefinitely when Stop is called.
func TestSniffer_ShutdownTimeout_SnapshotServer(t *testing.T) {
	tmpDir := t.TempDir()

	// Configure profiling to start a snapshot server and verify Stop completes promptly.
	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          tmpDir,
		ServerHost:         "127.0.0.1",
		ServerPort:         0, // Use dynamic port
		EnablePprofServer:  false,
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := sniffer.Start(ctx)
	require.NoError(t, err)

	// Give server time to start
	time.Sleep(100 * time.Millisecond)

	// Stop should complete successfully within reasonable time
	// Run Stop() in goroutine to detect hangs and fail fast
	done := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		sniffer.Stop()
		done <- time.Since(start)
	}()

	select {
	case elapsed := <-done:
		// Should complete reasonably quickly (within a few seconds including port verification)
		assert.Less(t, elapsed, 10*time.Second, "Stop should complete within reasonable time")
	case <-time.After(15 * time.Second):
		t.Fatal("Stop() hung and did not complete within 15 seconds")
	}
}

// TestSniffer_ShutdownTimeout_PprofServer verifies that pprof server shutdown
// completes successfully and does not hang indefinitely when Stop is called.
func TestSniffer_ShutdownTimeout_PprofServer(t *testing.T) {
	tmpDir := t.TempDir()

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          tmpDir,
		ServerHost:         "127.0.0.1",
		ServerPort:         0, // Use ephemeral port
		EnablePprofServer:  true,
		PprofPort:          0, // Use ephemeral port
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := sniffer.Start(ctx)
	require.NoError(t, err)

	// Give servers time to start
	time.Sleep(100 * time.Millisecond)

	// Stop should complete successfully within reasonable time
	// Run Stop() in goroutine to detect hangs and fail fast
	done := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		sniffer.Stop()
		done <- time.Since(start)
	}()

	select {
	case elapsed := <-done:
		// Should complete reasonably quickly (within a few seconds including port verification)
		assert.Less(t, elapsed, 10*time.Second, "Stop should complete within reasonable time")
	case <-time.After(15 * time.Second):
		t.Fatal("Stop() hung and did not complete within 15 seconds")
	}
}

// TestSniffer_GracefulShutdown_Success verifies successful graceful shutdown
func TestSniffer_GracefulShutdown_Success(t *testing.T) {
	tmpDir := t.TempDir()

	snapshotListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	snapshotPort := snapshotListener.Addr().(*net.TCPAddr).Port
	snapshotListener.Close()

	pprofListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	pprofPort := pprofListener.Addr().(*net.TCPAddr).Port
	pprofListener.Close()

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          tmpDir,
		ServerHost:         "127.0.0.1",
		ServerPort:         snapshotPort,
		EnablePprofServer:  true,
		PprofPort:          pprofPort,
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err = sniffer.Start(ctx)
	require.NoError(t, err)

	// Give servers time to start
	time.Sleep(100 * time.Millisecond)

	// Normal shutdown should complete gracefully
	start := time.Now()
	sniffer.Stop()
	elapsed := time.Since(start)

	// Graceful shutdown should be relatively fast
	assert.Less(t, elapsed, 8*time.Second, "Graceful shutdown should complete within reasonable time")

	// Verify ports are released
	testListener1, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", snapshotPort))
	if err == nil {
		testListener1.Close()
	}
	assert.NoError(t, err, "Snapshot port should be released after shutdown")

	testListener2, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", pprofPort))
	if err == nil {
		testListener2.Close()
	}
	assert.NoError(t, err, "Pprof port should be released after shutdown")
}

// TestSniffer_MultipleStopCalls verifies that calling Stop multiple times is safe
func TestSniffer_MultipleStopCalls(t *testing.T) {
	tmpDir := t.TempDir()

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          tmpDir,
		ServerHost:         "127.0.0.1",
		ServerPort:         0, // Use ephemeral port
		EnablePprofServer:  true,
		PprofPort:          0, // Use ephemeral port
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := sniffer.Start(ctx)
	require.NoError(t, err)

	time.Sleep(100 * time.Millisecond)

	// Multiple Stop calls should not panic or cause issues
	assert.NotPanics(t, func() {
		sniffer.Stop()
		sniffer.Stop() // Second call - context already canceled
		sniffer.Stop() // Third call - should be idempotent
	})
}

// TestSniffer_RapidStartStop verifies rapid start/stop cycles work correctly
func TestSniffer_RapidStartStop(t *testing.T) {
	tmpDir := t.TempDir()

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          tmpDir,
		ServerHost:         "127.0.0.1",
		ServerPort:         0,
		EnablePprofServer:  false, // Disable pprof to simplify test
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	// Perform multiple rapid start/stop cycles
	for i := 0; i < 3; i++ {
		sniffer := New(config)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)

		err := sniffer.Start(ctx)
		require.NoError(t, err, "Start should succeed on iteration %d", i)

		// Very short delay
		time.Sleep(50 * time.Millisecond)

		sniffer.Stop()
		cancel()

		// Small delay between cycles
		time.Sleep(100 * time.Millisecond)
	}
}

// TestSniffer_ShutdownWithActiveConnections simulates shutdown with potential active connections
func TestSniffer_ShutdownWithActiveConnections(t *testing.T) {
	tmpDir := t.TempDir()

	snapshotListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	snapshotPort := snapshotListener.Addr().(*net.TCPAddr).Port
	snapshotListener.Close()

	config := ProfilingConfig{
		Enabled:            true,
		Interval:           "100ms",
		Directory:          tmpDir,
		ServerHost:         "127.0.0.1",
		ServerPort:         snapshotPort,
		EnablePprofServer:  false,
		FileLogging:        false,
		MaxSize:            1,
		PortReleaseTimeout: testPortReleaseTimeout,
	}

	sniffer := New(config)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err = sniffer.Start(ctx)
	require.NoError(t, err)

	// Give the sniffer a brief moment to start the snapshot server
	time.Sleep(100 * time.Millisecond)

	// Channel to signal when a connection has been successfully established
	connEstablished := make(chan struct{})

	// Make a request to the snapshot server to simulate active connection
	go func() {
		// Retry dialing for a short window in case the server is not yet ready
		deadline := time.Now().Add(2 * time.Second)
		for {
			// Use DialTimeout and properly close connection to avoid leaking file descriptors
			conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", snapshotPort), 200*time.Millisecond)
			if err == nil {
				// Signal that we have an active connection
				close(connEstablished)
				defer conn.Close()
				// Keep connection open briefly to simulate active connection during shutdown
				time.Sleep(50 * time.Millisecond)
				return
			}
			if time.Now().After(deadline) {
				// Could not establish a connection within the deadline; give up
				return
			}
			// Back off briefly before retrying
			time.Sleep(20 * time.Millisecond)
		}
	}()

	// Wait until we know we have an active connection or time out
	select {
	case <-connEstablished:
		// Proceed with shutdown while connection is active
	case <-time.After(3 * time.Second):
		t.Fatalf("failed to establish active connection to snapshot server")
	}

	// Shutdown should still complete successfully even with active connection
	start := time.Now()
	sniffer.Stop()
	elapsed := time.Since(start)

	assert.Less(t, elapsed, 10*time.Second, "Shutdown should complete even with active connections")
}

// TestSniffer_ConfigurablePortReleaseTimeout verifies that PortReleaseTimeout can be configured
func TestSniffer_ConfigurablePortReleaseTimeout(t *testing.T) {
	t.Run("uses default 30s when not configured", func(t *testing.T) {
		tmpDir := t.TempDir()

		config := ProfilingConfig{
			Enabled:           true,
			Interval:          "100ms",
			Directory:         tmpDir,
			ServerHost:        "127.0.0.1",
			ServerPort:        0,
			EnablePprofServer: false,
			FileLogging:       false,
			MaxSize:           1,
			// PortReleaseTimeout not set - should use 30s default
		}

		sniffer := New(config)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		err := sniffer.Start(ctx)
		require.NoError(t, err)

		time.Sleep(100 * time.Millisecond)

		start := time.Now()
		sniffer.Stop()
		elapsed := time.Since(start)

		// With default 30s timeout, should complete quickly (ports release fast in tests)
		assert.Less(t, elapsed, 2*time.Second, "Should complete quickly with default timeout")
	})

	t.Run("uses custom timeout when configured", func(t *testing.T) {
		tmpDir := t.TempDir()

		config := ProfilingConfig{
			Enabled:            true,
			Interval:           "100ms",
			Directory:          tmpDir,
			ServerHost:         "127.0.0.1",
			ServerPort:         0,
			EnablePprofServer:  false,
			FileLogging:        false,
			MaxSize:            1,
			PortReleaseTimeout: 500 * time.Millisecond, // Custom short timeout for test
		}

		sniffer := New(config)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		err := sniffer.Start(ctx)
		require.NoError(t, err)

		time.Sleep(100 * time.Millisecond)

		start := time.Now()
		sniffer.Stop()
		elapsed := time.Since(start)

		// Should complete within the custom timeout window
		assert.Less(t, elapsed, 1*time.Second, "Should complete with custom timeout")
	})

	t.Run("actually waits for configured timeout when port is held", func(t *testing.T) {
		tmpDir := t.TempDir()

		// Allocate a port that we'll hold to prevent release
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		heldPort := listener.Addr().(*net.TCPAddr).Port

		config := ProfilingConfig{
			Enabled:            true,
			Interval:           "100ms",
			Directory:          tmpDir,
			ServerHost:         "127.0.0.1",
			ServerPort:         0, // Will use ephemeral port
			EnablePprofServer:  false,
			FileLogging:        false,
			MaxSize:            1,
			PortReleaseTimeout: 2 * time.Second, // Custom 2s timeout for this test
		}

		sniffer := New(config)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		err = sniffer.Start(ctx)
		require.NoError(t, err)

		time.Sleep(100 * time.Millisecond)

		// Manually set the actual snapshot port to our held port
		// This simulates the case where a port isn't released quickly
		sniffer.mu.Lock()
		sniffer.actualSnapshotPort = heldPort
		sniffer.mu.Unlock()

		// Stop should wait for the configured timeout attempting to verify port release
		start := time.Now()
		sniffer.Stop()
		elapsed := time.Since(start)

		// Should wait for at least the configured timeout (2s) since port is held
		assert.GreaterOrEqual(t, elapsed, 2*time.Second, "Should wait for configured timeout when port is held")
		assert.Less(t, elapsed, 3*time.Second, "Should not wait significantly longer than configured timeout")

		// Clean up the held port
		listener.Close()
	})
}
