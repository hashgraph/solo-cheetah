package storage

import (
	"fmt"
	"github.com/minio/minio-go/v7"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
	"strings"
)

func ComputeChecksum(src string, checksumType minio.ChecksumType) (string, error) {
	var err error
	var checksum string

	switch checksumType {
	case minio.ChecksumSHA256:
		checksum, err = fsx.FileSha256(src)
	case minio.ChecksumCRC32C:
		checksum, err = fsx.FileCRC32C(src)
	default:
		return "", fmt.Errorf("unsupported or empty checksum type: %q", checksumType)
	}

	if err != nil {
		return "", fmt.Errorf("failed to calculate file checksum (%s): %w", checksumType.Key(), err)
	}

	return checksum, nil
}

func ToMinioChecksumType(checksumType string) (minio.ChecksumType, error) {
	switch strings.ToUpper(checksumType) {
	case minio.ChecksumSHA256.String():
		return minio.ChecksumSHA256, nil
	case minio.ChecksumCRC32C.String():
		return minio.ChecksumCRC32C, nil
	default:
		return 0, fmt.Errorf("unsupported or empty checksum type: %q", checksumType)
	}
}
