package processor

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"golang.hedera.com/solo-cheetah/internal/config"
)

// KeyLayoutFailedMessage is the message of the ERROR entry logged when a file's object key can't be computed under
// its target's key layout (for example, a file that isn't a block file under the Hiero block stream layout).
//
// Set an alert on this message. Like a conversion failure, it fails the whole marker before anything is uploaded, so
// no file ever lands at a wrong key; the files stay where they are, and every retry fails the same way until a person
// removes the file or fixes the matcher patterns.
const KeyLayoutFailedMessage = "Key layout failed, marker not uploaded"

// KeyLayout names a target's objects by a fixed scheme instead of by their path under the scanner directory.
type KeyLayout interface {
	// ID is the layout's name under storage.<target>.keyLayout, e.g. "hieroBlockStream".
	ID() string
	// Key returns the object key, relative to the target's prefix, for the file a candidate stands for. name is the
	// candidate's Name (for a converted file, the original path with the converter's extension). It returns an error
	// for a file the layout can't name; the file must then not be uploaded.
	Key(name string) (string, error)
}

// newKeyLayout returns the layout cfg selects, or nil when cfg is nil (the target stores files under their path).
func newKeyLayout(cfg *config.KeyLayoutConfig) (KeyLayout, error) {
	if cfg == nil {
		return nil, nil
	}
	if cfg.HieroBlockStream == nil {
		return nil, errors.New("key layout: no layout set")
	}
	return newHieroBlockStreamLayout(cfg.HieroBlockStream)
}

// Hiero block stream file names, as the Hiero mirror node's importer reads them (hiero-mirror-node v0.169.1:
// BlockFile.getFilename, StreamType.toBucketFilename and BlockFileSource.getPaths).
const (
	// hieroBlockFileSuffix is the suffix of a converted block file, and of the object the mirror node reads.
	hieroBlockFileSuffix = ".blk.zstd"
	// hieroBlockNumberWidth is the width the mirror node zero-pads a block number to: 19 digits, the largest
	// signed 64-bit value's.
	hieroBlockNumberWidth = 19
	// hieroBlockSplitWidth is the number of digits in each folder the padded block number is split into.
	hieroBlockSplitWidth = 4
	// hieroCanonicalFolder and hieroConsensusNodeFolder are the folders under the network folder the mirror node
	// reads: the canonical one first, then the per-node ones.
	hieroCanonicalFolder     = "block"
	hieroConsensusNodeFolder = "consensus-node"
)

// hieroBlockFileName matches a converted block file's base name: one or more ASCII digits (any padding width; the
// consensus node writes 36), then ".blk.zstd". Nothing else: not ".blk.gz", not the ".mf" marker, no sign or spaces.
var hieroBlockFileName = regexp.MustCompile(`^([0-9]+)\.blk\.zstd$`)

// hieroBlockStreamLayout stores a block file where the Hiero mirror node's importer reads it: "<folder>/<split name>",
// where folder is "block" or "consensus-node/<nodeId>" and the split name is hieroBlockBucketFilename's.
type hieroBlockStreamLayout struct {
	folder string
}

// newHieroBlockStreamLayout returns the layout for cfg, checking it again so a processor never starts with a layout
// config validation would have rejected.
func newHieroBlockStreamLayout(cfg *config.HieroBlockStreamLayoutConfig) (*hieroBlockStreamLayout, error) {
	switch cfg.Folder {
	case "", config.HieroBlockFolderBlock:
		if cfg.NodeId != nil {
			return nil, fmt.Errorf("key layout %s: nodeId is only used with folder %q",
				config.KeyLayoutHieroBlockStream, config.HieroBlockFolderConsensusNode)
		}
		return &hieroBlockStreamLayout{folder: hieroCanonicalFolder}, nil
	case config.HieroBlockFolderConsensusNode:
		if cfg.NodeId == nil || *cfg.NodeId < 0 {
			return nil, fmt.Errorf("key layout %s: folder %q needs a non-negative nodeId",
				config.KeyLayoutHieroBlockStream, config.HieroBlockFolderConsensusNode)
		}
		return &hieroBlockStreamLayout{
			folder: path.Join(hieroConsensusNodeFolder, strconv.FormatInt(*cfg.NodeId, 10)),
		}, nil
	default:
		return nil, fmt.Errorf("key layout %s: invalid folder %q", config.KeyLayoutHieroBlockStream, cfg.Folder)
	}
}

// ID returns "hieroBlockStream".
func (l *hieroBlockStreamLayout) ID() string {
	return config.KeyLayoutHieroBlockStream
}

// Key returns "<folder>/<split name>" for a converted block file "<block number>.blk.zstd". The block number may have
// any number of leading zeros, but its value must fit in a signed 64-bit integer, as the mirror node's block numbers
// do (and so in 19 digits). Any other file name is an error.
func (l *hieroBlockStreamLayout) Key(name string) (string, error) {
	base := filepath.Base(name)
	m := hieroBlockFileName.FindStringSubmatch(base)
	if m == nil {
		return "", fmt.Errorf("%q is not a block file: want <block number>%s", base, hieroBlockFileSuffix)
	}
	number, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return "", fmt.Errorf("%q: block number does not fit in a signed 64-bit integer", base)
	}
	return path.Join(l.folder, hieroBlockBucketFilename(number)), nil
}

// hieroBlockBucketFilename returns the mirror node's object name for block number (which must not be negative): the
// number zero-padded to 19 digits, then ".blk.zstd", with a '/' after each run of 4 digits, as
// StreamType.toBucketFilename's replaceAll("(\\d{4})", "$1/") does. Block 123 is "0000/0000/0000/0000/123.blk.zstd".
func hieroBlockBucketFilename(number int64) string {
	padded := fmt.Sprintf("%0*d", hieroBlockNumberWidth, number)
	var b strings.Builder
	i := 0
	for ; i+hieroBlockSplitWidth <= len(padded); i += hieroBlockSplitWidth {
		b.WriteString(padded[i : i+hieroBlockSplitWidth])
		b.WriteByte('/')
	}
	b.WriteString(padded[i:])
	b.WriteString(hieroBlockFileSuffix)
	return b.String()
}

// keyLayoutError reports the layout and file a key couldn't be computed for, so the processor can log them as their
// own fields.
type keyLayoutError struct {
	// Layout is the ID of the key layout that rejected the file.
	Layout string
	// File is the scanned file the rejected candidate stands for.
	File string
	// Err is the layout's error.
	Err error
}

// Error returns "key layout <id>: <error>".
func (e *keyLayoutError) Error() string {
	return fmt.Sprintf("key layout %s: %s", e.Layout, e.Err)
}

// Unwrap returns the layout's error.
func (e *keyLayoutError) Unwrap() error {
	return e.Err
}
