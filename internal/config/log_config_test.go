package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.hedera.com/solo-cheetah/pkg/logx"
)

func TestValidateLogConfig(t *testing.T) {
	tests := []struct {
		name    string
		log     *logx.LoggingConfig
		wantErr string
	}{
		{name: "nil block uses the defaults", log: nil},
		{name: "empty format", log: &logx.LoggingConfig{}},
		{name: "text", log: &logx.LoggingConfig{ConsoleFormat: "text"}},
		{name: "json", log: &logx.LoggingConfig{ConsoleFormat: "json"}},
		{name: "case-insensitive", log: &logx.LoggingConfig{ConsoleFormat: "JSON"}},
		{
			name:    "unknown format",
			log:     &logx.LoggingConfig{ConsoleFormat: "logfmt"},
			wantErr: `log.consoleFormat: invalid console format "logfmt"; must be one of text, json`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateLogConfig(tt.log)
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.EqualError(t, err, tt.wantErr)
		})
	}
}

// TestInitialize_LogConfig checks how the log block is read from YAML. A block that leaves out consoleLogging and
// consoleFormat (as the config solo-operator generates does) must keep the console on, as text.
func TestInitialize_LogConfig(t *testing.T) {
	tests := []struct {
		name        string
		yaml        string
		wantConsole bool
		wantFormat  string
		wantErr     string
	}{
		{
			name:        "no log block",
			yaml:        "pipelines: []\n",
			wantConsole: true,
			wantFormat:  logx.ConsoleFormatText,
		},
		{
			name:        "log block without console keys",
			yaml:        "log:\n  level: debug\n  fileLogging: false\npipelines: []\n",
			wantConsole: true,
			wantFormat:  logx.ConsoleFormatText,
		},
		{
			name:        "json console",
			yaml:        "log:\n  consoleFormat: json\npipelines: []\n",
			wantConsole: true,
			wantFormat:  logx.ConsoleFormatJSON,
		},
		{
			name:        "console off",
			yaml:        "log:\n  consoleLogging: false\n  fileLogging: true\npipelines: []\n",
			wantConsole: false,
			wantFormat:  logx.ConsoleFormatText,
		},
		{
			name:    "invalid format",
			yaml:    "log:\n  consoleFormat: xml\npipelines: []\n",
			wantErr: `configuration validation failed: log.consoleFormat: invalid console format "xml"; must be one of text, json`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tt.yaml), 0o600))

			cfg, err := Initialize(path)
			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, cfg.Log)
			assert.Equal(t, tt.wantConsole, cfg.Log.ConsoleLogging)
			assert.Equal(t, tt.wantFormat, cfg.Log.ConsoleFormat)
		})
	}
}
