package core

import (
	"github.com/stretchr/testify/assert"
	"testing"
)

func TestIsValidExtension(t *testing.T) {
	tests := []struct {
		name     string
		ext      string
		expected bool
	}{
		{
			name:     "Valid extension with dot",
			ext:      ".txt",
			expected: true,
		},
		{
			name:     "Invalid extension without dot",
			ext:      "txt",
			expected: false,
		},
		{
			name:     "Invalid extension with glob pattern",
			ext:      "*.txt",
			expected: false,
		},
		{
			name:     "Empty extension",
			ext:      "",
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsFileExtension(tt.ext)
			assert.Equal(t, tt.expected, result)
		})
	}
}
