package core

import (
	"golang.hedera.com/solo-cheetah/pkg/fsx"
	"path/filepath"
	"strings"
)

// IsFileExtension checks if the provided string is a valid file extension.
// for now, we only support extension begin with dot. We may support glob pattern or regex later
func IsFileExtension(ext string) bool {
	if len(ext) > 0 && ext[0] != '.' {
		return false
	}

	return true
}

func ComputeDestinationBucketPath(rootDir string, srcFile string, bucketPathPrefix string) string {
	srcDir, fileName, ext := fsx.SplitFilePath(srcFile)
	relSubDirs := strings.TrimPrefix(filepath.Clean(srcDir), filepath.Clean(rootDir))
	destDir := filepath.Join(bucketPathPrefix, relSubDirs)
	dest := fsx.CombineFilePath(destDir, fileName, ext)
	return filepath.Clean(dest)
}
