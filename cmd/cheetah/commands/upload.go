package commands

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/internal/processor"
	"golang.hedera.com/solo-cheetah/internal/scanner"
	"golang.hedera.com/solo-cheetah/internal/storage"
	"golang.hedera.com/solo-cheetah/pkg/logx"
)

var uploadCmd = &cobra.Command{
	Use:   "upload",
	Short: "Upload files to a remote storage",
	Long:  "Upload files to a remote storage",
	RunE: func(cmd *cobra.Command, args []string) error {

		if err := cmd.ParseFlags(args); err != nil {
			return fmt.Errorf("failed to parse flags: %w", err)
		}

		if cmd.Context() == nil {
			return fmt.Errorf("command context is nil")
		}

		return newUploadController().run(cmd.Context())
	},
}

// uploadController manages the lifecycle of all upload pipelines and handles configuration reloads.
// It coordinates Scanner, Processor, and Storage components for each pipeline.
type uploadController struct{}

func newUploadController() *uploadController {
	return &uploadController{}
}

func (uc *uploadController) run(ctx context.Context) error {
	defer func() {
		if r := recover(); r != nil {
			logx.As().Error().Interface("panic", r).Msg("Recovered from panic in runUpload")
		}
	}()

	ctx, cancelFunc := context.WithCancel(ctx)
	defer cancelFunc()

	// Initialize configuration
	if err := config.Initialize(flagConfig); err != nil {
		return err
	}

	err := startProfiling(ctx)
	if err != nil {
		return err
	}

	// Parse config check interval from flag
	configCheckInterval, err := time.ParseDuration(flagConfigCheckInterval)
	if err != nil {
		return fmt.Errorf("invalid config-check-interval '%s': %w", flagConfigCheckInterval, err)
	}

	done := uc.startUpload(ctx, configCheckInterval)

	// Handle OS signals for graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	select {
	case <-sigCh:
		logx.As().Trace().Msg("Received exit signal, stopping pipelines...")
		cancelFunc()
		<-done
	case <-done:
		cancelFunc() // Ensure context is cancelled for profiling and other goroutines
	case <-ctx.Done():
		logx.As().Trace().Msg("Context cancelled, waiting for upload controller to stop...")
		<-done
	}

	return nil
}

// startUpload starts the upload pipelines.
// It runs a config probe to watch for configuration changes and applies them dynamically.
// It returns a channel that is closed when the upload controller has fully stopped.
func (uc *uploadController) startUpload(ctx context.Context, probeInterval time.Duration) chan struct{} {
	done := make(chan struct{})

	// start config probe to watch for configuration changes
	ch := make(chan struct{}, 1)
	go config.ProbeChanges(ctx, probeInterval, ch)

	// start upload controller to manage pipelines
	go uc.startPipelinesAndWatch(ctx, done, ch)

	return done
}

// startPipelinesAndWatch starts all pipelines and watches for configuration changes.
// When a configuration change is detected, it stops all pipelines, reloads the configuration,
// and restarts the pipelines with the new configuration.
// It closes the finished channel when the upload controller has fully stopped.
func (uc *uploadController) startPipelinesAndWatch(ctx context.Context, finished chan struct{}, configChanged chan struct{}) {
	var ctxPipeline context.Context
	var cancelPipelineCtx context.CancelFunc
	var pipelinesDone chan struct{}
	var pipelineStarted bool
	defer func() {
		if cancelPipelineCtx != nil {
			cancelPipelineCtx() // stop all pipelines
		}

		if pipelinesDone != nil {
			<-pipelinesDone // Wait for pipelines to finish
		}

		close(finished)
	}()

	// start all pipelines
	ctxPipeline, cancelPipelineCtx = context.WithCancel(ctx)
	pipelinesDone, pipelineStarted = uc.startPipelines(ctxPipeline, cancelPipelineCtx)
	if !pipelineStarted {
		return
	}

	// listen for configuration changes
	for {
		select {
		case <-ctx.Done():
			logx.As().Trace().Msg("Upload controller stopping due to context cancellation")
			return
		case _, ok := <-configChanged:
			if !ok {
				// Channel closed, probe stopped
				logx.As().Trace().Msg("Config probe channel closed, upload controller stopping")
				return
			}

			logx.As().Info().Msg("Configuration change detected, applying changes...")

			// stop all pipelines
			cancelPipelineCtx()
			<-pipelinesDone // Wait for all pipelines to actually stop
			logx.As().Info().Msg("All pipelines stopped because of configuration change")

			// Reload configuration
			if err := config.Initialize(flagConfig); err != nil {
				logx.As().Fatal().Err(err).Msg("Failed to initialize config")
			}

			// restart all pipelines with new configuration
			ctxPipeline, cancelPipelineCtx = context.WithCancel(ctx)
			pipelinesDone, pipelineStarted = uc.startPipelines(ctxPipeline, cancelPipelineCtx)
			if !pipelineStarted {
				logx.As().Fatal().Msg("Failed to start pipelines, exiting upload controller")
				return
			}
			logx.As().Info().Msg("Pipelines restarted with new configuration")
		}
	}
}

