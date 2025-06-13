package utils

import (
	"bytes"
	"fmt"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
	"golang.hedera.com/solo-cheetah/pkg/logx"
	"path/filepath"
	"text/template"
)

// TplVarMarkerName is the template variable used to represent the marker file name in file extension patterns.
const TplVarMarkerName = "markerName"

// FindCandidateFiles searches for files matching the specified patterns based on the provided marker.
func FindCandidateFiles(marker string, filePatterns []string) ([]string, error) {
	if len(filePatterns) == 0 {
		return []string{}, nil
	}

	markerDir, markerName, _ := fsx.SplitFilePath(marker)
	var candidates []string
	for _, tmplStr := range filePatterns {
		var candidatePattern string
		if IsFileExtension(tmplStr) { // it is a file extension like .rcd.gz or .log
			candidatePattern = fsx.CombineFilePath(markerDir, markerName, tmplStr)
		} else { // try it is as a template
			tmpl, err := template.New("pattern").Parse(tmplStr)
			if err != nil {
				return nil, fmt.Errorf("failed to parse template for file extension '%s': %w", tmplStr, err)
			}

			var buf bytes.Buffer
			err = tmpl.Execute(&buf, map[string]string{
				TplVarMarkerName: markerName,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to execute template for file extension '%s': %w", tmplStr, err)
			}

			candidatePattern = filepath.Join(markerDir, buf.String())
		}

		matches, err := filepath.Glob(candidatePattern)
		if err != nil {
			return nil, fmt.Errorf("failed to glob pattern '%s': %w", candidatePattern, err)
		}

		logx.As().Trace().
			Str("pattern", candidatePattern).
			Str("matches", fmt.Sprintf("%+v", matches)).
			Msg("Checked candidate file pattern")

		for _, match := range matches {
			candidates = append(candidates, match)
		}
	}

	return candidates, nil
}

func ComputeDestinationBucketPath(rootDir string, srcFile string, bucketPathPrefix string) string {
	srcDir, fileName, ext := fsx.SplitFilePath(srcFile)
	relSubDirs, err := filepath.Rel(rootDir, srcDir)
	if err != nil || relSubDirs == "." {
		relSubDirs = ""
	}
	destDir := filepath.Join(bucketPathPrefix, relSubDirs)
	dest := fsx.CombineFilePath(destDir, fileName, ext)
	return dest
}
