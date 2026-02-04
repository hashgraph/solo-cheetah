package config

import (
	"context"
	"sync"
	"time"

	"golang.hedera.com/solo-cheetah/pkg/fsx"
	"golang.hedera.com/solo-cheetah/pkg/logx"
)

// ChangeProbe monitors a configuration file for changes
type ChangeProbe struct {
	path        string
	lastHash    string
	lastModTime time.Time
	mu          sync.Mutex
}

// NewChangeProbe creates a new configuration probe for the given file path
func NewChangeProbe(cfg *Config) *ChangeProbe {
	return &ChangeProbe{
		path:        cfg.Path,
		lastHash:    cfg.Hash,
		lastModTime: cfg.LastModTime,
	}
}

// ProbeChanges periodically checks for configuration changes and notifies via the provided channel.
// The channel is closed when the probe stops (either due to context cancellation or error).
//
// Parameters:
//   - ctx: Context for cancellation
//   - delay: How often to check for changes
//   - ch: Channel to send change notifications on
func (p *ChangeProbe) ProbeChanges(ctx context.Context, delay time.Duration, ch chan struct{}) {
	defer close(ch)

	logx.As().Trace().Dur("interval", delay).Msg("Config probe started")
	ticker := time.NewTicker(delay)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			logx.As().Trace().Msg("Config probe stopping due to context cancellation")
			return
		case <-ticker.C:
			if p.HasChanged() {
				select {
				case ch <- struct{}{}:
					logx.As().Debug().Msg("Configuration change detected by probe")
				default:
					// Channel full, skip this signal (handler still processing previous change)
					logx.As().Warn().Msg("Configuration change detected but handler is still processing previous change")
				}
			}
		}
	}
}

// HasChanged checks if the configuration file has changed based on its modification time and hash.
// This function is concurrency-safe and can be called from multiple goroutines.
//
// Returns:
//   - true if the file has been modified, false otherwise
func (p *ChangeProbe) HasChanged() bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	hash, modTime, err := fsx.FileHashAndModTime(p.path)
	if err != nil {
		logx.As().Warn().Str("path", p.path).Err(err).Msg("Failed to check config file")
		return false
	}

	// If modification time is newer and hash is different, config changed
	if modTime.After(p.lastModTime) {
		if hash == p.lastHash {
			// File touched but content unchanged
			p.lastModTime = modTime
			return false
		}

		// Content changed
		p.lastHash = hash
		p.lastModTime = modTime
		return true
	}

	return false
}
