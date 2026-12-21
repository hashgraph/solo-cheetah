package processor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"sync"

	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/core"
	"golang.hedera.com/solo-cheetah/pkg/logx"
)

const (
	// stagedFilePrefix starts the name of every staged file. Only files with this prefix are removed as stale when a
	// processor starts, so nothing else in a staging directory is touched.
	stagedFilePrefix = "cheetah-"
	// stagingDirMode is the mode of the staging directories a processor creates.
	stagingDirMode = 0o750
)

// Converter converts a file before it is uploaded, writing the result to a staging directory.
//
// A converter is created per processor by its registered ConverterFactory, and only that processor's upload loop
// calls it, one file at a time, so an implementation need not be safe for concurrent use.
//
// To add a converter: implement this interface, register a factory under a new ID with RegisterConverter (in an init
// function), and add the ID and any options to internal/config (ConversionConfig, knownConverters and the validation
// in validator.go). The processor, the upload path and Target need no change.
type Converter interface {
	// ID is the converter's registered ID, as listed in storage.<target>.converters.
	ID() string
	// Matches reports whether the converter converts the file at path. A file no converter matches is uploaded as
	// found.
	Matches(path string) bool
	// Convert converts the file at path into the converter's staging directory and returns the candidate to upload:
	// Src is the staged file (created with CreateStagedFile) and Name the path it is stored under. The processor sets
	// Origin to path, so the original is removed after a successful upload, and deletes Src once every target has
	// finished. On error, Convert must leave no staged file behind. Convert stops when ctx is done.
	Convert(ctx context.Context, path string) (core.UploadCandidate, error)
	// Close releases the converter's resources. The converter must not be used afterward.
	Close() error
}

// ConverterFactory creates a converter that stages files in dir. dir exists, belongs to this converter in one
// processor, and has had stale staged files removed. cfg is the pipeline's conversion settings and is never nil.
type ConverterFactory func(dir string, cfg *config.ConversionConfig) (Converter, error)

