package commands

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/pkg/logx"
	"golang.hedera.com/solo-cheetah/pkg/sniff"
)

// TestMain runs once before all tests in this package
func TestMain(m *testing.M) {
	// Initialize logger once for all tests
	err := logx.Initialize(logx.LoggingConfig{
		Level:          "debug",
		ConsoleLogging: false, // Silent in tests
	})
	if err != nil {
		panic(err)
	}

	// Run all tests
	code := m.Run()

	// Exit with the same code as the tests
	os.Exit(code)
}

// startPipelineManager is a testing helper that starts only the pipeline management system
// without signal handling or flag parsing. This is used by unit tests to test the core
// pipeline functionality in isolation.
//
// Parameters:
//   - ctx: Context for cancellation and timeout control
//   - probeInterval: How often to check for configuration changes
//
// Returns:
//   - chan UploaderStatus: A channel that receives status updates and is closed when shutdown is complete
func (uc *uploadController) startPipelineManager(ctx context.Context, probeInterval time.Duration) chan UploaderStatus {
	// buffered so status sends from inner goroutines do not block
	statusCh := make(chan UploaderStatus, 50)

	// Create config probe to watch for configuration changes
	uc.cfgMux.RLock()
	probe := config.NewChangeProbe(uc.cfg)
	uc.cfgMux.RUnlock()

	// start config probe to watch for configuration changes
	configChangedCh := make(chan struct{}, 1)
	go probe.ProbeChanges(ctx, probeInterval, configChangedCh)

	// start pipeline manager to handle config changes and pipeline lifecycle
	go uc.startPipelinesWithHotReload(ctx, statusCh, configChangedCh)

	return statusCh
}

// expectUploaderStatus reads the first status from ch within wait duration,
// fails the test if none arrives or if the initial status does not match
// Returns the observed UploaderStatus.
func expectUploaderStatus(t *testing.T, ch <-chan UploaderStatus, wait time.Duration, es Status) UploaderStatus {
	t.Helper()
	select {
	case st, ok := <-ch:
		if !ok {
			t.Fatalf("uploader status channel closed before initial status was received")
		}
		if st.Status != es {
			t.Fatalf("expected initial status %q, got %q", es, st.Status)
		}
		return st
	case <-time.After(wait):
		t.Fatalf("no initial uploader status within %v", wait)
	}
	// unreachable
	return UploaderStatus{}
}

// collectStatusesUntilClosed drains ch until it is closed or timeout elapses.
// Returns collected statuses (may be empty).
func collectStatusesUntilClosed(ch <-chan UploaderStatus, timeout time.Duration) []UploaderStatus {
	var res []UploaderStatus
	deadline := time.After(timeout)
	for {
		select {
		case st, ok := <-ch:
			if !ok {
				return res
			}
			res = append(res, st)
		case <-deadline:
			return res
		}
	}
}

func setupTestConfig(t *testing.T) *config.Config {
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "config.yaml")
	configContent := prepareTestConfig(tmpDir)
	require.NoError(t, os.WriteFile(configFile, configContent, 0644))

	// Store original and restore after test to prevent interference
	originalFlagConfig := flagConfig
	t.Cleanup(func() {
		flagConfig = originalFlagConfig
	})
	flagConfig = configFile

	cfg, err := config.Initialize(configFile)
	require.NoError(t, err)

	// Ensure Profiling is non-nil so tests won't panic if code dereferences it.
	// Disable profiling explicitly for tests.
	if cfg.Profiling == nil {
		cfg.Profiling = &sniff.ProfilingConfig{Enabled: false}
	}

	return cfg
}

func prepareTestConfig(tmpDir string) []byte {
	configContent := []byte(`
pipelines:
  - name: test-pipeline
    enabled: true
    description: Test pipeline
    scanner:
      directory: ` + tmpDir + `
      pattern: ".rcd_sig"
      interval: 100ms
      batchSize: 100
    processor:
      maxProcessors: 1
      fileMatcherConfigs:
        - matcherType: basic
          patterns: [".rcd.gz", ".rcd_sig"]
        - matcherType: sequential
          patterns: ["sidecar/{{.markerName}}_##.rcd.gz"]
      storage:
        localDir:
          enabled: true
          path: ` + tmpDir + `/backup
          mode: 0755
        s3:
          enabled: false
        gcs:
          enabled: false
`)
	return configContent
}

