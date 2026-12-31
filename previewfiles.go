package quicklook

import (
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

const (
	// An extension keeps its latest files up to this size, and at least minPreviewFiles.
	previewFilesSize = 100 << 20
	minPreviewFiles  = 2
)

// previewFiles creates the files for one kind of preview. Quick Look only plays audio from a file, and it changes the
// colors of an image that it gets as data or that an extension draws.
//
// A file has to exist while its preview is open, since Quick Look reads it again when the size of the window
// changes. Extensions aren't told when a preview closes, so each one keeps its latest files. They stay
// locked until the process ends, and then another extension removes them.
type previewFiles struct {
	dir     string
	maxSize int64

	mu    sync.Mutex
	files []previewFile // oldest first
}

type previewFile struct {
	file *os.File // open to hold the lock
	size int64
}

// create makes a file with what write writes to it, whose name ends with ext such as ".tiff". It also removes files that aren't needed anymore.
func (f *previewFiles) create(ext string, write func(io.Writer) error) (string, error) {
	f.removeAbandoned()
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		return "", err
	}
	file, err := f.createLocked(ext)
	if err != nil {
		return "", err
	}
	if err := write(file); err != nil {
		remove(file)
		return "", err
	}
	fi, err := file.Stat()
	if err != nil {
		remove(file)
		return "", err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.files = append(f.files, previewFile{file, fi.Size()})
	var total int64
	for _, old := range f.files {
		total += old.size
	}
	for len(f.files) > minPreviewFiles && total > f.maxSize {
		total -= f.files[0].size
		remove(f.files[0].file)
		f.files = slices.Delete(f.files, 0, 1)
	}
	return file.Name(), nil
}

// createLocked creates an empty file and locks it. Until it's locked, another preview or process can take it for
// an abandoned one and remove it.
func (f *previewFiles) createLocked(ext string) (*os.File, error) {
	for range 100 {
		file, err := os.CreateTemp(f.dir, "*"+ext)
		if err != nil {
			return nil, err
		}
		if tryLock(file) {
			if _, err := os.Stat(file.Name()); err == nil {
				return file, nil
			}
		}
		remove(file)
	}
	return nil, errors.New("can't lock the file of a preview")
}

// removeAbandoned removes the files of processes that ended.
func (f *previewFiles) removeAbandoned() {
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Error("Failed to list the files of previews", "dir", f.dir, "err", err)
		}
		return
	}
	for _, e := range entries {
		file, err := os.Open(filepath.Join(f.dir, e.Name()))
		if err != nil {
			continue // another process removed it
		}
		if tryLock(file) {
			remove(file)
		} else {
			file.Close() //nolint:errcheck // nothing is written
		}
	}
}

func remove(file *os.File) {
	if err := errors.Join(os.Remove(file.Name()), file.Close()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Error("Failed to remove the file of a preview", "err", err)
	}
}
