package sniff

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
	"golang.hedera.com/solo-cheetah/pkg/logx"
	"net/http"
	"os"
	"path"
	"runtime"
	"time"
)

// Sniffer is a struct that holds the configuration and state for the stats sniffer.
var sniffer *Sniffer

type Sniffer struct {
	opts             *StatsConfig
	nextRotationHour *time.Time
}

type MemStats struct {
	AllocMiB      uint64 `json:"alloc_mib"`
	TotalAllocMiB uint64 `json:"total_alloc_mib"`
	SysMiB        uint64 `json:"sys_mib"`
	NumGC         uint32 `json:"num_gc"`
}

type CPUStats struct {
	NumGoroutines int   `json:"num_goroutines"`
	NumCPU        int   `json:"num_cpu"`
	NumCgoCalls   int64 `json:"num_cgo_calls"`
}

type StatsConfig struct {
	Enabled      bool
	Interval     string
	Directory    string
	EnableServer bool
	// ServerHost is the Host for the pprof server.
	ServerHost string
	// ServerPort is the port for the pprof server.
	ServerPort int
	// MaxSize is the maximum size (in MB) of a stats file before it is rolled.
	MaxSize int64
}

func (s *Sniffer) start(ctx context.Context) error {
	if !s.opts.Enabled {
		return nil
	}

	if s.opts.EnableServer {
		if err := s.startServerPprof(ctx); err != nil {
			return err
		}
	}

	return s.captureStats(ctx)
}

func (s *Sniffer) startServerPprof(ctx context.Context) error {
	serverURL := fmt.Sprintf("%s:%d", s.opts.ServerHost, s.opts.ServerPort)
	server := &http.Server{Addr: serverURL}

	go func() {
		logx.As().Info().Msg(fmt.Sprintf("Starting pprof server on %s", serverURL))
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			logx.As().Error().Err(err).Msg("pprof server failed")
		}
	}()

	go func(s *http.Server) {
		<-ctx.Done()
		logx.As().Info().Msg("Shutting down pprof server...")
		if err := s.Shutdown(context.Background()); err != nil {
			logx.As().Error().Err(err).Msg("Failed to shut down pprof server")
		}
	}(server)

	return nil
}

func (s *Sniffer) writeStatsToFile(encoder *json.Encoder, memStats MemStats, cpuStats CPUStats) error {
	data := struct {
		Pid      int      `json:"pid"`
		MemStats MemStats `json:"mem_stats"`
		CPUStats CPUStats `json:"cpu_stats"`
	}{
		Pid:      logx.GetPid(),
		MemStats: memStats,
		CPUStats: cpuStats,
	}

	if err := encoder.Encode(data); err != nil {
		return fmt.Errorf("failed to write stats to file: %w", err)
	}
	return nil
}

// rotateFileIfNeeded checks if the file needs to be rotated based on the size and time.
func (s *Sniffer) rotateFileIfNeeded(f *os.File, encoder *json.Encoder, filePath string, maxSize int64) (*os.File, *json.Encoder, error) {
	now := time.Now()

	// Initialize next rotation hour if not set
	if s.nextRotationHour == nil {
		nextRotation := now.Truncate(time.Hour).Add(time.Hour)
		s.nextRotationHour = &nextRotation
	}

	// Check if rotation is needed
	if f == nil || now.After(*s.nextRotationHour) {
		// Close the current file if open
		if f != nil {
			if err := f.Close(); err != nil {
				return nil, nil, fmt.Errorf("failed to close current file: %w", err)
			}
		}

		// Check file size and rotate if necessary
		info, err := os.Stat(filePath)
		if err == nil && info.Size() >= maxSize {
			dir, fileName, ext := fsx.SplitFilePath(filePath)
			backupFileName := fmt.Sprintf("%s-%s", fileName, now.Format("2006-01-02T15-04-05.204"))
			backupPath := fsx.CombineFilePath(dir, backupFileName, ext)
			if err := os.Rename(filePath, backupPath); err != nil {
				return nil, nil, fmt.Errorf("failed to rotate file: %w", err)
			}
			logx.As().Info().Msg(fmt.Sprintf("Rotated stats file to %s", backupPath))
		} else if err != nil && !os.IsNotExist(err) {
			return nil, nil, fmt.Errorf("failed to stat file: %w", err)
		}

		// Create a new file
		f, err = os.Create(filePath)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to create new stats file: %w", err)
		}

		// Update the next rotation hour
		nextRotation := now.Truncate(time.Hour).Add(time.Hour)
		s.nextRotationHour = &nextRotation

		return f, json.NewEncoder(f), nil
	}

	return f, encoder, nil
}

func (s *Sniffer) captureStats(ctx context.Context) error {
	if err := os.MkdirAll(s.opts.Directory, 0755); err != nil {
		return fmt.Errorf("failed to create output directory: %w", err)
	}

	interval, err := time.ParseDuration(s.opts.Interval)
	if err != nil {
		return fmt.Errorf("error parsing watch interval: %w", err)
	}

	statsFile := path.Join(s.opts.Directory, "stats.json")
	var m runtime.MemStats

	var f *os.File
	var encoder *json.Encoder
	defer fsx.CloseFile(f)

	maxFileSize := int64(s.opts.MaxSize) * 1024 // * 1024 // Convert MB to bytes

	// start of the next hour
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			default:
				time.Sleep(interval)

				f, encoder, err = s.rotateFileIfNeeded(f, encoder, statsFile, maxFileSize)
				if err != nil {
					logx.As().Error().Err(err).Msg("Failed to handle stats file")
					continue
				}

				runtime.ReadMemStats(&m)

				memStats := MemStats{
					AllocMiB:      m.Alloc / 1024 / 1024,
					TotalAllocMiB: m.TotalAlloc / 1024 / 1024,
					SysMiB:        m.Sys / 1024 / 1024,
					NumGC:         m.NumGC,
				}

				cpuStats := CPUStats{
					NumGoroutines: runtime.NumGoroutine(),
					NumCPU:        runtime.NumCPU(),
					NumCgoCalls:   runtime.NumCgoCall(),
				}

				if err := s.writeStatsToFile(encoder, memStats, cpuStats); err != nil {
					logx.As().Error().Err(err).Msg("Failed to write stats")
				}

				logx.As().Info().
					Uint64("Alloc(MiB)", memStats.AllocMiB).
					Uint64("TotalAlloc(MiB)", memStats.TotalAllocMiB).
					Uint64("Sys(MiB)", memStats.SysMiB).
					Uint32("NumGC", memStats.NumGC).
					Int("NumGoroutines", cpuStats.NumGoroutines).
					Int("NumCPU", cpuStats.NumCPU).
					Int64("NumCgoCalls", cpuStats.NumCgoCalls).
					Msg("Captured runtime stats")
			}
		}
	}()

	logx.As().Info().Str("interval", s.opts.Interval).Str("file", statsFile).Msg("Started runtime stats capture")
	return nil
}

// New creates a new Sniffer instance with the provided options.
func New(opts StatsConfig) *Sniffer {
	return &Sniffer{
		opts:             &opts,
		nextRotationHour: nil,
	}
}

func Start(ctx context.Context, opts StatsConfig) error {
	sniffer = New(opts)
	return sniffer.start(ctx)
}