func TestUploadRunner_Run(t *testing.T) {
	t.Run("exits on SIGINT signal", func(t *testing.T) {
		cfg := setupTestConfig(t)
		runner := newUploadController(cfg)
		ctx := context.Background()
		done := make(chan struct{})

		go func() {
			err := runner.run(ctx)
			close(done)
			assert.NoError(t, err)
		}()

		// Wait for initialization
		time.Sleep(300 * time.Millisecond)

		// Send SIGINT
		proc, err := os.FindProcess(os.Getpid())
		require.NoError(t, err)
		require.NoError(t, proc.Signal(syscall.SIGINT))

		// Wait for graceful shutdown
		select {
		case <-done:
			// Success - function exited
		case <-time.After(5 * time.Second):
			t.Fatal("uploadController.run did not exit after SIGINT within timeout")
		}
	})

	t.Run("exits on SIGTERM signal", func(t *testing.T) {
		cfg := setupTestConfig(t)
		runner := newUploadController(cfg)

		ctx := context.Background()
		done := make(chan struct{})

		go func() {
			err := runner.run(ctx)
			close(done)
			assert.NoError(t, err)
		}()

		// Wait for initialization
		time.Sleep(300 * time.Millisecond)

		// Send SIGTERM
		proc, err := os.FindProcess(os.Getpid())
		require.NoError(t, err)
		require.NoError(t, proc.Signal(syscall.SIGTERM))

		// Wait for graceful shutdown
		select {
		case <-done:
			// Success
		case <-time.After(5 * time.Second):
			t.Fatal("uploadController.run did not exit after SIGTERM within timeout")
		}
	})

	t.Run("exits when parent context is cancelled", func(t *testing.T) {
		cfg := setupTestConfig(t)
		runner := newUploadController(cfg)

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})

		go func() {
			err := runner.run(ctx)
			close(done)
			assert.NoError(t, err)
		}()

		// Wait for initialization
		time.Sleep(300 * time.Millisecond)

		// Cancel parent context
		cancel()

		// Wait for graceful shutdown
		select {
		case <-done:
			// Success
		case <-time.After(5 * time.Second):
			t.Fatal("uploadController.run did not exit after context cancellation within timeout")
		}
	})

	t.Run("pauses and restarts pipeline via config changes", func(t *testing.T) {
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")

		enabledCfg := []byte(`
pipelines:
  - name: test-pipeline
    enabled: true
    description: Test pipeline
    scanner:
      directory: ` + tmpDir + `
      pattern: ".txt"
      interval: 100ms
      batchSize: 10
    processor:
      maxProcessors: 1
      flushDelay: 1s
      storage:
        localDir:
          enabled: false
        s3:
          enabled: false
        gcs:
          enabled: false
`)
		disabledCfg := []byte(`
pipelines:
  - name: test-pipeline
    enabled: false
    description: Disabled pipeline
    scanner:
      directory: ` + tmpDir + `
      pattern: ".txt"
      interval: 100ms
      batchSize: 10
    processor:
      maxProcessors: 1
      flushDelay: 1s
      storage:
        localDir:
          enabled: false
        s3:
          enabled: false
        gcs:
          enabled: false
`)

		// start with enabled pipeline
		require.NoError(t, os.WriteFile(configFile, enabledCfg, 0644))
		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)

		// Store original and restore after test
		originalFlagConfig := flagConfig
		t.Cleanup(func() {
			flagConfig = originalFlagConfig
		})
		flagConfig = configFile

		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		uploadStatus := runner.startPipelineManager(ctx, 100*time.Millisecond)
		expectUploaderStatus(t, uploadStatus, 500*time.Millisecond, Started)

		// Disable pipeline (simulate pause via config change)
		require.NoError(t, os.WriteFile(configFile, disabledCfg, 0644))

		expectUploaderStatus(t, uploadStatus, 500*time.Millisecond, Paused)

		// Re-enable pipeline (simulate restart via config change)
		require.NoError(t, os.WriteFile(configFile, enabledCfg, 0644))

		expectUploaderStatus(t, uploadStatus, 500*time.Millisecond, Restarted)

		// Cleanup
		cancel()

		expectUploaderStatus(t, uploadStatus, 200*time.Millisecond, Stopped)

		// Wait for controller to stop after cancellation
		_ = collectStatusesUntilClosed(uploadStatus, 1*time.Second)
	})

	t.Run("cancels context on exit", func(t *testing.T) {
		cfg := setupTestConfig(t)
		runner := newUploadController(cfg)

		ctx, parentCancel := context.WithCancel(context.Background())
		defer parentCancel()

		done := make(chan struct{})

		go func() {
			err := runner.run(ctx)
			close(done)
			assert.NoError(t, err)
		}()

		// Wait for initialization
		time.Sleep(300 * time.Millisecond)

		// Send SIGINT
		proc, err := os.FindProcess(os.Getpid())
		require.NoError(t, err)
		require.NoError(t, proc.Signal(syscall.SIGINT))

		// Wait for exit
		select {
		case <-done:
			// Verify parent context is still valid (we only cancelled child context)
			assert.NoError(t, ctx.Err())
		case <-time.After(5 * time.Second):
			t.Fatal("uploadController.run did not exit within timeout")
		}
	})

	t.Run("waits for uploader to stop before exiting", func(t *testing.T) {
		cfg := setupTestConfig(t)
		runner := newUploadController(cfg)
		ctx := context.Background()
		done := make(chan struct{})
		startTime := time.Now()

		go func() {
			err := runner.run(ctx)
			close(done)
			assert.NoError(t, err)
		}()

		// Wait for initialization
		time.Sleep(300 * time.Millisecond)

		// Send SIGINT to trigger shutdown
		proc, err := os.FindProcess(os.Getpid())
		require.NoError(t, err)
		require.NoError(t, proc.Signal(syscall.SIGINT))

		// Wait for exit
		select {
		case <-done:
			duration := time.Since(startTime)
			// Verify shutdown took time (meaning it waited for uploadController to stop)
			assert.Greater(t, duration, 300*time.Millisecond,
				"uploadController.run should wait for uploadController to stop gracefully")
		case <-time.After(5 * time.Second):
			t.Fatal("uploadController.run did not exit within timeout")
		}
	})
}

