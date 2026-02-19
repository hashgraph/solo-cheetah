package sniff

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	_ "net/http/pprof"
	"os"
	"path"
	"runtime"
	"sync"
	"time"

	"golang.hedera.com/solo-cheetah/pkg/fsx"
	"golang.hedera.com/solo-cheetah/pkg/logx"
)

type Sniffer struct {
	opts               *ProfilingConfig
	nextRotationHour   *time.Time
	lastSnapshot       *Stats
	ctx                context.Context
	cancel             context.CancelFunc
	mu                 sync.Mutex
	pprofServer        *http.Server   // Add reference for proper shutdown
	shutdownWg         sync.WaitGroup // Coordinate shutdown of all components
	actualSnapshotPort int            // Actual port bound (may differ from config if using port 0)
	actualPprofPort    int            // Actual port bound (may differ from config if using port 0)
	stopped            bool           // Tracks if Stop() has been called
}

// New creates a new Sniffer instance.
func New(opts ProfilingConfig) *Sniffer {
	return &Sniffer{
		opts:             &opts,
		nextRotationHour: nil,
	}
}

// Start initializes and starts the profiling sniffer.
// This method starts HTTP servers for snapshot and pprof endpoints (if enabled),
// and begins capturing runtime statistics at the configured interval.
//
// Sniffer can be started and stopped multiple times - Stop() clears all resources,
// and Start() reinitializes them.
//
// Returns an error if:
//   - ctx is nil
//   - ports are already in use
//   - directory creation fails
//   - interval parsing fails
func (s *Sniffer) Start(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("sniffer context is nil")
	}

	// Protect against concurrent Start() calls and check if already running
	s.mu.Lock()
	if s.cancel != nil && !s.stopped {
		// Already started and not stopped; prevent concurrent Start
		s.mu.Unlock()
		return fmt.Errorf("sniffer already started")
	}

	// Reset stopped flag - allow restart after Stop()
	s.stopped = false

	now := time.Now()
	if s.nextRotationHour == nil {
		nextRotation := now.Truncate(time.Hour).Add(time.Hour)
		s.nextRotationHour = &nextRotation
	}

	s.mu.Unlock()

	if !s.opts.Enabled {
		logx.As().Debug().Msg("Profiling is disabled")
		return nil
	}

	logx.As().Info().
		Bool("enabled", s.opts.Enabled).
		Str("host", s.opts.ServerHost).
		Int("port", s.opts.ServerPort).
		Str("interval", s.opts.Interval).
		Bool("enable_pprof", s.opts.EnablePprofServer).
		Int("pprof_port", s.opts.PprofPort).
		Bool("enable_file_logging", s.opts.FileLogging).
		Str("directory", s.opts.Directory).
		Int64("max_size(MiB)", s.opts.MaxSize).
		Msg("Starting profiling..")

	// create a new context from the parent context with cancel to manage the lifecycle of the sniffer components
	// if parent context is canceled, the sniffer will stop all its components
	s.ctx, s.cancel = context.WithCancel(ctx)

	if err := s.startSnapshotServer(); err != nil {
		// Clean up context since we failed before starting any components
		s.Stop()
		return err
	}

	if s.opts.EnablePprofServer {
		// Start pprof server with proper shutdown management
		pprofAddr := fmt.Sprintf("%s:%d", s.opts.ServerHost, s.opts.PprofPort)

		// Bind to port early to verify availability and avoid race condition
		// Keep listener open and pass it to server to ensure port is held
		listener, err := net.Listen("tcp", pprofAddr)
		if err != nil {
			s.Stop() // Clean up already started components
			return fmt.Errorf("failed to bind pprof server to %s: %w", pprofAddr, err)
		}

		// Store actual bound port (important for ephemeral port 0)
		s.mu.Lock()
		s.actualPprofPort = listener.Addr().(*net.TCPAddr).Port
		s.pprofServer = &http.Server{
			Addr: pprofAddr,
			// Use default pprof handlers
			Handler: nil,
		}
		server := s.pprofServer // Get reference while holding lock
		s.mu.Unlock()

		logx.As().Info().
			Int("configured_port", s.opts.PprofPort).
			Int("actual_port", s.actualPprofPort).
			Str("address", listener.Addr().String()).
			Msg("Pprof server bound to port")

		// Track pprof server goroutines for shutdown coordination
		s.shutdownWg.Add(1)
		// Capture port for logging (avoids race if actualPprofPort is modified externally)
		pprofPort := s.actualPprofPort
		go func() {
			defer s.shutdownWg.Done()
			logx.As().Info().
				Int("actual_port", pprofPort).
				Str("address", listener.Addr().String()).
				Msg("Starting pprof server")
			// Use Serve() with pre-opened listener to avoid race condition
			if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logx.As().Error().Err(err).Msg("pprof server failed")
			}
			logx.As().Debug().Msg("Pprof server stopped")
		}()

		// Shutdown pprof server when context is canceled
		s.shutdownWg.Add(1)
		go func() {
			defer s.shutdownWg.Done()
			<-s.ctx.Done()
			logx.As().Info().Msg("Shutting down pprof server...")
			// Use shorter timeout for hot reload scenarios (1 second instead of 5)
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
			defer cancel()

			if err := server.Shutdown(shutdownCtx); err != nil {
				switch {
				case errors.Is(err, context.DeadlineExceeded):
					logx.As().Warn().Err(err).Msg("Pprof server graceful shutdown timed out; forcing close")
					// Force close immediately for faster hot reload
					if closeErr := server.Close(); closeErr != nil {
						logx.As().Error().Err(closeErr).Msg("Failed to force close pprof server after timeout")
					}
				case errors.Is(err, http.ErrServerClosed):
					// Server already closed; no further action required
					logx.As().Debug().Err(err).Msg("Pprof server already closed before shutdown completed")
				default:
					logx.As().Error().Err(err).Msg("Unexpected pprof server shutdown error; forcing close")
					if closeErr := server.Close(); closeErr != nil {
						logx.As().Error().Err(closeErr).Msg("Failed to force close pprof server after unexpected shutdown error")
					}
				}
			} else {
				logx.As().Debug().Msg("Pprof server shut down successfully")
			}
		}()
	}

	// Start stats capture - if this fails, clean up already-started components
	if err := s.startCapturingStats(); err != nil {
		logx.As().Error().Err(err).Msg("Failed to start stats capture, cleaning up partial initialization...")
		s.Stop()
		return err
	}

	return nil
}

