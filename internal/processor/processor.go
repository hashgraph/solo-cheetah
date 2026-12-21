package processor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/internal/matcher"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
	"golang.hedera.com/solo-cheetah/pkg/logx"
)

// DefaultDelayBeforeUpload is the default delay before uploading files to allow flushing data files.
const DefaultDelayBeforeUpload = time.Millisecond * 150
const DefaultMarkerFileCheckInterval = time.Millisecond * 100
const DefaultMarkerFileCheckMaxAttempts = 3
const DefaultMarkerFileCheckMinSize = 0 // default minimum size for marker files to be considered ready

// Target is a storage backend a processor uploads to, with the converters it wants applied first and the key layout
// it names its objects by.
type Target struct {
	// Storage is the backend to upload to.
	Storage core.Storage
	// Converters lists the IDs of registered converters (RegisterConverter) applied to this target's files. Each file
	// is converted by the first one that matches it, and uploaded as found if none does. Empty: no conversion.
	Converters []string
	// KeyLayout, when set, names this target's objects by a layout (e.g. the Hiero block stream layout) instead of by
	// their path under the scanner directory. It applies to the files after conversion. Nil: no layout.
	KeyLayout *config.KeyLayoutConfig
}

type processor struct {
	id                 string
	targets            []Target
	fileMatcherConfigs []config.FileMatcherConfig
	flushDelay         time.Duration        // delay before uploading files to allow flushing data files
	backoffDelay       time.Duration        // delay before processing the next marker file after an error
	markerCheckConfig  markerCheckConfig    // configuration for marker file checks
	converters         map[string]Converter // by ID; one per converter any target lists, shared by those targets
	keyLayouts         []KeyLayout          // one per target, in the order of targets; nil for a target without one
}

// markerCheckConfig holds the configuration for checking marker files before processing them.
// We define a separate struct so that we can translate config.CheckerConfig to markerCheckConfig particularly parsing
// the checkInterval as time.Duration.
type markerCheckConfig struct {
	checkInterval time.Duration
	maxAttempts   int
	minSize       int64
}

func (p *processor) Info() string {
	return p.id
}