func (uc *uploadController) startPipelines(ctx context.Context, cancelCtx context.CancelFunc) (chan struct{}, bool) {
	var wg sync.WaitGroup
	done := make(chan struct{})
	totalStarted := 0
	var pipelineIds []string

	defer func() {
		// Wait for all pipelines to finish
		wg.Wait()

		// Log total execution time if any pipelines were started
		if totalStarted > 0 {
			logx.As().Info().Int("total", totalStarted).
				Strs("pipelines", pipelineIds).
				Str("total_time", logx.ExecutionTime()).Msg("All pipelines have stopped")
		}

		close(done) // Always close done, regardless of error path
	}()

	for _, pipeline := range config.Get().Pipelines {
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
			cancelCtx()        // Trigger shutdown of other pipelines
			return done, false // defer will close done
		}

		// Prepare processors
		pc, err := uc.prepareProcessors(pipeline)
		if err != nil {
			logx.As().Error().Err(err).Str("pipeline", pipeline.Name).Msg("Failed to prepare processor dependencies")
			cancelCtx()        // Trigger shutdown of other pipelines
			return done, false // defer will close done
		}

		// Start pipeline in a separate goroutine
		wg.Add(1)
		go func(p *config.PipelineConfig, s core.Scanner, ps []core.Processor) {
			defer wg.Done()
			err = uc.startPipeline(ctx, p, s, ps)
			if err != nil {
				logx.As().Error().Stack().Err(err).Msg("Stopping all pipelines because of error")
				cancelCtx() // cancel all pipelines if one fails
			}
		}(pipeline, sc, pc)
		totalStarted++
		pipelineIds = append(pipelineIds, pipeline.Name)
	}

	if totalStarted == 0 {
		logx.As().Warn().Msg("No pipelines started, exiting upload controller")
		cancelCtx() // No pipelines to run, cancel context to avoid hanging
		return done, false
	}

	return done, true
}

func (uc *uploadController) prepareProcessors(pc *config.PipelineConfig) ([]core.Processor, error) {
	// initialize processors
	var processors []core.Processor
	for i := 0; i < pc.Processor.MaxProcessors; i++ {
		var storages []core.Storage

		if pc.Processor.Storage.LocalDir.Enabled {
			localDir, err := storage.NewLocalDir(fmt.Sprintf("dir-%d-%s", i, pc.Name),
				*pc.Processor.Storage.LocalDir, *pc.Processor.Retry, pc.Scanner.Directory)
			if err != nil {
				return nil, fmt.Errorf("failed to create LocalDir storage: %w", err)
			}

			storages = append(storages, localDir)
		}

		if pc.Processor.Storage.S3.Enabled {
			s3, err := storage.NewS3(fmt.Sprintf("s3-%d-%s", i, pc.Name),
				*pc.Processor.Storage.S3, *pc.Processor.Retry, pc.Scanner.Directory)
			if err != nil {
				return nil, fmt.Errorf("failed to create S3 storage: %w", err)
			}

			storages = append(storages, s3)
		}

		if pc.Processor.Storage.GCS.Enabled {
			gcs, err := storage.NewGCSWithS3(fmt.Sprintf("gcs-%d-%s", i, pc.Name),
				*pc.Processor.Storage.GCS, *pc.Processor.Retry, pc.Scanner.Directory)
			if err != nil {
				return nil, fmt.Errorf("failed to create GCS storage: %w", err)
			}

			storages = append(storages, gcs)
		}

		p, err := processor.NewProcessor(fmt.Sprintf("processor-%d-%s", i, pc.Name), storages, pc.Processor)
		if err != nil {
			return nil, fmt.Errorf("failed to create processor: %w", err)
		}

		processors = append(processors, p)
	}

	return processors, nil
}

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
			for err := range ech {
				if err != nil {
					errorFound = true
					logx.As().Error().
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
