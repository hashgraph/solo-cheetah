package utils

import (
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestFindCandidateFiles(t *testing.T) {
	tmpDir := t.TempDir()
	defer func() {
		_ = os.RemoveAll(tmpDir) // Clean up the temporary directory after the test
	}()

	// Create test files
	files := []string{
		"2025-06-11T10_37_31.362477218Z.rcd_sig",
		"2025-06-11T10_37_31.362477218Z.rcd.gz",
		"sidecar/2025-06-11T10_37_31.362477218Z_01.gz",
		"sidecar/2025-06-11T10_37_31.362477218Z_02.gz",
		"2025-06-11T10_37_31.362477218Z.log",
	}
	for _, f := range files {
		fullPath := filepath.Join(tmpDir, f)
		err := os.MkdirAll(filepath.Dir(fullPath), 0o755)
		require.NoError(t, err)
		if _, err = os.Create(fullPath); err != nil {
			t.Fatalf("failed to create file %s: %v", fullPath, err)
		}
	}

	marker := filepath.Join(tmpDir, "2025-06-11T10_37_31.362477218Z.rcd_sig")
	patterns := []string{
		"sidecar/{{.markerName}}_*.gz",
		"{{.markerName}}.rcd.gz",
		".log",  // just an extension
		"*.log", // glob pattern
	}

	got, err := FindCandidateFiles(marker, patterns)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{
		filepath.Join(tmpDir, "sidecar/2025-06-11T10_37_31.362477218Z_01.gz"),
		filepath.Join(tmpDir, "sidecar/2025-06-11T10_37_31.362477218Z_02.gz"),
		filepath.Join(tmpDir, "2025-06-11T10_37_31.362477218Z.rcd.gz"),
		filepath.Join(tmpDir, "2025-06-11T10_37_31.362477218Z.log"),
	}

	// Check that all expected files are found
	for _, w := range want {
		found := false
		for _, g := range got {
			if g == w {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected file %s not found in result", w)
		}
	}
}

func TestFindCandidateFiles_InvalidTemplate(t *testing.T) {
	tmpDir := t.TempDir()
	marker := filepath.Join(tmpDir, "dummy.rcd_sig")
	// Invalid template syntax
	patterns := []string{"sidecar/{{.markerName}_*.gz"}

	_, err := FindCandidateFiles(marker, patterns)
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to parse template")
}

func TestFindCandidateFiles_InvalidGlobPattern(t *testing.T) {
	tmpDir := t.TempDir()
	marker := filepath.Join(tmpDir, "dummy.rcd_sig")
	// Valid template, but invalid glob pattern (contains invalid character for glob)
	patterns := []string{"sidecar/{{.markerName}}_[*.gz"}

	_, err := FindCandidateFiles(marker, patterns)
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to compile glob pattern")
}

func TestFindCandidateFiles_EmptyPatterns(t *testing.T) {
	tmpDir := t.TempDir()
	marker := filepath.Join(tmpDir, "dummy.rcd_sig")
	patterns := []string{}

	files, err := FindCandidateFiles(marker, patterns)
	require.NoError(t, err)
	require.Empty(t, files)
}

func TestComputeDestinationBucketPath(t *testing.T) {
	rootDir := "/data/root"
	srcFile := filepath.Join(rootDir, "subdir", "file.txt")
	bucketPathPrefix := "bucket/prefix"

	got := ComputeDestinationBucketPath(rootDir, srcFile, bucketPathPrefix)
	want := filepath.Join(bucketPathPrefix, "subdir", "file.txt")
	require.Equal(t, want, got)
}

func TestComputeDestinationBucketPath_NoSubdir(t *testing.T) {
	rootDir := "/data/root"
	srcFile := filepath.Join(rootDir, "file.txt")
	bucketPathPrefix := "bucket/prefix"

	got := ComputeDestinationBucketPath(rootDir, srcFile, bucketPathPrefix)
	want := filepath.Join(bucketPathPrefix, "file.txt")
	require.Equal(t, want, got)
}
