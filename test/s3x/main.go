package main

import (
	"context"
	"fmt"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/pkg/logx"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"
)

// IsReachable checks if the S3 endpoint is reachable by sending a HEAD request.
func IsReachable(httpClient *http.Client, endpoint string) error {
	defer httpClient.CloseIdleConnections()

	resp, err := httpClient.Head(endpoint)
	if err != nil {
		return fmt.Errorf("endpoint %s is not reachable: %w", endpoint, err)
	}

	defer func(Body io.ReadCloser) {
		err = Body.Close()
		if err != nil {
			logx.As().Warn().Err(err).Msg("failed to close response body")
		}
	}(resp.Body)

	logx.As().Info().Str("endpoint", endpoint).Str("status", resp.Status).Msgf("Endpoint is reachable using HEAD request, ignore http status.")
	return nil
}

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	httpClient := &http.Client{
		Timeout: 1 * time.Second,
	}

	err := logx.Initialize(&logx.LoggingConfig{
		Level:          "debug",
		ConsoleLogging: true,
		FileLogging:    false,
		Directory:      "",
		Filename:       "",
		MaxSize:        0,
		MaxBackups:     0,
		MaxAge:         0,
		Compress:       false,
	})
	if err != nil {
		panic(err)
	}

	dataDir := os.Getenv("DATA_DIR")
	fmt.Println(dataDir)
	if dataDir != "" {
		logx.As().Info().
			Str("data_dir", dataDir).
			Msg("Using DATA_DIR environment variable")
	} else {
		dataDir = "/tmp/solo-cheetah"
		logx.As().Info().
			Str("data_dir", dataDir).
			Msg("DATA_DIR environment variable not set, using default")
	}

	delayEnv := os.Getenv("DELAY")
	if delayEnv != "" {
		logx.As().Info().
			Str("delay", delayEnv).
			Msg("Using DELAY environment variable")
	} else {
		delayEnv = "5s"
		logx.As().Info().
			Str("delay", delayEnv).
			Msg("DELAY environment variable not set, using default")
	}

	delay, err := time.ParseDuration(delayEnv)
	if err != nil {
		logx.As().Fatal().
			Err(err).
			Msg("Failed to parse DELAY environment variable")
		return
	}

	batchSizeEnv := os.Getenv("BATCH_SIZE")
	if batchSizeEnv == "" {
		batchSizeEnv = "10"
		logx.As().Info().
			Str("batch_size", batchSizeEnv).
			Msg("BATCH_SIZE environment variable not set, using default")
	}
	batchSize, err := strconv.Atoi(batchSizeEnv)
	if err != nil {
		logx.As().Fatal().
			Err(err).
			Msg("Failed to parse BATCH_SIZE environment variable")
		return
	}

	bucketConfig := config.BucketConfig{
		Enabled:           false,
		Bucket:            "test-bucket",
		Region:            "us-east-1",
		Prefix:            "tmp",
		Endpoint:          "localhost:9000",
		AccessKey:         "solo-cheetah",
		SecretKey:         "changeme",
		UseSSL:            false,
		CreateIfNotExists: false,
	}

	logx.As().Info().
		Str("data_dir", dataDir).
		Str("storage_type", "S3").
		Str("endpoint", bucketConfig.Endpoint).
		Str("bucket", bucketConfig.Bucket).
		Msg("Starting S3 Upload Service")

	client, err := minio.New(bucketConfig.Endpoint, &minio.Options{
		Creds:      credentials.NewStaticV4(bucketConfig.AccessKey, bucketConfig.SecretKey, ""),
		Secure:     bucketConfig.UseSSL,
		MaxRetries: 3,
	})
	if err != nil {
		logx.As().Fatal().
			Err(err).
			Msg("Failed to create MinIO minioClient")
	}
	// List files in the directory dataDir
	f, err := os.Open(dataDir)
	if err != nil {
		logx.As().Error().Err(err).Msg("Failed to open data directory")
		return
	}
	defer f.Close()

	// continuously check for files and upload them
	for {
		logx.As().Info().
			Msg("Checking for files to upload...")

		files, err := f.ReadDir(batchSize)
		if err != nil {
			logx.As().Error().
				Err(err).
				Str("dir", dataDir).
				Msg("Failed to read directory")
			time.Sleep(10 * time.Second)
			continue
		}

		logx.As().Info().
			Int("file_count", len(files)).
			Str("data_dir", dataDir).
			Msg("Found files in directory")

		err = IsReachable(httpClient, "http://"+bucketConfig.Endpoint)
		if err == nil {
			for _, file := range files {
				logx.As().Info().Str("file_name", file.Name()).Msg("Processing file")
				if file.IsDir() {
					continue // Skip directories
				}

				filePath := dataDir + "/" + file.Name()
				logx.As().Info().
					Str("file", filePath).
					Msg("Found file to upload")

				// Upload the file to the bucket
				fmt.Println(">>>>>>>>>>>>>>>>>HERE >>>>>>>>>>>>>>>>>>>>>>")
				info, err := client.FPutObject(ctx, bucketConfig.Bucket, bucketConfig.Prefix+"/"+file.Name(), filePath, minio.PutObjectOptions{})
				if err != nil {
					logx.As().Error().
						Err(err).
						Str("file", filePath).
						Msg("Failed to upload file")
					continue
				}

				logx.As().Info().
					Str("file", filePath).
					Str("etag", info.ETag).
					Int64("size", info.Size).
					Msg("File uploaded successfully")
				time.Sleep(100 * time.Millisecond)
			}

			if len(files) == 0 {
				logx.As().Warn().
					Err(err).
					Msg("No files found to upload, sleeping for 10 seconds")
			}
		} else {
			logx.As().Error().
				Err(err).
				Str("endpoint", bucketConfig.Endpoint).
				Msg("S3 endpoint is not reachable, skipping upload")
		}

		// Sleep for a while before checking again
		time.Sleep(delay)
	}

}