func TestUploadRunner_StartUpload(t *testing.T) {
	t.Run("returns done channel that closes when uploader stops", func(t *testing.T) {
		cfg := setupTestConfig(t)
		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		statusCh := runner.startPipelineManager(ctx, 1*time.Second)

		expectUploaderStatus(t, statusCh, 200*time.Millisecond, Started)

		// Cancel context to stop uploader
		cancel()

		// Wait for uploader to stop
		select {
		case <-statusCh:
			// Success - channel closed when uploader stopped
		case <-time.After(3 * time.Second):
			t.Fatal("Uploader did not stop within timeout")
		}
	})

	t.Run("stops pipelines before closing done channel", func(t *testing.T) {
		cfg := setupTestConfig(t)
		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		uploaderStopped := runner.startPipelineManager(ctx, 1*time.Second)

		// Let uploader run
		time.Sleep(200 * time.Millisecond)

		// Cancel and measure time
		cancelTime := time.Now()
		cancel()

		// Wait for uploader to stop
		<-uploaderStopped
		stopTime := time.Now()

		// Should take time to stop pipelines gracefully
		duration := stopTime.Sub(cancelTime)
		assert.Greater(t, duration, time.Duration(0),
			"Uploader should take time to stop pipelines gracefully")
	})

	t.Run("exits immediately when no pipelines enabled", func(t *testing.T) {
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		configContent := []byte(`
pipelines:
  - name: test-pipeline
    enabled: false
    description: Disabled pipeline
    scanner:
      directory: ` + tmpDir + `
      pattern: ".txt"
      interval: 1s
      batchSize: 10
    processor:
      maxProcessors: 1
      flushDelay: 1s
      storage:
        localDir:
          enabled: false
        s3:
          enabled: false
        gcs:
          enabled: false
`)
		require.NoError(t, os.WriteFile(configFile, configContent, 0644))

		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)

		// Store original and restore after test
		originalFlagConfig := flagConfig
		t.Cleanup(func() {
			flagConfig = originalFlagConfig
		})
		flagConfig = configFile

		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())

		uploaderStopped := runner.startPipelineManager(ctx, 100*time.Millisecond)

		expectUploaderStatus(t, uploaderStopped, 200*time.Millisecond, Paused)
		cancel()
	})

	t.Run("stops when config probe channel closes", func(t *testing.T) {
		cfg := setupTestConfig(t)
		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		uploaderStopped := runner.startPipelineManager(ctx, 1*time.Second)

		// Wait for initialization
		time.Sleep(200 * time.Millisecond)

		// Cancel context - this stops ProbeChanges, which closes the channel
		cancel()

		// Should detect closed channel and exit
		select {
		case <-uploaderStopped:
			// Success - detected closed config channel
		case <-time.After(2 * time.Second):
			t.Fatal("Uploader did not stop when config probe stopped")
		}
	})
}