var (
	convertersMux sync.RWMutex
	converters    = map[string]ConverterFactory{}
	// converterIDPattern keeps an ID usable as a directory name: it names the converter's staging subdirectory.
	converterIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// RegisterConverter makes a converter available under id. It panics if id is not a valid directory name
// ([A-Za-z0-9][A-Za-z0-9._-]*), if factory is nil, or if id is already registered: all are programming errors.
func RegisterConverter(id string, factory ConverterFactory) {
	if !converterIDPattern.MatchString(id) {
		panic(fmt.Sprintf("processor: invalid converter ID %q", id))
	}
	if factory == nil {
		panic(fmt.Sprintf("processor: nil factory for converter %q", id))
	}

	convertersMux.Lock()
	defer convertersMux.Unlock()
	if _, dup := converters[id]; dup {
		panic(fmt.Sprintf("processor: converter %q registered twice", id))
	}
	converters[id] = factory
}

// unregisterConverter removes a registration. Tests use it to clean up converters they register.
func unregisterConverter(id string) {
	convertersMux.Lock()
	defer convertersMux.Unlock()
	delete(converters, id)
}

// RegisteredConverters returns the registered converter IDs, sorted.
func RegisteredConverters() []string {
	convertersMux.RLock()
	defer convertersMux.RUnlock()
	ids := make([]string, 0, len(converters))
	for id := range converters {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// lookupConverter returns the factory registered under id.
func lookupConverter(id string) (ConverterFactory, error) {
	convertersMux.RLock()
	factory, ok := converters[id]
	convertersMux.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unknown converter %q; registered converters: %v", id, RegisteredConverters())
	}
	return factory, nil
}

// newConverters creates one converter per distinct ID the targets list, each staging in its own subdirectory of
// baseDir (named after its ID). On error, the converters created so far are closed.
func newConverters(targets []Target, baseDir string, cfg *config.ConversionConfig) (map[string]Converter, error) {
	var ids []string
	for _, t := range targets {
		for _, id := range t.Converters {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if cfg == nil {
		cfg = &config.ConversionConfig{}
	}

	created := make(map[string]Converter, len(ids))
	fail := func(err error) (map[string]Converter, error) {
		closeConverters(created)
		return nil, err
	}
	for _, id := range ids {
		factory, err := lookupConverter(id)
		if err != nil {
			return fail(err)
		}
		dir := filepath.Join(baseDir, id)
		if err := prepareStagingDir(dir); err != nil {
			return fail(fmt.Errorf("converter %s: %w", id, err))
		}
		c, err := factory(dir, cfg)
		if err != nil {
			return fail(fmt.Errorf("create converter %s: %w", id, err))
		}
		created[id] = c
	}
	return created, nil
}

// closeConverters closes every converter, returning the first error.
func closeConverters(cs map[string]Converter) error {
	var firstErr error
	for _, c := range cs {
		if err := c.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// prepareStagingDir creates dir if needed and removes staged files left in it by a previous run (a crash, or a
// shutdown mid-upload). dir must belong to a single converter in a single processor.
func prepareStagingDir(dir string) error {
	if err := os.MkdirAll(dir, stagingDirMode); err != nil {
		return fmt.Errorf("create staging directory %s: %w", dir, err)
	}

	stale, err := filepath.Glob(filepath.Join(dir, stagedFilePrefix+"*"))
	if err != nil {
		return fmt.Errorf("list stale staged files in %s: %w", dir, err)
	}
	for _, f := range stale {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove stale staged file %s: %w", f, err)
		}
	}
	return nil
}

// CreateStagedFile creates a new, uniquely named file in a converter's staging directory, with the given extension
// (e.g. ".zstd"). Converters must create their output with it, so a file left behind by a crash is removed when the
// processor next starts.
func CreateStagedFile(dir, ext string) (*os.File, error) {
	return os.CreateTemp(dir, stagedFilePrefix+"*"+ext)
}

// conversionKey identifies one file converted by one converter.
type conversionKey struct {
	converter string
	path      string
}

// candidatesForTargets returns, for each of the processor's targets in order, the candidates to upload to it, and
// the staged files to remove once every upload has finished.
//
// Each file a target receives is converted by the first converter in the target's list that matches it, or
// uploaded as found if none does. A file is converted at most once per converter, however many targets use the
// result. For a target with a key layout, each candidate's Key is then set from its Name (after conversion); a file
// the layout rejects fails the whole marker with a *keyLayoutError, before anything is uploaded to any target. On
// error, every file staged so far is removed and none is returned.
func (p *processor) candidatesForTargets(ctx context.Context, paths []string) ([][]core.UploadCandidate, []string, error) {
	converted := make(map[conversionKey]core.UploadCandidate)
	var staged []string
	perTarget := make([][]core.UploadCandidate, len(p.targets))

	for i, target := range p.targets {
		candidates := make([]core.UploadCandidate, 0, len(paths))
		for _, path := range paths {
			var candidate core.UploadCandidate
			if c := p.converterFor(target, path); c == nil {
				candidate = core.NewUploadCandidate(path)
			} else {
				key := conversionKey{converter: c.ID(), path: path}
				var done bool
				candidate, done = converted[key]
				if !done {
					var err error
					candidate, err = convertFile(ctx, c, path)
					if err != nil {
						removeStaged(staged)
						return nil, nil, err
					}
					converted[key] = candidate
					// Never treat the original as staged: deleting it here would lose the file if an upload failed.
					if candidate.Src != path {
						staged = append(staged, candidate.Src)
					}
				}
			}

			// The key is set on this target's copy only: another target may store the same file under another key.
			if layout := p.keyLayoutFor(i); layout != nil {
				objectKey, err := layout.Key(candidate.Name)
				if err != nil {
					removeStaged(staged)
					return nil, nil, &keyLayoutError{Layout: layout.ID(), File: path, Err: err}
				}
				candidate.Key = objectKey
			}
			candidates = append(candidates, candidate)
		}
		perTarget[i] = candidates
	}

	return perTarget, staged, nil
}

// keyLayoutFor returns the key layout of the i-th target, or nil if it has none.
func (p *processor) keyLayoutFor(i int) KeyLayout {
	if i < len(p.keyLayouts) {
		return p.keyLayouts[i]
	}
	return nil
}

// converterFor returns the first of the target's converters that matches path, or nil.
func (p *processor) converterFor(target Target, path string) Converter {
	for _, id := range target.Converters {
		if c := p.converters[id]; c != nil && c.Matches(path) {
			return c
		}
	}
	return nil
}

// convertFile runs one conversion and checks its result. The candidate's Origin is always path, so removal after a
// successful upload deletes the original, whatever the converter returned.
func convertFile(ctx context.Context, c Converter, path string) (core.UploadCandidate, error) {
	candidate, err := c.Convert(ctx, path)
	if err == nil && (candidate.Src == "" || candidate.Name == "") {
		_ = removeIfSet(candidate.Src)
		err = errors.New("converter returned a candidate without a source or a name")
	}
	if err != nil {
		return core.UploadCandidate{}, &conversionError{Converter: c.ID(), Src: path, Err: err}
	}
	candidate.Origin = path
	return candidate, nil
}

// removeIfSet removes path if it is not empty.
func removeIfSet(path string) error {
	if path == "" {
		return nil
	}
	return os.Remove(path)
}

// conversionError reports the converter and source file a conversion failed on, so the processor can log them as
// their own fields.
type conversionError struct {
	// Converter is the ID of the converter that failed.
	Converter string
	// Src is the file that could not be converted.
	Src string
	// Err is the cause.
	Err error
}

// Error returns the cause's message, prefixed with the converter ID.
func (e *conversionError) Error() string { return fmt.Sprintf("converter %s: %s", e.Converter, e.Err) }

// Unwrap returns the cause.
func (e *conversionError) Unwrap() error { return e.Err }

// removeStaged deletes staged files, logging (not returning) failures: a leftover file is removed when the
// processor next starts.
func removeStaged(paths []string) {
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			logx.As().Warn().Err(err).Str("staged", p).Msg("Failed to remove staged file")
		}
	}
}

// contextReader wraps an io.Reader and checks for context cancellation before each read, so a long conversion stops
// when the pipeline does.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

// newContextReader returns a reader that reads from r until ctx is done.
func newContextReader(ctx context.Context, r io.Reader) *contextReader {
	return &contextReader{ctx: ctx, r: r}
}

// Read returns the context's error once it is done, and otherwise reads from the wrapped reader.
func (cr *contextReader) Read(p []byte) (int, error) {
	select {
	case <-cr.ctx.Done():
		return 0, cr.ctx.Err()
	default:
		return cr.r.Read(p)
	}
}