func (s *Sniffer) Stop() {
	// Check if already stopped (idempotent)
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		logx.As().Debug().Msg("Sniffer already stopped, skipping")
		return
	}

	// Mark as stopped immediately to prevent concurrent Stop() calls
	s.stopped = true

	// Read all state and copy to locals
	cancel := s.cancel
	snapshotPort := s.actualSnapshotPort
	pprofPort := s.actualPprofPort

	// Read config values
	var serverHost string
	var enablePprof bool
	var timeout time.Duration
	if s.opts != nil {
		serverHost = s.opts.ServerHost
		enablePprof = s.opts.EnablePprofServer
		timeout = s.opts.PortReleaseTimeout
	}

	// Clear state to allow restart
	// Note: We don't clear s.ctx because goroutines still need ctx.Done()
	s.cancel = nil
	s.pprofServer = nil
	s.mu.Unlock()

	// Early return if sniffer was never started
	if cancel == nil {
		logx.As().Debug().Msg("Sniffer never started, skipping shutdown")
		return
	}

	// Default timeout
	if timeout == 0 {
		timeout = 5 * time.Second
	}

	// Cancel context and wait for goroutines
	cancel()
	s.shutdownWg.Wait()

	// Verify that ports are actually released before returning
	// This ensures reliable hot reloads and prevents "address already in use" errors
	// The verification loop will retry with 100ms intervals up to the configured timeout
	if snapshotPort > 0 || pprofPort > 0 {
		logx.As().Debug().
			Int("snapshot_port", snapshotPort).
			Int("pprof_port", pprofPort).
			Dur("timeout", timeout).
			Msg("Verifying ports are released before completing shutdown...")
		s.verifyPortsReleased(snapshotPort, pprofPort, serverHost, enablePprof, timeout)
	} else {
		logx.As().Debug().Msg("No ports to verify (sniffer never acquired resources)")
	}

	// Final state clear after verifying shutdown
	s.mu.Lock()
	s.actualSnapshotPort = 0
	s.actualPprofPort = 0
	s.nextRotationHour = nil // Clear rotation state to start fresh on next Start()
	s.lastSnapshot = nil     // Clear last snapshot as well
	s.mu.Unlock()

	logx.As().Debug().Msg("Sniffer shutdown completed")
}