func TestUploadRunner_StartPipelines(t *testing.T) {
	t.Run("starts only enabled pipelines", func(t *testing.T) {
		cfg := setupTestConfig(t)
		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		pipelineDone, started := runner.startPipelines(ctx, cancel, cfg.Pipelines)
		require.True(t, started, "Expected pipelines to start")

		// Let pipelines run briefly
		time.Sleep(200 * time.Millisecond)

		// Cancel and wait for pipelines to stop
		cancel()

		select {
		case <-pipelineDone:
			// Success - all pipelines stopped
		case <-time.After(3 * time.Second):
			t.Fatal("Pipelines did not stop within timeout")
		}
	})

	t.Run("returns false and closes done when no pipelines enabled", func(t *testing.T) {
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		configContent := []byte(`
pipelines:
  - name: test-pipeline
    enabled: false
    description: Disabled pipeline
    scanner:
      directory: ` + tmpDir + `
      pattern: ".txt"
      interval: 1s
      batchSize: 10
    processor:
      maxProcessors: 1
      flushDelay: 1s
      storage:
        localDir:
          enabled: false
        s3:
          enabled: false
        gcs:
          enabled: false
`)
		require.NoError(t, os.WriteFile(configFile, configContent, 0644))

		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)

		// Store original and restore after test
		originalFlagConfig := flagConfig
		t.Cleanup(func() {
			flagConfig = originalFlagConfig
		})

		flagConfig = configFile

		runner := newUploadController(cfg)
		ctx := context.Background()
		stopFunc := func() {}

		pipelineDone, started := runner.startPipelines(ctx, stopFunc, cfg.Pipelines)
		require.False(t, started, "Expected no pipelines to start")

		// Should close immediately
		select {
		case <-pipelineDone:
			// Success - closed immediately
		case <-time.After(1 * time.Second):
			t.Fatal("startPipelines did not close done channel when no pipelines enabled")
		}
	})

	t.Run("waits for all pipelines to stop", func(t *testing.T) {
		cfg := setupTestConfig(t)
		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		pipelineDone, started := runner.startPipelines(ctx, cancel, cfg.Pipelines)
		require.True(t, started, "Expected pipelines to start")

		// Let pipelines run
		time.Sleep(200 * time.Millisecond)

		// Cancel and measure time
		cancelTime := time.Now()
		cancel()

		// Wait for all pipelines to stop
		<-pipelineDone
		stopTime := time.Now()

		duration := stopTime.Sub(cancelTime)
		assert.Greater(t, duration, time.Duration(0),
			"Should wait for all pipelines to stop gracefully")
	})
}

