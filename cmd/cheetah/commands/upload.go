package commands

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/rs/zerolog"
	"github.com/spf13/cobra"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/internal/processor"
	"golang.hedera.com/solo-cheetah/internal/scanner"
	"golang.hedera.com/solo-cheetah/internal/storage"
	"golang.hedera.com/solo-cheetah/pkg/logx"
	"golang.hedera.com/solo-cheetah/pkg/sniff"
)

// Status represents the current state of the uploader pipelines.
type Status string

const Started Status = "Started"
const Stopped Status = "Stopped"
const Paused Status = "Paused"
const Restarted Status = "Restarted"

func (s Status) String() string {
	return string(s)
}

// UploaderStatus is a struct that encapsulates the status of the uploader pipelines.
type UploaderStatus struct {
	Status Status
}

// reportStatus sends the current status of the uploader pipelines to the provided channel.
func reportStatus(ch chan UploaderStatus, status Status) {
	select {
	case ch <- UploaderStatus{Status: status}:
	default:
		logx.As().Warn().Str("status", status.String()).Msg("Status channel full, dropping status")
	}
}

// drainChannel consumes all remaining status updates from the channel until it is closed.
func drainChannel(ch chan UploaderStatus) {
	// Drain uploaderStatus until closed so we wait for the uploader to finish.
	// Keep a small summary to avoid noisy logs while providing useful final context.
	count := 0
	var last UploaderStatus
	for st := range ch {
		count++
		last = st
		// keep detailed trace per-event (buffered channel prevents blocking)
		logx.As().Trace().
			Int("received_count", count).
			Str("status", st.Status.String()).
			Msg("uploader status event")
	}

	if count > 0 {
		// channel closed: emit a concise summary
		logx.As().Info().
			Int("total_status_events", count).
			Str("last_status", last.Status.String()).
			Msg("uploader status channel closed; uploader terminated")
	}
}