// verifyPortsReleased checks that the HTTP server ports are actually released
// by attempting to bind to them temporarily. This prevents race conditions
// during hot reloads where new servers try to bind before old servers fully release ports.
func (s *Sniffer) verifyPortsReleased(snapshotPort, pprofPort int, serverHost string, enablePprof bool, maxWait time.Duration) {
	if serverHost == "" {
		return
	}

	checkInterval := 100 * time.Millisecond
	startTime := time.Now()
	deadline := time.Now().Add(maxWait)

	portsToCheck := make(map[string]int)
	if snapshotPort > 0 {
		portsToCheck["snapshot"] = snapshotPort
	}
	if enablePprof && pprofPort > 0 {
		portsToCheck["pprof"] = pprofPort
	}

	if len(portsToCheck) == 0 {
		return // No ports to check
	}

	l := logx.As()
	for time.Now().Before(deadline) && len(portsToCheck) > 0 {
		for name, port := range portsToCheck {
			addr := fmt.Sprintf("%s:%d", serverHost, port)
			listener, err := net.Listen("tcp", addr)
			if err == nil {
				// Port is available - close listener and remove from check list
				if err := listener.Close(); err != nil {
					l.Warn().Err(err).
						Str("server", name).
						Str("address", addr).
						Msg("Warning: failed to close test listener for port verification")
				}
				delete(portsToCheck, name)
				l.Debug().
					Str("server", name).
					Str("address", addr).
					Msg("Port successfully released")
			}
		}

		if len(portsToCheck) > 0 {
			l.Debug().
				Any("ports_still_in_use", portsToCheck).
				Dur("waited_so_far", time.Since(startTime)).
				Dur("max_wait", maxWait).
				Dur("check_interval", checkInterval).
				Msg("Waiting for ports to be released...")
			time.Sleep(checkInterval)
		}
	}

	// Log warning for any ports that are still not released
	for name, port := range portsToCheck {
		addr := fmt.Sprintf("%s:%d", serverHost, port)
		l.Warn().
			Str("server", name).
			Str("address", addr).
			Dur("max_wait", maxWait).
			Msg("Port may not be fully released after shutdown")
	}
}

// startSnapshotServer starts an HTTP server to serve the last captured profiling data.
func (s *Sniffer) startSnapshotServer() error {
	if s.ctx == nil {
		return fmt.Errorf("sniffer context is nil")
	}
	serverURL := fmt.Sprintf("%s:%d", s.opts.ServerHost, s.opts.ServerPort)

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/last-snapshot", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		snapshot := s.lastSnapshot
		s.mu.Unlock()

		if snapshot == nil {
			http.Error(w, "Stats not available", http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(snapshot); err != nil {
			http.Error(w, "Failed to encode profiling data", http.StatusInternalServerError)
		}
	})

	server := &http.Server{
		Addr:    serverURL,
		Handler: mux,
	}

	// Bind to port early to verify availability and avoid race condition
	// Keep listener open and pass it to server to ensure port is held
	listener, err := net.Listen("tcp", serverURL)
	if err != nil {
		return fmt.Errorf("failed to bind snapshot server to %s: %w", serverURL, err)
	}

	// Store actual bound port (important for ephemeral port 0)
	s.mu.Lock()
	s.actualSnapshotPort = listener.Addr().(*net.TCPAddr).Port
	s.mu.Unlock()

	logx.As().Info().
		Int("configured_port", s.opts.ServerPort).
		Int("actual_port", s.actualSnapshotPort).
		Str("address", listener.Addr().String()).
		Msg("Snapshot server bound to port")

	// Track snapshot server goroutines for shutdown coordination
	s.shutdownWg.Add(1)
	// Capture port for logging (avoids race if actualSnapshotPort is modified externally)
	snapshotPort := s.actualSnapshotPort
	go func() {
		defer s.shutdownWg.Done()
		logx.As().Info().
			Int("actual_port", snapshotPort).
			Str("address", listener.Addr().String()).
			Msg("Starting snapshot server")
		// Use Serve() with pre-opened listener to avoid race condition
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			logx.As().Error().Err(err).Msg("snapshot server failed")
		}
		logx.As().Debug().Msg("Snapshot server stopped")
	}()

	s.shutdownWg.Add(1)
	go func(sv *http.Server) {
		defer s.shutdownWg.Done()
		<-s.ctx.Done()
		logx.As().Info().Msg("Shutting down snapshot server...")
		// Use shorter timeout for hot reload scenarios (1 second instead of 5)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
		defer cancel()

		if err := sv.Shutdown(shutdownCtx); err != nil {
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				logx.As().Warn().Err(err).Msg("Snapshot server graceful shutdown timed out; forcing close")
				// Force close immediately for faster hot reload
				if closeErr := sv.Close(); closeErr != nil {
					logx.As().Error().Err(closeErr).Msg("Failed to force close snapshot server after timeout")
				}
			case errors.Is(err, http.ErrServerClosed):
				// Server already closed; no further action required
				logx.As().Debug().Err(err).Msg("Snapshot server already closed before shutdown completed")
			default:
				logx.As().Error().Err(err).Msg("Unexpected snapshot server shutdown error; forcing close")
				if closeErr := sv.Close(); closeErr != nil {
					logx.As().Error().Err(closeErr).Msg("Failed to force close snapshot server after unexpected shutdown error")
				}
			}
		} else {
			logx.As().Debug().Msg("Snapshot server shut down successfully")
		}
	}(server)

	return nil
}