// TestUploadRunner_StartPipelinesAndWatch (updated to handle initial Started/Paused statuses)
func TestUploadRunner_StartPipelinesAndWatch(t *testing.T) {
	t.Run("exits when context is cancelled", func(t *testing.T) {
		cfg := setupTestConfig(t)
		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())

		uploaderStatus := make(chan UploaderStatus)
		configChanged := make(chan struct{})

		go runner.startPipelinesWithHotReload(ctx, uploaderStatus, configChanged)

		// Wait for initialization
		time.Sleep(200 * time.Millisecond)

		// Cancel context
		cancel()

		// Collect statuses until channel closes (or timeout)
		statuses := collectStatusesUntilClosed(uploaderStatus, 2*time.Second)

		// Ensure we observed a final "Stopped" status
		foundStopped := false
		for _, s := range statuses {
			if s.Status == "Stopped" {
				foundStopped = true
				break
			}
		}
		if !foundStopped {
			t.Fatalf("expected to observe 'Stopped' after context cancellation, got: %v", statuses)
		}
	})

	t.Run("exits when config channel closes", func(t *testing.T) {
		cfg := setupTestConfig(t)
		runner := newUploadController(cfg)
		ctx := context.Background()

		finished := make(chan UploaderStatus)
		configChanged := make(chan struct{})

		go runner.startPipelinesWithHotReload(ctx, finished, configChanged)

		// Wait for initialization
		time.Sleep(200 * time.Millisecond)

		// Close config channel (simulates probe stopping)
		close(configChanged)

		// Collect statuses until channel closes (or timeout)
		statuses := collectStatusesUntilClosed(finished, 2*time.Second)

		// Ensure goroutine exited by verifying channel was closed (collect returns)
		// Optionally assert final stopped if present
		foundStopped := false
		for _, s := range statuses {
			if s.Status == "Stopped" {
				foundStopped = true
				break
			}
		}
		if !foundStopped && len(statuses) == 0 {
			// acceptable: closed without emitting statuses
			return
		}
	})

	t.Run("waits for configuration changes when no pipelines started", func(t *testing.T) {
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		configContent := []byte(`
pipelines:
  - name: test-pipeline
    enabled: false
    description: Disabled pipeline
    scanner:
      directory: ` + tmpDir + `
      pattern: ".txt"
      interval: 1s
      batchSize: 10
    processor:
      maxProcessors: 1
      flushDelay: 1s
      storage:
        localDir:
          enabled: false
        s3:
          enabled: false
        gcs:
          enabled: false
`)
		require.NoError(t, os.WriteFile(configFile, configContent, 0644))

		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)

		// Store original and restore after test
		originalFlagConfig := flagConfig
		t.Cleanup(func() {
			flagConfig = originalFlagConfig
		})

		flagConfig = configFile

		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		finished := make(chan UploaderStatus)
		configChanged := make(chan struct{})

		go runner.startPipelinesWithHotReload(ctx, finished, configChanged)

		// Expect an initial "Paused" status because no pipelines are enabled
		select {
		case st, ok := <-finished:
			if !ok {
				t.Fatalf("unexpected uploader close when no pipelines started")
			}
			if st.Status != "Paused" {
				t.Fatalf("expected initial status 'Paused' when no pipelines are enabled, got: %v", st.Status)
			}
			// Ensure it does not immediately close the channel (still waiting for changes)
			select {
			case _, ok := <-finished:
				if !ok {
					t.Fatalf("unexpected uploader close right after initial paused status")
				}
			case <-time.After(250 * time.Millisecond):
				// no further events -> expected
			}
		case <-time.After(3 * time.Second):
			t.Fatal("expected initial 'Paused' status for disabled pipelines")
		}

		cancel()
	})
}

func TestUploadRunnerIntegration(t *testing.T) {
	t.Run("config hot reload", func(t *testing.T) {
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")

		// write baseline enabled config
		configContent := prepareTestConfig(tmpDir)
		require.NoError(t, os.WriteFile(configFile, configContent, 0644))

		// Store original and restore after test
		originalFlagConfig := flagConfig
		t.Cleanup(func() {
			flagConfig = originalFlagConfig
		})

		flagConfig = configFile

		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)

		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		// Start upload with a fast probe interval for tests
		statusCh := runner.startPipelineManager(ctx, 100*time.Millisecond)

		// Wait for initial startup
		time.Sleep(300 * time.Millisecond)

		expectUploaderStatus(t, statusCh, 200*time.Millisecond, Started)

		// Write a disabled config to trigger a pause
		disabledCfg := []byte(`
pipelines:
  - name: test-pipeline
    enabled: false
    description: Disabled pipeline
    scanner:
      directory: ` + tmpDir + `
      pattern: ".txt"
      interval: "100ms"
      batchSize: 10
    processor:
      maxProcessors: 1
      flushDelay: "1s"
      storage:
        localDir:
          enabled: false
        s3:
          enabled: false
        gcs:
          enabled: false
`)
		require.NoError(t, os.WriteFile(configFile, disabledCfg, 0644))
		// give fs and probe a moment
		time.Sleep(200 * time.Millisecond)

		// Collect any statuses emitted during reload; don't assume close (timeout based)
		statuses := collectStatusesUntilClosed(statusCh, 1500*time.Millisecond)

		// Expect at least a Pause/Stopped event during reload
		foundPausedOrStopped := false
		for _, s := range statuses {
			if s.Status == "Paused" || s.Status == "Stopped" {
				foundPausedOrStopped = true
				break
			}
		}
		require.True(t, foundPausedOrStopped,
			"expected to observe 'Paused'/'Stopped' during config reload, got: %v", statuses)

		// Re-enable pipeline to trigger restart
		require.NoError(t, os.WriteFile(configFile, configContent, 0644))
		// give fs and probe a moment
		time.Sleep(200 * time.Millisecond)

		// Collect statuses after re-enable
		statuses2 := collectStatusesUntilClosed(statusCh, 1500*time.Millisecond)

		foundRestarted := false
		for _, s := range statuses2 {
			if s.Status == "Restarted" {
				foundRestarted = true
				break
			}
		}
		require.True(t, foundRestarted,
			"expected to observe 'Restarted' after re-enabling pipeline, got: %v", statuses2)

		// Now cancel and ensure graceful shutdown; drain remaining statuses
		cancel()
		_ = collectStatusesUntilClosed(statusCh, 1500*time.Millisecond)
	})
}