var uploadCmd = &cobra.Command{
	Use:   "upload",
	Short: "Upload files to a remote storage",
	Long:  "Upload files to a remote storage",
	PreRunE: func(cmd *cobra.Command, args []string) error {
		// Validate that config flag is provided
		if flagConfig == "" {
			return fmt.Errorf("required flag \"config\" not set")
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := cmd.ParseFlags(args); err != nil {
			return fmt.Errorf("failed to parse flags: %w", err)
		}

		if cmd.Context() == nil {
			return fmt.Errorf("command context is nil")
		}

		// Initialize configuration and get instance
		cfg, err := config.Initialize(flagConfig)
		if err != nil {
			return err
		}

		// Initialize logging with configuration
		if cfg.Log != nil {
			err = logx.Initialize(*cfg.Log)
		}
		if err != nil {
			return err
		}

		logx.As().Info().Msg("Starting cheetah upload...")

		return newUploadController(cfg).run(cmd.Context())
	},
}

// uploadController manages the lifecycle of all upload pipelines and handles configuration reloads.
// It coordinates Scanner, Processor, and Storage components for each pipeline.
//
// Responsibilities:
//   - Initializes and starts upload pipelines based on configuration
//   - Monitors configuration file for changes (hot reload)
//   - Gracefully stops and restarts pipelines when configuration changes
//   - Handles OS signals (SIGINT, SIGTERM) for graceful shutdown
//   - Manages pipeline lifecycle (start, run, stop)
//
// The naming pattern (uploadController) allows for future extensibility:
//   - downloadController: could manage download operations
//   - syncController: could handle bidirectional synchronization
//   - migrationController: could manage data migration workflows
type uploadController struct {
	cfg      *config.Config
	cfgMux   sync.RWMutex // protects cfg during hot reload
	profiler *sniff.Sniffer
}

// newUploadController creates a new instance of uploadController with the given configuration.
// This supports dependency injection pattern, allowing tests to pass custom configs
// without relying on global state.
//
// Parameters:
//   - cfg: Configuration instance to use for this controller
//
// Returns:
//   - *uploadController: a new upload controller instance
func newUploadController(cfg *config.Config) *uploadController {
	return &uploadController{
		cfg: cfg,
	}
}

// run is the main entry point for the upload controller.
// It handles the complete lifecycle: initialization, pipeline management, and graceful shutdown.
//
// The method handles:
//   - Parsing and validating the --config-check-interval flag
//   - Starting configuration probe for hot reload capability
//   - Starting upload pipelines with configuration monitoring
//   - Listening for OS signals (SIGINT/SIGTERM) for graceful shutdown
//   - Context cancellation for coordinated shutdown
//
// Parameters:
//   - ctx: Context for cancellation and timeout control
//
// Returns:
//   - error: any error encountered during initialization or shutdown
//
// Flow:
//  1. Parse and validate config-check-interval flag
//  2. Start config probe to monitor configuration changes
//  3. Start pipeline manager with hot reload capability
//  4. Wait for OS signal (SIGINT/SIGTERM) or context cancellation
//  5. Gracefully shutdown all components
func (uc *uploadController) run(ctx context.Context) error {
	defer func() {
		if r := recover(); r != nil {
			logx.As().Error().Interface("panic", r).Msg("Recovered from panic in upload controller")
		}
	}()

	ctx, cancelFunc := context.WithCancel(ctx)
	defer cancelFunc()

	// Handle OS signals for graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh) // Stop signal notification on exit

	// Parse config check interval from flag
	configCheckInterval, err := time.ParseDuration(flagConfigCheckInterval)
	if err != nil {
		return fmt.Errorf("invalid config-check-interval '%s': %w", flagConfigCheckInterval, err)
	}

	if configCheckInterval <= 0 {
		return fmt.Errorf("config-check-interval must be positive, got: %v", configCheckInterval)
	}

	// Initialize pipeline management system with hot reload capability
	// buffered so status sends from inner goroutines do not block
	statusCh := make(chan UploaderStatus, 50)

	// Create config probe to watch for configuration changes
	uc.cfgMux.RLock()
	probe := config.NewChangeProbe(uc.cfg)
	uc.cfgMux.RUnlock()

	// start config probe to watch for configuration changes
	configChangedCh := make(chan struct{}, 1)
	go probe.ProbeChanges(ctx, configCheckInterval, configChangedCh)

	// start pipeline manager to handle config changes and pipeline lifecycle
	go uc.startPipelinesWithHotReload(ctx, statusCh, configChangedCh)

	logx.As().Info().Msg("Upload controller is running. Press Ctrl+C to stop.")

	// Wait for signal or context cancellation
	select {
	case s := <-sigCh:
		logx.As().Info().
			Str("signal", s.String()).
			Msg("Received exit signal, stopping pipelines...")
		cancelFunc() // cancel context to stop upload controller
	case <-ctx.Done():
		logx.As().Info().Msg("Context cancelled externally; initiating shutdown")
	}

	logx.As().Info().Msg("Waiting for upload controller to finish shutdown...")
	drainChannel(statusCh)

	return nil
}

// startPipelinesWithHotReload manages the complete lifecycle of all configured pipelines
// and implements the hot reload functionality.
//
// This method:
//  1. Starts all enabled pipelines from the current configuration
//  2. Monitors the configChanged channel for configuration file changes
//  3. When a change is detected:
//     a. Stops all running pipelines gracefully
//     b. Reloads the configuration from disk
//     c. Restarts all pipelines with the new configuration
//  4. Continues monitoring until context cancellation or probe shutdown
//
// The method ensures graceful shutdown by:
//   - Cancelling pipeline contexts on configuration change
//   - Waiting for all pipelines to stop before reloading
//   - Closing the finished channel only after all cleanup is complete
//
// Parameters:
//   - ctx: Parent context for overall lifecycle control
//   - finished: Channel to close when this method fully exits (signals completion)
//   - configChanged: Channel that receives signals when configuration changes are detected
//
// Hot Reload Process:
//  1. Config probe detects file change → sends signal on configChanged
//  2. Cancel pipeline context → pipelines begin graceful shutdown
//  3. Wait for pipelinesDone → ensures all pipelines stopped
//  4. Reload configuration from disk
//  5. Create new pipeline context
//  6. Start all pipelines with new configuration
//  7. Continue monitoring for next change
//
// Context Cancellation:
//   - If ctx is cancelled: stops monitoring, triggers cleanup via defer
//   - If configChanged is closed: probe stopped, triggers cleanup via defer
func (uc *uploadController) startPipelinesWithHotReload(ctx context.Context, statusCh chan UploaderStatus, configChanged chan struct{}) {
	var ctxPipeline context.Context
	var cancelPipelineCtx context.CancelFunc
	var pipelinesDone chan struct{} // closed when all pipelines have stopped
	var pipelineStarted bool
	logger := logx.As()

	defer func() {
		logger.Info().Msg("Upload controller shutting down, stopping all pipelines...")
		if cancelPipelineCtx != nil {
			cancelPipelineCtx() // stop all pipelines
		}

		logger.Info().Msg("Waiting for pipelines to stop...")
		if pipelinesDone != nil {
			<-pipelinesDone // Wait for pipelines to finish (receive final status)
		}

		logger.Info().Msg("All pipelines stopped, upload controller shutdown complete")

		// stop profiler if running
		uc.stopProfiler(logger)

		// send final stopped status if possible (non-blocking due to buffer)
		reportStatus(statusCh, Stopped)

		logger.Info().Msg("Closing uploader status channel")
		close(statusCh)
	}()

	uc.cfgMux.RLock()
	pipelines := uc.cfg.Pipelines
	profiling := uc.cfg.Profiling
	loggingCfg := uc.cfg.Log
	uc.cfgMux.RUnlock()

	uc.startProfiler(ctx, profiling, logger)

	// start all pipelines
	ctxPipeline, cancelPipelineCtx = context.WithCancel(ctx)
	pipelinesDone, pipelineStarted = uc.startPipelines(ctxPipeline, cancelPipelineCtx, pipelines)
	if pipelineStarted {
		reportStatus(statusCh, Started)
		logger.Info().Msg("Uploader pipelines started successfully")
	} else {
		reportStatus(statusCh, Paused)
		logger.Warn().Msg("Uploader pipelines paused; waiting for configuration changes...")
	}

	// listen for configuration changes
	for {
		select {
		case <-ctx.Done():
			logger.Trace().Msg("Upload controller stopping due to context cancellation")
			return
		case _, ok := <-configChanged:
			if !ok {
				// Channel closed, probe stopped
				logger.Trace().Msg("Config probe channel closed, upload controller stopping")
				return
			}

			logger.Info().Msg("Configuration change detected, applying changes...")

			// Try to parse and reload configuration
			uc.cfgMux.RLock()
			configPath := uc.cfg.Path
			uc.cfgMux.RUnlock()
			newCfg, err := config.Initialize(configPath)
			if err != nil {
				logx.As().Error().Err(err).Msg("Failed to initialize config, continuing with existing config")
				continue
			}

			// Stop all pipelines before applying new configuration
			if cancelPipelineCtx != nil {
				cancelPipelineCtx()
			}
			if pipelinesDone != nil {
				<-pipelinesDone // Wait for all pipelines to actually stop
			}

			// Update controller's config with mutex protection
			uc.cfgMux.Lock()
			uc.cfg = newCfg
			pipelines = newCfg.Pipelines
			profiling = newCfg.Profiling
			loggingCfg = newCfg.Log
			uc.cfgMux.Unlock()

			logger.Info().
				Str("config-path", newCfg.Path).
				Str("hash", newCfg.Hash).
				Msg("Reloaded configuration change, attempting to restart pipelines with new config")

			// reinitialize logger
			if loggingCfg != nil {
				err = logx.Initialize(*loggingCfg)
				if err != nil {
					logger.Error().Err(err).Msg("Failed to re-initialize logger after config reload; continuing with existing logger configuration")
				} else {
					logger = logx.As()
					logger.Info().Msg("Logger re-initialized with new configuration")
				}
			}

			// restart profiler with new configuration
			uc.startProfiler(ctx, profiling, logger)

			// restart all pipelines with new configuration
			ctxPipeline, cancelPipelineCtx = context.WithCancel(ctx)
			pipelinesDone, pipelineStarted = uc.startPipelines(ctxPipeline, cancelPipelineCtx, pipelines)
			if pipelineStarted {
				reportStatus(statusCh, Restarted)
				logger.Info().Msg("Uploader pipelines restarted successfully")
			} else {
				reportStatus(statusCh, Paused)
				logger.Warn().Msg("Uploader pipelines paused; waiting for configuration changes...")
			}
		}
	}
}

// Context-aware sleep helper
func sleepWithContext(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()

	select {
	case <-timer.C:
		return true // completed normally
	case <-ctx.Done():
		return false // context cancelled
	}
}

func (uc *uploadController) startProfiler(ctx context.Context, profiling *sniff.ProfilingConfig, logger *zerolog.Logger) {
	// stop existing profiler if running and wait for it to fully release resources
	// This is critical for hot reload - we must wait for ports to be released
	// before attempting to start a new profiler instance
	// Note: stopProfiler() is synchronous and can take up to 30s (port release timeout)
	uc.stopProfiler(logger)

	// start profiling with new configuration if enabled
	if profiling != nil && profiling.Enabled {
		// Create a single Sniffer instance and retry starting it
		// Sniffer is now reusable - Stop() clears resources, Start() reinitializes
		sniffer := sniff.New(*profiling)

		// Retry profiling start with context-aware backoff
		// Retries handle edge cases like brief OS-level delays in port release
		maxRetries := 2
		retryDelay := 1 * time.Second
		var err error

		for attempt := 1; attempt <= maxRetries; attempt++ {
			err = sniffer.Start(ctx)
			if err == nil {
				// Success - assign to controller and exit
				uc.profiler = sniffer
				logger.Info().Msg("Profiler started successfully with new configuration")
				break
			}

			// Failed attempt - Start() already called Stop() internally on failure,
			// clearing resources and waiting for all goroutines to finish.
			// The WaitGroup in Stop() ensures complete cleanup before retry.
			// We can safely retry with the same instance.

			logger.Warn().
				Err(err).
				Int("attempt", attempt).
				Int("maxRetries", maxRetries).
				Dur("next_retry_delay", retryDelay).
				Msg("Failed to start profiler, retrying...")

			if attempt < maxRetries {
				if !sleepWithContext(ctx, retryDelay) {
					logger.Info().Msg("Context cancelled during profiler retry backoff")
					return
				}
				retryDelay *= 2 // 1s → 2s (total retry window: ~3s)
			}
		}

		if err != nil {
			logger.Error().Err(err).Msg("Failed to start profiler after all retry attempts; profiling will be disabled until next successful reload")
			// uc.profiler remains nil - no assignment on failure
		}
	} else {
		logger.Info().Msg("Profiling disabled in new configuration")
	}
}

// stopProfiler stops the current profiler instance if running
func (uc *uploadController) stopProfiler(logger *zerolog.Logger) {
	if uc.profiler != nil {
		logger.Info().Msg("Stopping existing profiler and waiting for ports to be released...")
		uc.profiler.Stop() // fully synchronous - waits for port release (up to the 5s default or configured timeout)
		uc.profiler = nil
		logger.Info().Msg("Existing profiler stopped and ports released")
	} else {
		logger.Debug().Msg("No existing profiler to stop")
	}
}

// startPipelines initializes and starts all enabled pipelines from the current configuration.
// Each pipeline runs in its own goroutine, processing files independently.
//
// For each enabled pipeline, this method:
//  1. Logs pipeline configuration details
//  2. Creates a Scanner to monitor directories for marker files
//  3. Prepares Processors with configured storage backends
//  4. Launches the pipeline in a separate goroutine
//
// The method uses a WaitGroup to track all pipeline goroutines and ensures proper cleanup.
// If any pipeline fails during initialization or execution, all pipelines are cancelled.
//
// Parameters:
//   - ctx: Context for pipeline lifecycle control (cancelled on shutdown or error)
//   - cancelCtx: Function to cancel all pipelines (called on error or no pipelines started)
//
// Returns:
//   - chan struct{}: Channel that is closed when all pipelines have stopped
//   - bool: true if at least one pipeline was started successfully, false otherwise
//
// Error Handling:
//   - If scanner creation fails: cancels all pipelines, returns (done, false)
//   - If processor preparation fails: cancels all pipelines, returns (done, false)
//   - If no pipelines are enabled: cancels context, returns (done, false)
//   - If a running pipeline errors: cancels all other pipelines via cancelCtx
//
// The returned channel (done) is always closed via defer, making it safe to wait on
// regardless of success or failure paths.
//
// Example Configuration Check:
//
//	If pipeline.Enabled == false, the pipeline is skipped with a warning log
func (uc *uploadController) startPipelines(ctx context.Context, cancelCtx context.CancelFunc, pipelines []*config.PipelineConfig) (chan struct{}, bool) {
	var wg sync.WaitGroup
	done := make(chan struct{})
	totalStarted := 0
	var pipelineIds []string

	// Signal channel: closed when we're done adding to WaitGroup
	// This prevents race conditions by ensuring wg.Wait() is never called
	// concurrently with wg.Add()
	ready := make(chan struct{})

	// Start goroutine immediately to handle cleanup on all paths (success/error)
	// The goroutine waits for the "ready" signal before calling wg.Wait()
	go func() {
		<-ready   // Block until we signal that all wg.Add() calls are done
		wg.Wait() // Now safe to wait - no more wg.Add() calls will happen

		close(done) // Always close done, regardless of error path
	}()

	for _, p := range pipelines {
		pipeline := *p // make a local copy to avoid race conditions with config reloads

		if !pipeline.Enabled {
			logx.As().Warn().Str("pipeline", pipeline.Name).Msg("Pipeline disabled")
			continue
		}

		logx.As().Info().
			Str("pipeline", pipeline.Name).
			Int("total_processors", pipeline.Processor.MaxProcessors).
			Str("description", pipeline.Description).
			Str("scanner_directory", pipeline.Scanner.Directory).
			Str("scanner_pattern", pipeline.Scanner.Pattern).
			Str("scanner_interval", pipeline.Scanner.Interval).
			Int("scanner_batch_size", pipeline.Scanner.BatchSize).
			Int("max_processors", pipeline.Processor.MaxProcessors).
			Str("flush_delay", pipeline.Processor.FlushDelay).
			Str("matchers", fmt.Sprintf("%s", pipeline.Processor.FileMatcherConfigs)).
			Msg("Starting pipeline")

		// Create scanner
		sc, err := scanner.NewScanner(fmt.Sprintf("scanner-%s", pipeline.Name),
			pipeline.Scanner.Directory, pipeline.Scanner.Pattern, pipeline.Scanner.BatchSize)
		if err != nil {
			logx.As().Error().Err(err).Str("pipeline", pipeline.Name).Msg("Failed to create scanner")
			cancelCtx()  // Trigger shutdown of other pipelines
			close(ready) // Signal goroutine even on error
			return done, false
		}

		// Prepare processors
		pc, err := uc.prepareProcessors(ctx, pipeline)
		if err != nil {
			logx.As().Error().Err(err).Str("pipeline", pipeline.Name).Msg("Failed to prepare processor dependencies")
			cancelCtx()  // Trigger shutdown of other pipelines
			close(ready) // Signal goroutine even on error
			return done, false
		}

		// Start pipeline in a separate goroutine
		// Pass pipeline config by value to avoid race conditions with config reloads
		wg.Add(1)
		go func(c context.Context, p config.PipelineConfig, s core.Scanner, ps []core.Processor) {
			defer wg.Done()
			defer func() {
				for _, proc := range ps {
					if err := proc.Close(); err != nil {
						logx.As().Warn().Err(err).
							Str("processor", proc.Info()).
							Msg("Failed to close processor resources")
					}
				}
			}()
			// Use local error variable to avoid race condition with other goroutines
			pipelineErr := uc.startPipeline(c, &p, s, ps)
			if pipelineErr != nil {
				logx.As().Error().Stack().Err(pipelineErr).Msg("Stopping all pipelines because of error")
				cancelCtx() // cancel all pipelines if one fails
			}
		}(ctx, pipeline, sc, pc) // must pass by value to avoid race conditions

		totalStarted++
		pipelineIds = append(pipelineIds, pipeline.Name)
	}

	if totalStarted == 0 {
		logx.As().Warn().Msg("No pipelines started")
		cancelCtx()  // No pipelines to run, cancel context to avoid hanging
		close(ready) // Signal goroutine even when no pipelines
		return done, false
	}

	close(ready) // Signal goroutine: all wg.Add() calls complete, safe to proceed
	return done, true
}

// prepareProcessors creates and initializes all processors for a given pipeline.
// Each processor is configured with enabled storage backends (S3, GCS, Local Directory).
//
// The method creates maxProcessors instances, where each processor can upload to
// multiple storage backends in parallel. The number of processors determines the
// level of parallelism for marker file processing.
//
// For each processor instance:
//  1. Initializes enabled storage backends:
//     - LocalDir: Local directory storage (if enabled)
//     - S3: AWS S3 or S3-compatible storage (if enabled)
//     - GCS: Google Cloud Storage via S3 compatibility (if enabled)
//  2. Creates a Processor with the configured storage handlers
//  3. Each processor gets a unique ID: "processor-{index}-{pipeline-name}"
//
// Storage Backend Initialization:
//   - Uses pipeline.Scanner.Directory as the root directory for all storages
//   - Applies retry configuration from pipeline.Processor.Retry
//   - Each storage handler gets a unique ID for logging
//
// Parameters:
//   - pc: Pipeline configuration containing processor and storage settings
//
// Returns:
//   - []core.Processor: Slice of initialized processors ready to process marker files
//   - error: Any error encountered during storage or processor initialization
//
// Example:
//
//	If maxProcessors = 4 and S3 is enabled:
//	  - Creates 4 processor instances
//	  - Each processor has its own S3 storage handler
//	  - All 4 processors can upload to S3 in parallel
func (uc *uploadController) prepareProcessors(ctx context.Context, pc config.PipelineConfig) ([]core.Processor, error) {
	// initialize processors
	var processors []core.Processor
	for i := 0; i < pc.Processor.MaxProcessors; i++ {
		var targets []processor.Target

		if pc.Processor.Storage.LocalDir.Enabled {
			localDir, err := storage.NewLocalDir(fmt.Sprintf("dir-%d-%s", i, pc.Name),
				*pc.Processor.Storage.LocalDir, *pc.Processor.Retry, pc.Scanner.Directory)
			if err != nil {
				return nil, fmt.Errorf("failed to create LocalDir storage: %w", err)
			}

			err = localDir.Initialize(ctx, storage.MaxStorageCreationAttempts) // Initialize client (e.g., create directory, validate permissions)
			if err != nil {
				return nil, fmt.Errorf("failed to initialize LocalDir storage: %w", err)
			}

			targets = append(targets, processor.Target{Storage: localDir, Converters: pc.Processor.Storage.LocalDir.Converters,
				KeyLayout: pc.Processor.Storage.LocalDir.KeyLayout})
		}

		if pc.Processor.Storage.S3.Enabled {
			s3, err := storage.NewS3(fmt.Sprintf("s3-%d-%s", i, pc.Name),
				*pc.Processor.Storage.S3, *pc.Processor.Retry, pc.Scanner.Directory)
			if err != nil {
				return nil, fmt.Errorf("failed to create S3 storage: %w", err)
			}

			err = s3.Initialize(ctx, storage.MaxStorageCreationAttempts) // Initialize client (e.g., establish connection, validate credentials)
			if err != nil {
				return nil, fmt.Errorf("failed to initialize S3 storage: %w", err)
			}

			targets = append(targets, processor.Target{Storage: s3, Converters: pc.Processor.Storage.S3.Converters})
		}

		if pc.Processor.Storage.GCS.Enabled {
			gcs, err := storage.NewGCSWithS3(fmt.Sprintf("gcs-%d-%s", i, pc.Name),
				*pc.Processor.Storage.GCS, *pc.Processor.Retry, pc.Scanner.Directory)
			if err != nil {
				return nil, fmt.Errorf("failed to create GCS storage: %w", err)
			}

			err = gcs.Initialize(ctx, storage.MaxStorageCreationAttempts) // Initialize client (e.g., establish connection, validate credentials)
			if err != nil {
				return nil, fmt.Errorf("failed to initialize GCS storage: %w", err)
			}

			targets = append(targets, processor.Target{Storage: gcs, Converters: pc.Processor.Storage.GCS.Converters})
		}

		if pc.Processor.Storage.Blob.Enabled {
			b, err := storage.NewBlob(ctx, fmt.Sprintf("blob-%d-%s", i, pc.Name),
				*pc.Processor.Storage.Blob, pc.Scanner.Directory)
			if err != nil {
				return nil, fmt.Errorf("failed to create Blob storage: %w", err)
			}

			err = b.Initialize(ctx, storage.MaxStorageCreationAttempts)
			if err != nil {
				return nil, fmt.Errorf("failed to initialize Blob storage: %w", err)
			}

			targets = append(targets, processor.Target{Storage: b, Converters: pc.Processor.Storage.Blob.Converters,
				KeyLayout: pc.Processor.Storage.Blob.KeyLayout})
		}

		if len(targets) == 0 {
			logx.As().Warn().
				Str("pipeline", pc.Name).
				Int("processor", i).
				Msg("No storage backends enabled for processor — uploads will have no destinations")
		}

		p, err := processor.NewProcessor(fmt.Sprintf("processor-%d-%s", i, pc.Name), targets, pc.Processor)
		if err != nil {
			return nil, fmt.Errorf("failed to create processor: %w", err)
		}

		processors = append(processors, p)
	}

	return processors, nil
}

// startPipeline runs a single pipeline's processing loop.
// This is the main execution loop for a pipeline that continuously:
//  1. Scans for marker files
//  2. Processes found markers in parallel
//  3. Waits for the configured interval
//  4. Repeats until context cancellation or error
//
// Processing Flow:
//  1. Scanner finds marker files and sends them to a channel
//  2. For each marker file, N processors run in parallel (maxProcessors)
//  3. Each processor uses file matchers to find related files
//  4. Related files are uploaded to all enabled storage backends
//  5. All processors complete before starting next scan cycle
//
// The method creates a shared error channel for all processors to report errors.
// The channel is closed only after all processors complete, ensuring proper synchronization.
//
// Parameters:
//   - ctx: Context for pipeline lifecycle control (cancellation stops the loop)
//   - cfg: Pipeline configuration (name, scanner settings, stop behavior)
//   - scanner: Scanner instance that finds marker files
//   - processors: Slice of processor instances that handle marker files in parallel
//
// Returns:
//   - error: Returns error if:
//   - Scanner interval parsing fails
//   - Pipeline encounters error and stopOnError is true
//   - Context is cancelled (returns nil for graceful shutdown)
//
// Error Handling:
//   - If stopOnError is true: returns error immediately, pipeline stops
//   - If stopOnError is false: logs error, continues processing
//   - All errors are collected from the error channel
//
// Poll Behavior:
//   - If flagPoll is true: continuous processing with interval delays
//   - If flagPoll is false: processes once and exits (one-time batch mode)
//
// Context Cancellation:
//   - Checked at the beginning of each loop iteration
//   - Returns nil for clean shutdown
//   - Processors also receive the context and stop gracefully
func (uc *uploadController) startPipeline(ctx context.Context, cfg *config.PipelineConfig,
	scanner core.Scanner, processors []core.Processor) error {

	delay, err := time.ParseDuration(cfg.Scanner.Interval)
	if err != nil {
		return fmt.Errorf("error parsing watch interval: %w", err)
	}

	logx.As().Info().
		Str("pipeline", cfg.Name).
		Str("root_dir", cfg.Scanner.Directory).
		Str("marker_pattern", cfg.Scanner.Pattern).
		Msg("Pipeline started")

	for {
		ech := make(chan error, 1) // Shared error channel for the pipeline, it is closed after all processors are done
		select {
		case <-ctx.Done():
			return nil
		default:
			var pwg sync.WaitGroup

			// Scan files
			items := scanner.Scan(ctx, ech)

			// Process files
			for _, pc := range processors {
				pwg.Add(1) // Add a wait group for each processor
				go func(p core.Processor) {
					defer pwg.Done() // Ensure the wait group is done when the processor finishes
					p.Process(ctx, items, ech)
					logx.As().Trace().
						Str("pipeline", cfg.Name).
						Str("processor", p.Info()).
						Msg("Processor completed")
				}(pc)
			}

			// Wait for all processors to finish
			go func() {
				logx.As().Trace().
					Str("pipeline", cfg.Name).
					Msg("Waiting for processors to finish...")

				pwg.Wait() // Wait for all processors to complete

				logx.As().Trace().
					Str("pipeline", cfg.Name).
					Msg("All processors finished")

				close(ech) // Close the error channel after all processors are done
			}()

			errorFound := false
			// Store logger for hot path - error loop may iterate many times
			logger := logx.As()
			for err := range ech {
				if err != nil {
					errorFound = true
					logger.Error().
						Str("pipeline", cfg.Name).
						Err(err).Msg("Error occurred in pipeline")
				}
			}

			if errorFound == true && cfg.StopOnError {
				return fmt.Errorf("pipeline '%s' encountered error", cfg.Name)
			}

			if flagPoll == false {
				logx.As().Trace().Str("pipeline", cfg.Name).Msg("Polling is disabled, exiting pipeline...")
				return nil
			}

			// delay
			logx.As().Trace().
				Str("pipeline", cfg.Name).
				Dur("interval", delay).Msg("Sleeping before next scan...")
			time.Sleep(delay)
		}
	}
}
