package storage

import "golang.hedera.com/solo-cheetah/internal/core"

// asCandidates wraps paths as upload candidates stored under their own names, as the processor does for files it
// doesn't convert.
func asCandidates(paths []string) []core.UploadCandidate {
	candidates := make([]core.UploadCandidate, 0, len(paths))
	for _, p := range paths {
		candidates = append(candidates, core.NewUploadCandidate(p))
	}
	return candidates
}