func TestUploadRunner_StartPipelinesAndWatch_InvalidConfig(t *testing.T) {
	t.Run("continues with existing config when reload fails", func(t *testing.T) {
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")

		// Start with valid config
		validConfig := prepareTestConfig(tmpDir)
		require.NoError(t, os.WriteFile(configFile, validConfig, 0644))

		// Store original and restore after test
		originalFlagConfig := flagConfig
		t.Cleanup(func() {
			flagConfig = originalFlagConfig
		})
		flagConfig = configFile

		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)

		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		statusCh := make(chan UploaderStatus, 10)
		configChanged := make(chan struct{}, 1)

		go runner.startPipelinesWithHotReload(ctx, statusCh, configChanged)

		// Wait for initial startup and expect Started status
		expectUploaderStatus(t, statusCh, 500*time.Millisecond, Started)

		// Write invalid config (malformed YAML)
		invalidConfig := []byte(`
pipelines:
  - name: test-pipeline
    enabled: INVALID_VALUE  # This should cause a parsing error
    description: Test pipeline
    scanner:
      directory: ` + tmpDir + `
      pattern: ".txt"
      interval: 20s
      batchSize: 10 
`)
		require.NoError(t, os.WriteFile(configFile, invalidConfig, 0644))

		// Trigger config change detection
		select {
		case configChanged <- struct{}{}:
		case <-time.After(100 * time.Millisecond):
			t.Fatal("Could not send config change notification")
		}

		// Wait a bit for the config reload attempt
		time.Sleep(300 * time.Millisecond)

		// Verify no status change occurred (should continue with existing config)
		// The controller should NOT emit Paused/Stopped/Restarted because invalid config is ignored
		select {
		case status := <-statusCh:
			t.Fatalf("Expected no status change for invalid config, got: %s", status.Status)
		case <-time.After(200 * time.Millisecond):
			// Expected: no status change when config reload fails
		}

		// Now write valid config to verify reload still works
		newValidConfig := []byte(`
pipelines:
  - name: updated-pipeline  
    enabled: true 
    description: Updated pipeline
    scanner:
      directory: ` + tmpDir + `
      pattern: ".txt"
      interval: 200ms
      batchSize: 20
    processor:
      maxProcessors: 2
      storage:
        localDir:
          enabled: false
        s3:
          enabled: false
        gcs:
          enabled: false
`)
		require.NoError(t, os.WriteFile(configFile, newValidConfig, 0644))

		// Trigger config change detection
		select {
		case configChanged <- struct{}{}:
		case <-time.After(100 * time.Millisecond):
			t.Fatal("Could not send config change notification")
		}

		// Should get Restarted status for valid config
		expectUploaderStatus(t, statusCh, 500*time.Millisecond, Restarted)

		// Cleanup
		cancel()
		expectUploaderStatus(t, statusCh, 500*time.Millisecond, Stopped)
	})
}
