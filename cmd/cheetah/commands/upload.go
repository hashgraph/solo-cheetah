package commands

import (
	"context"
	"fmt"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/internal/logx"
	"golang.hedera.com/solo-cheetah/internal/storage"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

var uploadCmd = &cobra.Command{
	Use:   "upload",
	Short: "Upload files to a remote storage",
	Long:  "Upload files to a remote storage",
	Run: func(cmd *cobra.Command, args []string) {
		if err := cmd.ParseFlags(args); err != nil {
			logx.As().Named(logx.Upload).Error("Failed to parse flags", zap.Error(err))
			os.Exit(1)
		}

		runUpload()
	},
}

func runUpload() {
	ctx, cancelFunc := context.WithCancel(context.Background())
	defer cancelFunc()

	// Initialize configuration
	if err := config.Initialize(flagHomeDir); err != nil {
		logx.As().Fatal("Failed to initialize config", zap.Error(err))
		return
	}

	var wg sync.WaitGroup
	for _, pipeline := range config.Get().Pipelines {
		// Create scanner
		scanner, err := core.NewScanner(fmt.Sprintf("scanner-%s", pipeline.Name), pipeline.Scanner.Path, pipeline.Scanner.Pattern)
		if err != nil {
			logx.As().Error("Failed to create scanner", zap.Error(err))
			return
		}

		// Prepare processors
		processors, err := prepareProcessors(pipeline.Name, pipeline.Processor)
		if err != nil {
			logx.As().Error("Failed to prepare processors", zap.Error(err))
			return
		}

		// Start pipeline in a separate goroutine
		wg.Add(1)
		go func(p *config.PipelineConfig, s core.Scanner, ps []core.Processor) {
			defer wg.Done()
			err = startPipeline(ctx, p, s, ps)
			logx.As().Named(logx.Upload).Warn("Pipeline stopped", zap.String("name", p.Name))
			if err != nil {
				logx.As().Named(logx.Upload).Error("Stopping all pipelines because of error ", zap.Error(err), zap.String("pipeline", p.Name))
				cancelFunc() // cancel all pipelines if one fails
			}
		}(pipeline, scanner, processors)
	}

	// wait for all pipelines to finish
	// we run in separate goroutine to avoid blocking the main thread that waits for OS signals to terminate
	go func() {
		wg.Wait()
		logx.As().Named(logx.Upload).Info("All pipelines are stopped")
		logx.As().Named(logx.Upload).Info("Flushing logs and exiting...")
		logx.Flush()
	}()

	// Handle OS signals for graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case <-sigCh:
		logx.As().Named(logx.Upload).Info("Received exit signal, stopping pipelines...")
		cancelFunc()
	case <-ctx.Done():
	}

	logx.Flush()
	time.Sleep(1 * time.Second)
}

func prepareProcessors(pipelineName string, c *config.ProcessorConfig) ([]core.Processor, error) {
	// initialize processors
	var processors []core.Processor
	for i := 0; i < c.MaxProcessors; i++ {
		var storages []core.Storage

		if c.Storage.LocalDir.Enabled {
			localDir, err := storage.NewLocalDir(fmt.Sprintf("dir-%d-%s", i, pipelineName), *c.Storage.LocalDir, *c.Retry)
			if err != nil {
				return nil, fmt.Errorf("failed to create LocalDir storage: %w", err)
			}

			storages = append(storages, localDir)
		}

		if c.Storage.RemoteHost.Enabled {
			remoteHost, err := storage.NewRemoteHost(fmt.Sprintf("host-%d-%s", i, pipelineName), *c.Storage.RemoteHost, *c.Retry)
			if err != nil {
				return nil, fmt.Errorf("failed to create RemoteHost storage: %w", err)
			}

			storages = append(storages, remoteHost)
		}

		if c.Storage.S3.Enabled {
			s3, err := storage.NewS3(fmt.Sprintf("s3-%d-%s", i, pipelineName), *c.Storage.S3, *c.Retry)
			if err != nil {
				return nil, fmt.Errorf("failed to create S3 storage: %w", err)
			}

			storages = append(storages, s3)
		}

		if c.Storage.GCS.Enabled {
			gcs, err := storage.NewGCS(fmt.Sprintf("gcs-%d-%s", i, pipelineName), *c.Storage.GCS, *c.Retry)
			if err != nil {
				return nil, fmt.Errorf("failed to create GCS storage: %w", err)
			}

			storages = append(storages, gcs)
		}

		p, err := core.NewProcessor(fmt.Sprintf("processor-%d-%s", i, pipelineName), storages)
		if err != nil {
			return nil, fmt.Errorf("failed to create processor: %w", err)
		}

		processors = append(processors, p)
	}

	return processors, nil
}

func startPipeline(ctx context.Context, c *config.PipelineConfig, scanner core.Scanner, processors []core.Processor) error {
	delay, err := time.ParseDuration(c.Scanner.Interval)
	if err != nil {
		return fmt.Errorf("error parsing watch interval: %w", err)
	}

	logx.As().Named(logx.Upload).Info("Pipeline started", zap.String("name", c.Name), zap.String("interval", c.Scanner.Interval))

	for {
		ech := make(chan error, 1) // Shared error channel for the pipeline, it is closed after all processors are done
		select {
		case <-ctx.Done():
			return nil
		default:
			var pwg sync.WaitGroup

			// Scan files
			items := scanner.Scan(ctx, c.Scanner.Path, ech)

			// Process files
			for _, processor := range processors {
				pwg.Add(1) // Add a wait group for each processor
				go func(p core.Processor) {
					defer pwg.Done() // Ensure the wait group is done when the processor finishes
					p.Process(ctx, items, ech)
					logx.As().Named(logx.Upload).Debug("Processor completed", zap.String("processor", processor.Info()))
				}(processor)
			}

			// Wait for all processors to finish
			go func() {
				logx.As().Named(logx.Upload).Debug("Waiting for processors to finish...", zap.String("pipeline", c.Name))
				pwg.Wait() // Wait for all processors to complete
				logx.As().Named(logx.Upload).Debug("All processors finished", zap.String("pipeline", c.Name))
				close(ech) // Close the error channel after all processors are done
			}()

			errorFound := false
			for err := range ech {
				if err != nil {
					errorFound = true
					logx.As().Named(logx.Upload).Error("Error occurred in pipeline", zap.Error(err), zap.String("pipeline", c.Name))
				}
			}

			if errorFound {
				return fmt.Errorf("pipeline '%s' encountered errors", c.Name)
			}

			// delay
			logx.As().Named(logx.Upload).Debug("Sleeping before next scan...", zap.String("pipeline", c.Name), zap.Duration("interval", delay))
			logx.Flush() // Ensure all logs are flushed before sleeping
			time.Sleep(delay)
		}
	}
}
