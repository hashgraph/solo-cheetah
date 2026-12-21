package logx

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// captureConsole sends console output to a buffer for the rest of the test, then restores stdout and the default
// logger. Tests that use it reconfigure the global logger, so they must not run in parallel.
func captureConsole(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	consoleOut = &buf
	t.Cleanup(func() {
		consoleOut = os.Stdout
		_ = Initialize(LoggingConfig{ConsoleLogging: true})
	})
	return &buf
}

func TestInitialize_ConsoleFormatJSON(t *testing.T) {
	for _, format := range []string{"json", "JSON"} {
		t.Run(format, func(t *testing.T) {
			buf := captureConsole(t)
			require.NoError(t, Initialize(LoggingConfig{Level: "info", ConsoleLogging: true, ConsoleFormat: format}))

			As().Info().Str("pipeline", "record-streams").Msg("Pipeline started")
			As().Error().Str("file", "a.rcd.gz").Msg("Upload failed")

			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			require.Len(t, lines, 2)
			tests := []struct{ level, message, key, value string }{
				{"info", "Pipeline started", "pipeline", "record-streams"},
				{"error", "Upload failed", "file", "a.rcd.gz"},
			}
			for i, tt := range tests {
				var event map[string]any
				require.NoError(t, json.Unmarshal([]byte(lines[i]), &event), lines[i])
				assert.Equal(t, tt.level, event["level"])
				assert.Equal(t, tt.message, event["message"])
				assert.Equal(t, tt.value, event[tt.key])
				assert.Equal(t, float64(os.Getpid()), event["pid"])
				assert.NotEmpty(t, event["time"])
			}
		})
	}
}

func TestInitialize_ConsoleFormatText(t *testing.T) {
	for _, format := range []string{"", "text", "Text"} {
		t.Run("format="+format, func(t *testing.T) {
			buf := captureConsole(t)
			require.NoError(t, Initialize(LoggingConfig{Level: "info", ConsoleLogging: true, ConsoleFormat: format}))

			As().Info().Str("pipeline", "record-streams").Msg("Pipeline started")

			out := buf.String()
			assert.Contains(t, out, "Pipeline started")
			assert.Contains(t, out, "record-streams")
			assert.False(t, json.Valid(bytes.TrimSpace(buf.Bytes())), "text output must not be JSON: %s", out)
		})
	}
}

// TestInitialize_ConsoleLoggingOff checks that consoleLogging false writes nothing to the console, with or without
// file logging, and that file logging still works when the console is off.
func TestInitialize_ConsoleLoggingOff(t *testing.T) {
	t.Run("file only", func(t *testing.T) {
		buf := captureConsole(t)
		dir := t.TempDir()
		require.NoError(t, Initialize(LoggingConfig{
			Level:         "info",
			ConsoleFormat: ConsoleFormatJSON,
			FileLogging:   true,
			Directory:     dir,
			Filename:      "test.log",
			MaxSize:       1,
		}))

		As().Info().Msg("to the file only")

		assert.Empty(t, buf.String())
		data, err := os.ReadFile(filepath.Join(dir, "test.log"))
		require.NoError(t, err)
		assert.Contains(t, string(data), "to the file only")
	})

	t.Run("no output", func(t *testing.T) {
		buf := captureConsole(t)
		require.NoError(t, Initialize(LoggingConfig{Level: "info"}))

		As().Info().Msg("nowhere")

		assert.Empty(t, buf.String())
	})
}

// TestInitialize_InvalidConsoleFormat checks that an invalid format is rejected and leaves the current logger, and its
// level, as they were.
func TestInitialize_InvalidConsoleFormat(t *testing.T) {
	buf := captureConsole(t)
	require.NoError(t, Initialize(LoggingConfig{Level: "info", ConsoleLogging: true, ConsoleFormat: ConsoleFormatJSON}))

	err := Initialize(LoggingConfig{Level: "debug", ConsoleLogging: true, ConsoleFormat: "xml"})
	require.EqualError(t, err, `invalid console format "xml"; must be one of text, json`)

	As().Debug().Msg("dropped at info")
	As().Info().Msg("still json")

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	require.Len(t, lines, 1)
	var event map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &event), lines[0])
	assert.Equal(t, "still json", event["message"])
}

func TestValidateConsoleFormat(t *testing.T) {
	for _, format := range []string{"", "text", "json", "TEXT", "Json"} {
		assert.NoError(t, ValidateConsoleFormat(format), format)
	}
	for _, format := range []string{"logfmt", "xml", " json"} {
		assert.Error(t, ValidateConsoleFormat(format), format)
	}
}
