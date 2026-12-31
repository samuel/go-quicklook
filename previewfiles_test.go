package quicklook

import (
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func TestPreviewFiles(t *testing.T) {
	const small, large = 1_000, 200_000
	content := func(size int) func(io.Writer) error {
		return func(w io.Writer) error {
			_, err := w.Write(make([]byte, size))
			return err
		}
	}
	create := func(t *testing.T, f *previewFiles, size int) string {
		t.Helper()
		path, err := f.create(".test", content(size))
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	check := func(t *testing.T, dir string, want ...string) {
		t.Helper()
		got, err := filepath.Glob(filepath.Join(dir, "*"))
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("files = %v, want %v", got, want)
		}
	}
	t.Run("keeps the latest", func(t *testing.T) {
		f := &previewFiles{dir: filepath.Join(t.TempDir(), "files"), maxSize: 100_000}
		a, b, c := create(t, f, small), create(t, f, small), create(t, f, small)
		check(t, f.dir, a, b, c)
		if ext := filepath.Ext(a); ext != ".test" {
			t.Errorf("extension = %q", ext)
		}
		d := create(t, f, large) // over the maximum by itself
		check(t, f.dir, c, d)
		e := create(t, f, small)
		check(t, f.dir, d, e)
	})
	t.Run("removes abandoned files", func(t *testing.T) {
		ended := &previewFiles{dir: t.TempDir(), maxSize: math.MaxInt64}
		running := &previewFiles{dir: ended.dir, maxSize: math.MaxInt64}
		create(t, ended, small)
		a := create(t, running, small)
		if err := ended.files[0].file.Close(); err != nil { // releases the lock
			t.Fatal(err)
		}
		(&previewFiles{dir: ended.dir}).removeAbandoned()
		check(t, ended.dir, a)
	})
	t.Run("keeps new files during a cleanup", func(t *testing.T) {
		// Each one stands for a process.
		dir := t.TempDir()
		var wg sync.WaitGroup
		for range 8 {
			f := &previewFiles{dir: dir, maxSize: math.MaxInt64}
			wg.Go(func() {
				for range 50 {
					path, err := f.create(".test", content(small))
					if err != nil {
						t.Error(err)
						return
					}
					if _, err := os.Stat(path); err != nil {
						t.Error(err)
						return
					}
				}
			})
		}
		wg.Wait()
	})
	t.Run("leaves nothing after a failure", func(t *testing.T) {
		f := &previewFiles{dir: t.TempDir()}
		failure := errors.New("failure")
		if _, err := f.create(".test", func(io.Writer) error { return failure }); !errors.Is(err, failure) {
			t.Errorf("got %v, want %v", err, failure)
		}
		check(t, f.dir)
	})
}
