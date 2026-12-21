package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func nodeID(v int64) *int64 { return &v }

// keyLayoutPipeline returns a pipeline with a blob target and a localDir target. blob gets the given converters and
// key layout; localDir is a plain, disabled target unless a test sets it up.
func keyLayoutPipeline(converters []string, layout *KeyLayoutConfig) *PipelineConfig {
	return &PipelineConfig{
		Name:    "blocks",
		Scanner: &ScannerConfig{Directory: "/opt/hgcapp/blockStreams/block-0.0.3"},
		Processor: &ProcessorConfig{
			Storage: &StorageConfig{
				Blob:     &BlobConfig{Enabled: true, URL: "s3://bucket", Converters: converters, KeyLayout: layout},
				LocalDir: &LocalDirConfig{},
			},
			Conversion: &ConversionConfig{StagingDir: "/tmp/staging", GzipToZstd: &GzipToZstdConfig{Level: "default"}},
		},
	}
}

func hieroLayout(folder string, id *int64) *KeyLayoutConfig {
	return &KeyLayoutConfig{HieroBlockStream: &HieroBlockStreamLayoutConfig{Folder: folder, NodeId: id}}
}

func TestValidateKeyLayoutConfig(t *testing.T) {
	zstd := []string{ConverterGzipToZstd}
	tests := []struct {
		name     string
		pipeline *PipelineConfig
		wantErr  string
	}{
		{name: "no key layout", pipeline: keyLayoutPipeline(nil, nil)},
		{name: "nil processor", pipeline: &PipelineConfig{Name: "x"}},
		{name: "canonical folder", pipeline: keyLayoutPipeline(zstd, hieroLayout(HieroBlockFolderBlock, nil))},
		{name: "default folder", pipeline: keyLayoutPipeline(zstd, hieroLayout("", nil))},
		{name: "consensus node folder", pipeline: keyLayoutPipeline(zstd, hieroLayout(HieroBlockFolderConsensusNode, nodeID(3)))},
		{name: "node 0", pipeline: keyLayoutPipeline(zstd, hieroLayout(HieroBlockFolderConsensusNode, nodeID(0)))},
		{
			name:     "no layout set",
			pipeline: keyLayoutPipeline(zstd, &KeyLayoutConfig{}),
			wantErr:  "storage.blob.keyLayout: no layout set; must set hieroBlockStream",
		},
		{
			name:     "invalid folder",
			pipeline: keyLayoutPipeline(zstd, hieroLayout("consensus-node", nil)),
			wantErr:  `storage.blob.keyLayout.hieroBlockStream.folder: invalid folder "consensus-node"; must be one of block, consensusNode`,
		},
		{
			name:     "consensus node folder without nodeId",
			pipeline: keyLayoutPipeline(zstd, hieroLayout(HieroBlockFolderConsensusNode, nil)),
			wantErr:  `storage.blob.keyLayout.hieroBlockStream.nodeId: required with folder "consensusNode"`,
		},
		{
			name:     "negative nodeId",
			pipeline: keyLayoutPipeline(zstd, hieroLayout(HieroBlockFolderConsensusNode, nodeID(-1))),
			wantErr:  "storage.blob.keyLayout.hieroBlockStream.nodeId: must be non-negative, got -1",
		},
		{
			name:     "nodeId with the canonical folder",
			pipeline: keyLayoutPipeline(zstd, hieroLayout(HieroBlockFolderBlock, nodeID(3))),
			wantErr: `storage.blob.keyLayout.hieroBlockStream.nodeId: only used with folder "consensusNode"; ` +
				`remove it, or set folder to "consensusNode"`,
		},
		{
			name:     "without the gzipToZstd converter",
			pipeline: keyLayoutPipeline(nil, hieroLayout(HieroBlockFolderBlock, nil)),
			wantErr:  "storage.blob.keyLayout.hieroBlockStream: requires the gzipToZstd converter; add it to storage.blob.converters",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateKeyLayoutConfig(tt.pipeline)
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Equal(t, tt.wantErr, err.Error())
		})
	}

	t.Run("a disabled target is checked too", func(t *testing.T) {
		p := keyLayoutPipeline(nil, nil)
		p.Processor.Storage.LocalDir = &LocalDirConfig{Enabled: false, KeyLayout: hieroLayout(HieroBlockFolderBlock, nil)}
		err := ValidateKeyLayoutConfig(p)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "storage.localDir.keyLayout.hieroBlockStream: requires the gzipToZstd converter")
	})
}

// writeBlockStreamConfig writes a config with one block stream pipeline whose blob target has the given keyLayout
// block (indented YAML under keyLayout:) and returns its path.
func writeBlockStreamConfig(t *testing.T, converters, keyLayout string) string {
	t.Helper()
	dir := t.TempDir()
	configFile := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(configFile, []byte(`
pipelines:
  - name: block-streams
    enabled: true
    scanner:
      directory: `+filepath.Join(dir, "blockStreams", "block-0.0.3")+`
      pattern: .mf
      batchSize: 10
    processor:
      maxProcessors: 1
      fileMatcherConfigs:
        - matcherType: basic
          patterns: [.blk.gz]
      conversion:
        stagingDir: `+filepath.Join(dir, "staging")+`
      storage:
        blob:
          enabled: true
          url: s3://bucket?region=us-east-1
          prefix: testnet
          converters: `+converters+`
          keyLayout:
`+keyLayout), 0o600))
	return configFile
}

func TestInitialize_KeyLayout(t *testing.T) {
	t.Run("folder defaults to block", func(t *testing.T) {
		cfg, err := Initialize(writeBlockStreamConfig(t, "[gzipToZstd]", `            hieroBlockStream: {}
`))
		require.NoError(t, err)
		hbs := cfg.Pipelines[0].Processor.Storage.Blob.KeyLayout.HieroBlockStream
		require.NotNil(t, hbs)
		assert.Equal(t, HieroBlockFolderBlock, hbs.Folder)
		assert.Nil(t, hbs.NodeId)
	})

	t.Run("consensus node folder and nodeId", func(t *testing.T) {
		cfg, err := Initialize(writeBlockStreamConfig(t, "[gzipToZstd]", `            hieroBlockStream:
              folder: consensusNode
              nodeId: 0
`))
		require.NoError(t, err)
		hbs := cfg.Pipelines[0].Processor.Storage.Blob.KeyLayout.HieroBlockStream
		require.NotNil(t, hbs)
		assert.Equal(t, HieroBlockFolderConsensusNode, hbs.Folder)
		require.NotNil(t, hbs.NodeId, "nodeId 0 is set, not missing")
		assert.Equal(t, int64(0), *hbs.NodeId)
	})

	t.Run("refused without gzipToZstd", func(t *testing.T) {
		_, err := Initialize(writeBlockStreamConfig(t, "[]", `            hieroBlockStream:
              folder: block
`))
		require.Error(t, err)
		assert.Contains(t, err.Error(),
			"pipeline[0].processor.storage.blob.keyLayout.hieroBlockStream: requires the gzipToZstd converter")
	})

	t.Run("refused without nodeId for the consensus node folder", func(t *testing.T) {
		_, err := Initialize(writeBlockStreamConfig(t, "[gzipToZstd]", `            hieroBlockStream:
              folder: consensusNode
`))
		require.Error(t, err)
		assert.Contains(t, err.Error(),
			`pipeline[0].processor.storage.blob.keyLayout.hieroBlockStream.nodeId: required with folder "consensusNode"`)
	})
}