// Close releases all resources held by this processor's storage handlers and its converter.
func (p *processor) Close() error {
	var firstErr error
	for _, t := range p.targets {
		if err := t.Storage.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := closeConverters(p.converters); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// Process orchestrates the processing of files by managing their upload and subsequent removal.
// It receives files from the scanner through the input channel and processes them using the configured storage handlers.
// The function ensures that errors encountered during the process are sent to the provided error channel.
//
// Parameters:
//   - ctx: The context used to manage cancellation and timeouts for the processing pipeline.
//   - markers: A channel that streams the files to be processed and uploaded.
//   - ech: A channel to which errors encountered during processing are sent.
//
// Behavior:
//   - Files are first uploaded using the `upload` method, which handles parallel uploads to storage handlers.
//   - After successful uploads, files are removed locally using the `remove` method.
//   - Any errors encountered during upload or removal are sent to the error channel.
//
// Notes:
//   - The function terminates processing if the context is canceled.
func (p *processor) Process(ctx context.Context, markers <-chan core.ScannerResult, ech chan<- error) {
	logx.As().Trace().Msg("Processor starting")

	// setup process pipeline
	stored := p.upload(ctx, markers)
	sch := p.remove(ctx, stored)

	// copy errors to channel
	for err := range sch {
		if err != nil {
			select {
			case ech <- err:
			case <-ctx.Done():
				return
			}
		}
	}
	logx.As().Trace().Msg("Processing stopped")
}

// waitForMarkerFileToBeReady checks if the marker file is ready for processing by ensuring it has reached the minimum size.
// It applies a delay before checking the file size to allow for flushing data files.
// If the marker file is not ready, it will repeatedly check its size until it reaches the minimum size or the maximum number of attempts is reached.
// If the marker file is already larger than the minimum size, it returns immediately.
// If the marker file does not exist, it returns an error.
// Parameters:
//   - ctx: The context used to manage cancellation and timeouts for the waiting process.
//   - marker: The ScannerResult containing the path and file info of the marker file.
//
// Returns:
//   - os.FileInfo of the marker file if it is ready, or an error if the file does not exist or other issues occur.
func (p *processor) waitForMarkerFileToBeReady(ctx context.Context, marker core.ScannerResult) (os.FileInfo, error) {
	// if the marker file is already larger than the minimum size, we can skip waiting
	if marker.Info != nil && marker.Info.Size() >= p.markerCheckConfig.minSize {
		logx.As().Debug().
			Str("marker", marker.Path).
			Int64("size", marker.Info.Size()).
			Int64("min_size", p.markerCheckConfig.minSize).
			Msg("Marker file is ready for processing already, no need to wait")
		return marker.Info, nil
	}

	// apply a delay to allow flushing data files before checking marker file
	if p.flushDelay > 0 {
		core.ApplyDelay(ctx, p.flushDelay)
	}

	// we will check the marker file size until it reaches the minimum size; or we reach the maximum number of attempts
	attempts := 0
	markerPath := marker.Path
	markerInfo := marker.Info
	var err error

	// Store logger for hot path - retry loop that may iterate multiple times
	logger := logx.As()
	for {
		select {
		case <-ctx.Done():
			logger.Warn().Msg("Processor context cancelled while waiting for marker file to be ready")
			return nil, context.Canceled
		default:
			if attempts >= p.markerCheckConfig.maxAttempts {
				logger.Warn().
					Str("marker", markerPath).
					Int("attempts", attempts).
					Int("max_attempts", p.markerCheckConfig.maxAttempts).
					Msg("MarkerPath file is not ready after maximum attempts, continuing with upload anyway")
				return markerInfo, nil // even if the marker file size does not reach the minimum size, we continue with upload
			}

			markerInfo, err = os.Stat(markerPath)
			if err == nil {
				if markerInfo.Size() >= p.markerCheckConfig.minSize {
					logger.Trace().
						Str("marker", markerPath).
						Int64("size", markerInfo.Size()).
						Int64("min_size", p.markerCheckConfig.minSize).
						Int("attempts", attempts).
						Int("max_attempts", p.markerCheckConfig.maxAttempts).
						Msg("MarkerPath file is ready for processing")
					return markerInfo, nil
				}

				logger.Warn().
					Str("marker", markerPath).
					Int64("size", markerInfo.Size()).
					Int64("min_size", p.markerCheckConfig.minSize).
					Int("attempts", attempts).
					Int("max_attempts", p.markerCheckConfig.maxAttempts).
					Msg("MarkerPath file is not ready, waiting for it to reach minimum size")
			} else {
				// this can happen if the file was removed
				return nil, fmt.Errorf("marker file doesn't exist %s: %w", markerPath, err)
			}

			core.ApplyDelay(ctx, p.markerCheckConfig.checkInterval)
			attempts++
		}
	}
}

// upload receives files from the scanner through the input channel and processes them using goroutines
// to upload to multiple storage handlers concurrently. The method ensures that the results of the
// upload operations are sent through the returned channel.
//
// Parameters:
//   - ctx: The context used to manage cancellation and timeouts for the upload process.
//   - items: A channel that streams the marker files to be processed.
//
// Returns:
//   - A channel of ProcessorResult, which contains the results of the upload operations for each file.
//
// Behavior:
//   - For each file, the method checks if the file exists locally before processing.
//   - Uploads are performed in parallel for all configured storage handlers using goroutines.
//   - UploadResults from all storage handlers are accumulated into a ProcessorResult object.
//   - If any storage operation fails, the first error is recorded in the ProcessorResult, and it returns from the method.
//   - The method terminates processing if the context is canceled.
//
// Notes:
//   - The returned channel is closed after all files have been processed or the context is cancelled.
//   - fail fast if any storage operation failed
func (p *processor) upload(ctx context.Context, markers <-chan core.ScannerResult) <-chan core.ProcessorResult {
	logx.As().Trace().Msg("Processor upload starting")

	processed := make(chan core.ProcessorResult)
	go func() {
		defer close(processed)
		for marker := range markers {
			select {
			case <-ctx.Done():
				logx.As().Warn().Msg("Processor context cancelled, stopping uploading files")
			default:
				if _, exists := fsx.PathExists(marker.Path); !exists {
					continue
				}

				var err error
				marker.Info, err = p.waitForMarkerFileToBeReady(ctx, marker)
				if err != nil {
					logx.As().Warn().
						Err(err).
						Str("marker", marker.Path).
						Str("trace_id", marker.TraceId).
						Msg("Failed to wait for marker file to be ready, skipping upload")
					continue // skip this file if it is not ready
				}

				pr := core.ProcessorResult{
					Error:   nil,
					Path:    marker.Path,
					TraceId: marker.TraceId,
					Result:  make(map[string]*core.StorageResult),
				}

				candidates, err := p.prepareUploadCandidates(marker.Path)
				if err != nil {
					logx.As().Warn().
						Err(err).
						Str("marker", marker.Path).
						Str("trace_id", marker.TraceId).
						Msg("Failed to prepare upload candidates, skipping upload")
					continue // skip this file if we cannot prepare candidates
				}

				logx.As().Info().
					Str("marker", marker.Path).
					Str("trace_id", marker.TraceId).
					Int64("marker_file_size", marker.Info.Size()).
					Str("candidates", fmt.Sprintf("%v", candidates)).
					Msg("Processor processing marker file")

				// Convert before any upload starts, once per file and converter, for the targets that want it, and name
				// each file by its target's key layout.
				perTarget, staged, err := p.candidatesForTargets(ctx, candidates)
				if err != nil {
					var layoutErr *keyLayoutError
					if errors.As(err, &layoutErr) {
						pr.Error = fmt.Errorf("failed to compute object keys for marker %s: %w", marker.Path, err)
						p.logKeyLayoutFailure(marker, layoutErr)
					} else {
						pr.Error = fmt.Errorf("failed to convert files for marker %s: %w", marker.Path, err)
						p.logConversionFailure(marker, err)
					}
				} else {
					p.uploadToTargets(ctx, marker, perTarget, &pr)
				}

				// Every upload has finished (or failed): the staged copies are no longer needed.
				removeStaged(staged)

				// if there was an error, we apply a random backoff delay before processing the next marker file
				// this is to avoid overwhelming the storage with requests in case of errors; also we don't want to scan
				// disk if there are errors (typical errors are if endpoint or bucket doesn't exist).
				// if there was no error, we set the backoff delay to 0
				// We don't need very intelligent backoff here, just a simple random delay should suffice
				backoffDelay := 0 * time.Millisecond // default backoff delay is 0
				if pr.Error != nil {
					backoffMultiplier := rand.Intn(9) + 2 // random int between 2 and 10
					backoffDelay = p.backoffDelay * time.Duration(backoffMultiplier)
					logx.As().Warn().
						Str("marker", marker.Path).
						Str("trace_id", marker.TraceId).
						Str("processor", p.Info()).
						Dur("backoff_delay", backoffDelay).
						Msg("Processor will wait before processing next marker file because of error")
				}

				// send to the channel
				select {
				case processed <- pr:
				case <-ctx.Done():
					return
				}

				if backoffDelay > 0 {
					core.ApplyDelay(ctx, backoffDelay) // apply a delay before processing the next marker
				}
			}
		}
	}()

	return processed
}

// remove handles the removal of local files after they have been successfully uploaded to remote storage.
// It processes the results of the upload operation and ensures that files with no errors are deleted locally.
// Any errors encountered during the removal process are sent to the provided error channel.
//
// Parameters:
//   - ctx: The context used to manage cancellation and timeouts for the removal process.
//   - stored: A channel that streams the results of the upload operations.
//
// Returns:
//   - A channel of errors, which contains any errors encountered during the file removal process.
//
// Behavior:
//   - For each file, if the upload was successful, the local file is removed.
//   - If an error occurs during the removal, it is sent to the error channel.
//   - The function terminates processing if the context is canceled.
//
// Notes:
//   - Files with upload errors are skipped and not removed.
//   - The returned error channel is closed after all files have been processed or if the context is canceled.
func (p *processor) remove(ctx context.Context, stored <-chan core.ProcessorResult) <-chan error {
	sch := make(chan error, 1)
	go func() {
		defer close(sch)
		for resp := range stored {
			select {
			case <-ctx.Done():
				logx.As().Warn().
					Str("marker", resp.Path).
					Str("trace_id", resp.TraceId).
					Str("processor", p.Info()).
					Msg("Processor context cancelled, stopping file removal")
				return
			default:
				if resp.Error != nil {
					if resp.Error != nil {
						logx.As().Warn().
							Str("processor", p.Info()).
							Str("marker", resp.Path).
							Str("trace_id", resp.TraceId).
							Msg("One or more storage sync operation has failed. Skipping file removal")
					}

					select {
					case sch <- resp.Error:
					case <-ctx.Done():
						return
					}
					continue // skip file removal if there was an error
				}

				removalCandidates := p.prepareRemovalCandidates(resp)

				logx.As().Info().
					Str("marker", resp.Path).
					Str("trace_id", resp.TraceId).
					Str("processor", p.Info()).
					Str("local_files", fmt.Sprintf("%v", removalCandidates)).
					Msg("Processor processed marker file, removing local copies")

				// Store logger for hot path - called once per removal candidate
				logger := logx.As()
				for _, pathToRemove := range removalCandidates {
					if _, exists := fsx.PathExists(pathToRemove); exists {
						err := os.Remove(pathToRemove)
						if err != nil {
							logger.
								Err(err).
								Str("trace_id", resp.TraceId).
								Str("path", pathToRemove).
								Msg("Failed to remove file")
							select {
							case sch <- err:
							case <-ctx.Done():
								return
							}
						}
						logger.Info().
							Str("path", pathToRemove).
							Str("trace_id", resp.TraceId).
							Str("processor", p.Info()).
							Msg("Removed local file after successful upload")
					}
				}
			}
		}
	}()
	return sch
}

// ConversionFailedMessage is the log message for a file that could not be converted before upload. It is logged at
// ERROR and is stable, so operators can alert on it (docs/CONFIGURATION.md, "Gzip to Zstd Conversion").
const ConversionFailedMessage = "Failed to convert file before upload; marker will be retried"

// logConversionFailure logs a failed conversion at ERROR with ConversionFailedMessage.
//
// Set an alert on this message. A corrupt or truncated source (a "poison file") fails the same way on every retry:
// the marker is never uploaded to any target, including targets that don't convert, its files are never removed,
// and, with stopOnError, the first scan that hits it stops every pipeline (cmd/cheetah/commands/upload.go). That is by design (no file is skipped), so only a person
// can clear it, by repairing or removing the file. The pipeline also logs the error as "Error occurred in pipeline";
// this entry is separate so an alert can match conversion failures alone, with the failing file as its own field.
//
// A cancelled context (shutdown or hot reload) is not a conversion failure and is logged at DEBUG.
func (p *processor) logConversionFailure(marker core.ScannerResult, err error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		logx.As().Debug().
			Str("processor", p.Info()).
			Str("marker", marker.Path).
			Err(err).
			Msg("Conversion stopped by context cancellation")
		return
	}

	event := logx.As().Error().
		Str("processor", p.Info()).
		Str("marker", marker.Path).
		Str("trace_id", marker.TraceId).
		Err(err)
	var convErr *conversionError
	if errors.As(err, &convErr) {
		event = event.Str("converter", convErr.Converter).Str("file", convErr.Src)
	}
	event.Msg(ConversionFailedMessage)
}

// logKeyLayoutFailure logs, at ERROR with the KeyLayoutFailedMessage message, a file its target's key layout rejected,
// with the layout and the file as their own fields. Set an alert on it (see KeyLayoutFailedMessage).
func (p *processor) logKeyLayoutFailure(marker core.ScannerResult, err *keyLayoutError) {
	logx.As().Error().
		Str("processor", p.Info()).
		Str("marker", marker.Path).
		Str("trace_id", marker.TraceId).
		Str("key_layout", err.Layout).
		Str("file", err.File).
		Err(err).
		Msg(KeyLayoutFailedMessage)
}

// uploadToTargets uploads a marker's files to every target in parallel, waits for all of them, and records each
// target's result in pr, keeping the first error. perTarget holds each target's candidates, in the order of
// p.targets (candidatesForTargets).
func (p *processor) uploadToTargets(ctx context.Context, marker core.ScannerResult,
	perTarget [][]core.UploadCandidate, pr *core.ProcessorResult) {
	stored := make(chan core.StorageResult) // shared channel to receive storage results, closed after all storages are done

	var wg sync.WaitGroup
	for i, target := range p.targets {
		candidates := perTarget[i]

		wg.Add(1)
		go func(s core.Storage, candidates []core.UploadCandidate) {
			defer wg.Done()
			s.Put(ctx, marker, candidates, stored)
		}(target.Storage, candidates)
	}

	// Wait for all storages to finish storing
	go func() {
		wg.Wait()
		close(stored) // Close the channel after all storages are done
	}()

	// accumulate response from the storage handlers
	for resp := range stored {
		if resp.Error != nil {
			if pr.Error == nil {
				pr.Error = fmt.Errorf("%s: %s", resp.Error, resp.MarkerPath) // set the first error
			}
		}

		pr.Result[resp.Type] = &resp
	}
}

func (p *processor) prepareUploadCandidates(marker string) ([]string, error) {
	var candidates []string
	for _, mc := range p.fileMatcherConfigs {
		m, err := matcher.GetFileMatcher(mc.MatcherType)
		if err != nil {
			return nil, fmt.Errorf("unknown file matcher type: %s", mc.MatcherType)
		}

		matches, err := m.MatchFiles(marker, mc)
		if err != nil {
			return nil, fmt.Errorf("failed to match files for marker %s: %w", marker, err)
		}

		logx.As().Debug().
			Str("marker", marker).
			Str("matcher", m.Type()).
			Str("matches", fmt.Sprintf("%v", matches)).
			Str("patterns", fmt.Sprintf("%v", mc.Patterns)).
			Msg("Results of matcher")

		candidates = append(candidates, matches...)
	}

	return candidates, nil
}

func (p *processor) prepareRemovalCandidates(resp core.ProcessorResult) []string {
	uniqueCandidates := make(map[string]struct{})
	uniqueCandidates[resp.Path] = struct{}{}

	for _, storageResult := range resp.Result {
		if storageResult.Error != nil {
			continue // skip removal if there was an error
		}
		for _, info := range storageResult.UploadResults {
			if info == nil {
				continue
			}
			// A converted file was read from the staging directory; the local file to remove is its origin.
			if info.Origin != "" {
				uniqueCandidates[info.Origin] = struct{}{}
			} else {
				uniqueCandidates[info.Src] = struct{}{}
			}
		}
	}

	removalCandidates := make([]string, 0, len(uniqueCandidates))
	for path := range uniqueCandidates {
		removalCandidates = append(removalCandidates, path)
	}

	sort.Strings(removalCandidates) // ensure deterministic order

	return removalCandidates
}

// NewProcessor creates and initializes a new processor instance with the given configuration.
// A processor is responsible for handling marker files, finding related files using file matchers,
// and uploading them to configured storage backends.
//
// The processor is configured with:
//   - Flush delay: Time to wait before processing files (allows file system to flush)
//   - Backoff delay: Time to wait before processing next marker after an error
//   - Marker check configuration: How to verify marker files are ready for processing
//   - File matchers: Rules for finding files related to each marker
//   - Converters: One per converter ID any target lists, created from its registered factory and staging files in
//     <conversion.stagingDir>/<stagingSubdir(id)>/<converter ID>
//
// Parameters:
//   - id: Unique identifier for this processor instance (used for logging and the staging subdirectory)
//   - targets: Storage backends where files will be uploaded, with the converters each wants
//   - pc: Processor configuration containing delays, matchers, marker check and conversion settings
//
// Returns:
//   - core.Processor: Initialized processor ready to process marker files
//   - error: Any error encountered during initialization (e.g., invalid duration format, unknown converter)
//
// Configuration Defaults:
//   - flushDelay: DefaultDelayBeforeUpload (150ms) if not specified
//   - backoffDelay: DefaultDelayBeforeUpload (150ms) if not specified
//   - markerCheckConfig.checkInterval: DefaultMarkerFileCheckInterval (100ms)
//   - markerCheckConfig.maxAttempts: DefaultMarkerFileCheckMaxAttempts (3)
//   - markerCheckConfig.minSize: DefaultMarkerFileCheckMinSize (0 bytes)
//
// Example:
//
//	targets := []Target{{Storage: blobStorage, Converters: []string{config.ConverterGzipToZstd}}}
//	processor, err := NewProcessor("processor-1", targets, processorConfig)
//	if err != nil {
//	    return err
//	}
func NewProcessor(id string, targets []Target, pc *config.ProcessorConfig) (core.Processor, error) {
	flushDelay := DefaultDelayBeforeUpload
	var err error
	if pc.FlushDelay != "" {
		flushDelay, err = time.ParseDuration(pc.FlushDelay)
		if err != nil {
			return nil, fmt.Errorf("failed to parse flushDelay: %w", err)
		}
	}

	backoffDelay := DefaultDelayBeforeUpload
	if pc.BackoffDelay != "" {
		backoffDelay, err = time.ParseDuration(pc.BackoffDelay)
		if err != nil {
			return nil, fmt.Errorf("failed to parse backoffDelay: %w", err)
		}
	}

	mc := markerCheckConfig{
		checkInterval: DefaultMarkerFileCheckInterval,
		maxAttempts:   DefaultMarkerFileCheckMaxAttempts,
		minSize:       DefaultMarkerFileCheckMinSize,
	}

	if pc.MarkerCheckConfig != nil {
		if pc.MarkerCheckConfig.CheckInterval != "" {
			mc.checkInterval, err = time.ParseDuration(pc.MarkerCheckConfig.CheckInterval)
			if err != nil {
				return nil, fmt.Errorf("failed to parse marker file check interval: %w", err)
			}
		}
		mc.minSize = pc.MarkerCheckConfig.MinSize
		mc.maxAttempts = pc.MarkerCheckConfig.MaxAttempts
	}

	p, err := newProcessor(id, targets, pc.FileMatcherConfigs, flushDelay, backoffDelay, mc)
	if err != nil {
		return nil, err
	}

	stagingDir := config.DefaultStagingDir()
	if pc.Conversion != nil && pc.Conversion.StagingDir != "" {
		stagingDir = pc.Conversion.StagingDir
	}
	p.converters, err = newConverters(targets, filepath.Join(stagingDir, stagingSubdir(id)), pc.Conversion)
	if err != nil {
		return nil, fmt.Errorf("failed to create converters: %w", err)
	}

	return p, nil
}

// stagingSubdir returns the processor's own directory name under the staging directory: the sanitized id, a '-', and
// the first 8 hex characters of the SHA-256 of the raw id. Each processor gets its own, so removing stale staged files
// at start never touches another processor's in-flight files.
//
// Characters outside [A-Za-z0-9._-] become '_', so a pipeline name can't escape the staging directory. Sanitizing alone
// would map distinct ids to one name ("processor-0-a:b" and "processor-0-a@b" both become "processor-0-a_b"); the hash
// of the raw id keeps them apart. Config validation already makes pipeline names unique and limited to [A-Za-z0-9._-]
// (config.ValidatePipelineNames); both steps are defense in depth.
func stagingSubdir(id string) string {
	sum := sha256.Sum256([]byte(id))
	return sanitizeDirName(id) + "-" + hex.EncodeToString(sum[:4])
}

// sanitizeDirName replaces characters outside [A-Za-z0-9._-] with '_', and returns "processor" for a name that would
// be empty or only dots.
func sanitizeDirName(id string) string {
	name := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		default:
			return '_'
		}
	}, id)
	if name == "" || strings.Trim(name, ".") == "" {
		return "processor"
	}
	return name
}

func newProcessor(id string, targets []Target, fileMatchersConfigs []config.FileMatcherConfig,
	flushDelay time.Duration, backoffDelay time.Duration, mc markerCheckConfig) (*processor, error) {
	keyLayouts := make([]KeyLayout, len(targets))
	for i, target := range targets {
		layout, err := newKeyLayout(target.KeyLayout)
		if err != nil {
			return nil, fmt.Errorf("target %d: %w", i, err)
		}
		keyLayouts[i] = layout
	}

	return &processor{
		id:                 id,
		targets:            targets,
		fileMatcherConfigs: fileMatchersConfigs,
		flushDelay:         flushDelay,
		backoffDelay:       backoffDelay,
		markerCheckConfig:  mc,
		keyLayouts:         keyLayouts,
	}, nil
}
