package config

import (
	"context"
	"os"
	"time"

	"golang.hedera.com/solo-cheetah/pkg/fsx"
	"golang.hedera.com/solo-cheetah/pkg/logx"
)

// ProbeChanges periodically checks for configuration changes and notifies via the provided channel.
func ProbeChanges(ctx context.Context, delay time.Duration, ch chan struct{}) {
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
			if HasChanged() {
				select {
				case ch <- struct{}{}:
					logx.As().Debug().Msg("Configuration change detected")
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
func HasChanged() bool {
	configMutex.Lock()
	defer configMutex.Unlock()

	info, err := os.Stat(config.Path)
	if err != nil {
		return false
	}

	hash, err := fsx.FileSha256(config.Path)
	if err != nil {
		logx.As().Warn().Str("path", config.Path).Err(err).Msg("Failed to compute config file hash")
		return false
	}

	modTime := info.ModTime()
	if modTime.After(config.LastModTime) {
		if hash == config.Hash {
			// update only mod time
			config.LastModTime = modTime
			return false
		}

		// update hash and mod time
		config.Hash = hash
		config.LastModTime = modTime
		return true
	}

	return false
}