// startCapturingStats starts capturing runtime profiling data and writing them to a file.
// It is closed once the sniffer context is canceled.
func (s *Sniffer) startCapturingStats() error {
	if s.ctx == nil {
		return fmt.Errorf("sniffer context is nil")
	}

	if err := os.MkdirAll(s.opts.Directory, 0755); err != nil {
		return fmt.Errorf("failed to create output directory: %w", err)
	}

	interval, err := time.ParseDuration(s.opts.Interval)
	if err != nil {
		return fmt.Errorf("error parsing watch interval: %w", err)
	}

	statsFile := path.Join(s.opts.Directory, "stats.json")
	maxFileSize := int64(s.opts.MaxSize) * 1024 * 1024

	// Read port numbers under mutex protection to avoid race with Stop()
	s.mu.Lock()
	snapshotPort := s.actualSnapshotPort
	pprofPort := s.actualPprofPort
	s.mu.Unlock()

	// Track stats capture goroutine for shutdown coordination
	s.shutdownWg.Add(1)
	go func() {
		defer s.shutdownWg.Done()

		// Manage file handle entirely inside the goroutine
		var f *os.File
		var encoder *json.Encoder
		defer func() {
			// Close the file when goroutine exits
			if f != nil {
				fsx.CloseFile(f)
			}
		}()

		l := logx.As()
		for {
			select {
			case <-s.ctx.Done():
				logx.As().Debug().Msg("Stats capture stopped")
				return
			default:
				time.Sleep(interval)
				memStats, cpuStats := s.collectStats()

				if s.opts.FileLogging {
					f, encoder, err = s.rotateFileIfNeeded(f, encoder, statsFile, maxFileSize)
					if err != nil {
						logx.As().Error().Err(err).Msg("Failed to handle stats file")
						continue
					}

					if err = s.writeStatsToFile(encoder, memStats, cpuStats); err != nil {
						logx.As().Error().Err(err).Msg("Failed to write stats")
					}
				}

				l.Debug().
					Int("snapshot_port", snapshotPort).
					Int("pprof_port", pprofPort).
					Uint64("Alloc(MiB)", memStats.AllocMiB).
					Uint64("HeapAlloc(MiB)", memStats.HeapAllocMiB).
					Uint64("HeapSys(MiB)", memStats.HeapSysMiB).
					Uint64("HeapIdle(MiB)", memStats.HeapIdleMiB).
					Uint64("HeapInuse(MiB)", memStats.HeapInuseMiB).
					Uint64("HeapReleased(MiB)", memStats.HeapReleasedMiB).
					Uint64("HeapObjects", memStats.HeapObjects).
					Uint64("Mallocs", memStats.Mallocs).
					Uint64("Frees", memStats.Frees).
					Uint64("LiveObjects", memStats.LiveObjects).
					Uint64("Sys(MiB)", memStats.SysMiB).
					Uint32("NumGC", memStats.NumGC).
					Int("NumGoroutines", cpuStats.NumGoroutines).
					Int("NumCPU", cpuStats.NumCPU).
					Int64("NumCgoCalls", cpuStats.NumCgoCalls).
					Msg("Captured runtime profiling data")
			}
		}
	}()

	return nil
}

