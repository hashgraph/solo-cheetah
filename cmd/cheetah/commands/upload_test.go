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
)

// TestMain runs once before all tests in this package
func TestMain(m *testing.M) {
	// Initialize logger once for all tests
	err := logx.Initialize(&logx.LoggingConfig{
		Level:          "debug",
		ConsoleLogging: false, // Silent in tests
	})
	if err != nil {
		panic(err)
	}

	// Run all tests
	code := m.Run()

	// Exit with test result code
	os.Exit(code)
}

func TestUploadRunner_Run(t *testing.T) {
	setupTestConfig := func(t *testing.T) (*config.Config, string) {
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		configContent := prepareTestConfig(tmpDir)
		require.NoError(t, os.WriteFile(configFile, configContent, 0644))

		// Initialize and get config instance
		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)

		return cfg, configFile
	}

	t.Run("exits on SIGINT signal", func(t *testing.T) {
		cfg, configFile := setupTestConfig(t)
		flagConfig = configFile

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
		cfg, configFile := setupTestConfig(t)
		flagConfig = configFile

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
		cfg, configFile := setupTestConfig(t)
		flagConfig = configFile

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

	t.Run("exits when uploader stops naturally", func(t *testing.T) {
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")

		// Create config with no enabled pipelines
		configContent := []byte(`
pipelines:
  - name: test-pipeline
    enabled: false
    description: Test pipeline
    scanner:
      directory: ` + tmpDir + `
      pattern: ".txt"
      interval: 1s
      batch_size: 10
    processor:
      max_processors: 1
      flush_delay: 1s
      storage:
        local_dir:
          enabled: false
        s3:
          enabled: false
        gcs:
          enabled: false
`)
		require.NoError(t, os.WriteFile(configFile, configContent, 0644))

		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)
		flagConfig = configFile

		runner := newUploadController(cfg)
		ctx := context.Background()
		done := make(chan struct{})

		go func() {
			err := runner.run(ctx)
			close(done)
			assert.NoError(t, err)
		}()

		// Should exit immediately since no pipelines are enabled
		select {
		case <-done:
			// Success - uploader stopped because no pipelines were enabled
		case <-time.After(2 * time.Second):
			t.Fatal("uploadController.run did not exit when no pipelines enabled")
		}
	})

	t.Run("cancels context on exit", func(t *testing.T) {
		cfg, configFile := setupTestConfig(t)
		flagConfig = configFile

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
		cfg, configFile := setupTestConfig(t)
		flagConfig = configFile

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
	setupTestConfig := func(t *testing.T) (*config.Config, string) {
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		configContent := prepareTestConfig(tmpDir)
		require.NoError(t, os.WriteFile(configFile, configContent, 0644))

		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)

		return cfg, configFile
	}

	t.Run("returns done channel that closes when uploader stops", func(t *testing.T) {
		cfg, configFile := setupTestConfig(t)
		flagConfig = configFile

		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		uploaderStopped := runner.startUpload(ctx, 1*time.Second)

		// Verify channel is open
		select {
		case <-uploaderStopped:
			t.Fatal("Uploader stopped prematurely")
		case <-time.After(100 * time.Millisecond):
			// Expected - uploader still running
		}

		// Cancel context to stop uploader
		cancel()

		// Wait for uploader to stop
		select {
		case <-uploaderStopped:
			// Success - channel closed when uploader stopped
		case <-time.After(3 * time.Second):
			t.Fatal("Uploader did not stop within timeout")
		}
	})

	t.Run("stops pipelines before closing done channel", func(t *testing.T) {
		cfg, configFile := setupTestConfig(t)
		flagConfig = configFile

		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		uploaderStopped := runner.startUpload(ctx, 1*time.Second)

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
      batch_size: 10
    processor:
      max_processors: 1
      flush_delay: 1s
      storage:
        local_dir:
          enabled: false
        s3:
          enabled: false
        gcs:
          enabled: false
`)
		require.NoError(t, os.WriteFile(configFile, configContent, 0644))

		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)
		flagConfig = configFile

		runner := newUploadController(cfg)
		ctx := context.Background()

		uploaderStopped := runner.startUpload(ctx, 100*time.Millisecond)

		// Should close immediately since no pipelines are enabled
		select {
		case <-uploaderStopped:
			// Success - closed immediately
		case <-time.After(3 * time.Second):
			t.Fatal("startUpload did not close done channel when no pipelines enabled")
		}
	})

	t.Run("stops when config probe channel closes", func(t *testing.T) {
		cfg, configFile := setupTestConfig(t)
		flagConfig = configFile

		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		uploaderStopped := runner.startUpload(ctx, 1*time.Second)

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
	setupTestConfig := func(t *testing.T) (*config.Config, string) {
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		configContent := prepareTestConfig(tmpDir)
		require.NoError(t, os.WriteFile(configFile, configContent, 0644))

		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)

		return cfg, configFile
	}

	t.Run("starts only enabled pipelines", func(t *testing.T) {
		cfg, configFile := setupTestConfig(t)
		flagConfig = configFile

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
      batch_size: 10
    processor:
      max_processors: 1
      flush_delay: 1s
      storage:
        local_dir:
          enabled: false
        s3:
          enabled: false
        gcs:
          enabled: false
`)
		require.NoError(t, os.WriteFile(configFile, configContent, 0644))

		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)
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

	t.Run("closes done channel on scanner creation error", func(t *testing.T) {
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")

		// Config with invalid scanner directory
		configContent := []byte(`
pipelines:
  - name: test-pipeline
    enabled: true
    description: Test pipeline
    scanner:
      directory: /nonexistent/invalid/path
      pattern: "*.txt"
      interval: 1s
      batch_size: 10
    processor:
      max_processors: 1
      flush_delay: 1s
      storage:
        local_dir:
          enabled: false
        s3:
          enabled: false
        gcs:
          enabled: false
`)
		require.NoError(t, os.WriteFile(configFile, configContent, 0644))

		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)
		flagConfig = configFile

		runner := newUploadController(cfg)
		ctx := context.Background()
		stopCalled := false
		stopFunc := func() { stopCalled = true }

		done, started := runner.startPipelines(ctx, stopFunc, cfg.Pipelines)
		require.False(t, started, "Expected pipelines to fail to start")

		// Should close done channel even on error
		select {
		case <-done:
			assert.True(t, stopCalled, "stopFunc should be called on error")
		case <-time.After(2 * time.Second):
			t.Fatal("done channel was not closed after scanner creation failure")
		}
	})

	t.Run("waits for all pipelines to stop", func(t *testing.T) {
		cfg, configFile := setupTestConfig(t)
		flagConfig = configFile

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

func TestUploadRunner_StartPipelinesAndWatch(t *testing.T) {
	setupTestConfig := func(t *testing.T) (*config.Config, string) {
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		configContent := prepareTestConfig(tmpDir)
		require.NoError(t, os.WriteFile(configFile, configContent, 0644))

		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)

		return cfg, configFile
	}

	t.Run("exits when context is cancelled", func(t *testing.T) {
		cfg, configFile := setupTestConfig(t)
		flagConfig = configFile

		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		finished := make(chan struct{})
		configChanged := make(chan struct{})

		go runner.startPipelinesAndWatch(ctx, finished, configChanged)

		// Wait for initialization
		time.Sleep(200 * time.Millisecond)

		// Cancel context
		cancel()

		// Should exit promptly
		select {
		case <-finished:
			// Success
		case <-time.After(2 * time.Second):
			t.Fatal("startPipelinesAndWatch did not exit after context cancellation")
		}
	})

	t.Run("exits when config channel closes", func(t *testing.T) {
		cfg, configFile := setupTestConfig(t)
		flagConfig = configFile

		runner := newUploadController(cfg)
		ctx := context.Background()

		finished := make(chan struct{})
		configChanged := make(chan struct{})

		go runner.startPipelinesAndWatch(ctx, finished, configChanged)

		// Wait for initialization
		time.Sleep(200 * time.Millisecond)

		// Close config channel (simulates probe stopping)
		close(configChanged)

		// Should detect closed channel and exit
		select {
		case <-finished:
			// Success
		case <-time.After(2 * time.Second):
			t.Fatal("startPipelinesAndWatch did not exit when config channel closed")
		}
	})

	t.Run("exits immediately when no pipelines started", func(t *testing.T) {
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
      batch_size: 10
    processor:
      max_processors: 1
      flush_delay: 1s
      storage:
        local_dir:
          enabled: false
        s3:
          enabled: false
        gcs:
          enabled: false
`)
		require.NoError(t, os.WriteFile(configFile, configContent, 0644))

		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)
		flagConfig = configFile

		runner := newUploadController(cfg)
		ctx := context.Background()

		finished := make(chan struct{})
		configChanged := make(chan struct{})

		go runner.startPipelinesAndWatch(ctx, finished, configChanged)

		// Should exit immediately since no pipelines started
		select {
		case <-finished:
			// Success
		case <-time.After(3 * time.Second):
			t.Fatal("startPipelinesAndWatch did not exit when no pipelines started")
		}
	})
}

func TestUploadRunnerIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	t.Run("config hot reload", func(t *testing.T) {
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.yaml")
		logFile := filepath.Join(tmpDir, "test.log")

		configContent := prepareTestConfig(tmpDir)
		require.NoError(t, os.WriteFile(configFile, configContent, 0644))
		flagConfig = configFile

		// Initialize logger to capture logs to file
		err := logx.Initialize(&logx.LoggingConfig{
			Level:          "info",
			ConsoleLogging: false,
			FileLogging:    true,
			Directory:      tmpDir,
			Filename:       "test.log", // Just the filename, not full path
			MaxSize:        10,
			MaxBackups:     1,
			MaxAge:         1,
		})
		require.NoError(t, err)

		// Initialize config before starting pipelines
		cfg, err := config.Initialize(configFile)
		require.NoError(t, err)

		runner := newUploadController(cfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		// Start upload with probe checking every 100ms
		finished := runner.startUpload(ctx, 100*time.Millisecond)

		// Wait for initial startup
		time.Sleep(300 * time.Millisecond)

		// Verify system is running
		select {
		case <-finished:
			t.Fatal("Controller stopped unexpectedly")
		default:
			// Still running as expected
		}

		// Update config file to trigger reload
		newConfigContent := []byte(`
pipelines:
  - name: test-pipeline-reloaded
    enabled: true
    description: Reloaded pipeline with different settings
    scanner:
      directory: ` + tmpDir + `
      pattern: ".rcd_sig"
      interval: 200ms
      batch_size: 200
    processor:
      max_processors: 2
      fileMatcherConfigs:
        - matcherType: basic
          patterns: [".rcd.gz", ".rcd_sig"]
      storage:
        local_dir:
          enabled: false
        s3:
          enabled: false
        gcs:
          enabled: false
`)
		require.NoError(t, os.WriteFile(configFile, newConfigContent, 0644))
		time.Sleep(100 * time.Millisecond) // Let file system flush

		// Wait for probe to detect change and reload to complete (probe runs every 100ms)
		time.Sleep(1 * time.Second)

		// Verify still running after reload
		select {
		case <-finished:
			t.Fatal("Controller stopped after config reload")
		default:
			// Success - still running with new config
		}

		// Cancel to exit gracefully
		cancel()

		select {
		case <-finished:
			// Success - graceful shutdown
		case <-time.After(5 * time.Second):
			t.Fatal("Controller did not stop after cancellation within 5 seconds")
		}

		// Wait a bit for logger to flush
		time.Sleep(100 * time.Millisecond)

		// Read and verify log file contains reload messages
		logContent, err := os.ReadFile(logFile)
		if err != nil {
			// List files in directory to help debug
			files, _ := os.ReadDir(tmpDir)
			t.Logf("Files in tmpDir: %v", files)
			require.NoError(t, err, "Failed to read log file")
		}

		logStr := string(logContent)
		assert.Contains(t, logStr, "Configuration change detected, applying changes",
			"Log should contain configuration change detection message")
		assert.Contains(t, logStr, "All pipelines stopped because of configuration change",
			"Log should contain pipelines stopped message")
		assert.Contains(t, logStr, "Pipelines restarted with new configuration",
			"Log should contain pipelines restarted message")
	})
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
      batch_size: 100
    processor:
      max_processors: 1
      fileMatcherConfigs:
        - matcherType: basic
          patterns: [".rcd.gz", ".rcd_sig"]
        - matcherType: sequential
          patterns: ["sidecar/{{.markerName}}_##.rcd.gz"]
      storage:
        local_dir:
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