func (s *Sniffer) rotateFileIfNeeded(f *os.File, encoder *json.Encoder, filePath string, maxSize int64) (*os.File, *json.Encoder, error) {
	now := time.Now()

	if f == nil || encoder == nil {
		return s.createNewFile(filePath)
	}

	// Check if rotation is needed (protected by mutex)
	s.mu.Lock()
	needsRotation := s.nextRotationHour != nil && now.After(*s.nextRotationHour)
	s.mu.Unlock()

	if needsRotation {
		if err := f.Close(); err != nil {
			return nil, nil, fmt.Errorf("failed to close current file: %w", err)
		}

		info, err := os.Stat(filePath)
		if err != nil && !os.IsNotExist(err) {
			return nil, nil, fmt.Errorf("failed to stat file: %w", err)
		}

		if info.Size() >= maxSize {
			dir, fileName, ext := fsx.SplitFilePath(filePath)
			backupFileName := fmt.Sprintf("%s-%s", fileName, now.Format("2006-01-02T15-04-05.204"))
			backupPath := fsx.CombineFilePath(dir, backupFileName, ext)
			if err := os.Rename(filePath, backupPath); err != nil {
				return nil, nil, fmt.Errorf("failed to rotate file: %w", err)
			}
			logx.As().Info().Msg(fmt.Sprintf("Rotated stats file to %s", backupPath))
		}

		return s.createNewFile(filePath)
	}

	return f, encoder, nil
}

func (s *Sniffer) createNewFile(filePath string) (*os.File, *json.Encoder, error) {
	f, err := os.Create(filePath)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create new stats file: %w", err)
	}

	nextRotation := time.Now().Truncate(time.Hour).Add(time.Hour)

	s.mu.Lock()
	s.nextRotationHour = &nextRotation
	s.mu.Unlock()

	return f, json.NewEncoder(f), nil
}

func (s *Sniffer) collectStats() (*MemStats, *CPUStats) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	memStats := &MemStats{
		Alloc:           m.Alloc,
		AllocMiB:        m.Alloc / 1024 / 1024,
		HeapAlloc:       m.HeapAlloc,
		HeapAllocMiB:    m.HeapAlloc / 1024 / 1024,
		HeapSys:         m.HeapSys,
		HeapSysMiB:      m.HeapSys / 1024 / 1024,
		HeapIdle:        m.HeapIdle,
		HeapIdleMiB:     m.HeapIdle / 1024 / 1024,
		HeapInuse:       m.HeapInuse,
		HeapInuseMiB:    m.HeapInuse / 1024 / 1024,
		HeapReleased:    m.HeapReleased,
		HeapReleasedMiB: m.HeapReleased / 1024 / 1024,
		HeapObjects:     m.HeapObjects,
		Mallocs:         m.Mallocs,
		Frees:           m.Frees,
		LiveObjects:     m.Mallocs - m.Frees,
		Sys:             m.Sys,
		SysMiB:          m.Sys / 1024 / 1024,
		NumGC:           m.NumGC,
	}

	cpuStats := &CPUStats{
		NumGoroutines: runtime.NumGoroutine(),
		NumCPU:        runtime.NumCPU(),
		NumCgoCalls:   runtime.NumCgoCall(),
	}

	return memStats, cpuStats
}

func (s *Sniffer) writeStatsToFile(encoder *json.Encoder, memStats *MemStats, cpuStats *CPUStats) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastSnapshot = &Stats{
		Pid:       logx.GetPid(),
		Timestamp: time.Now().Format(time.RFC3339Nano),
		MemStats:  memStats,
		CPUStats:  cpuStats,
	}

	if err := encoder.Encode(s.lastSnapshot); err != nil {
		return fmt.Errorf("failed to write profiling data to file: %w", err)
	}
	return nil
}
