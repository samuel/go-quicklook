package bundle

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
)

const starterMain = `package main

import (
	"context"
	"os"

	"samuelks.com/quicklook"
)

func main() {
	quicklook.Handle(TYPE, quicklook.Handler{Preview: preview})
	quicklook.Main()
}

func preview(_ context.Context, req *quicklook.Request) (quicklook.Preview, error) {
	b, err := os.ReadFile(req.Path)
	if err != nil {
		return nil, err
	}
	return &quicklook.DataPreview{ContentType: quicklook.TypePlainText, Data: b}, nil
}
`

// Init writes a manifest and main.go for an extension that previews files with an extension as text.
func Init(dir, name, bundleID, ext string) error {
	ext = strings.TrimPrefix(ext, ".")
	m := &Manifest{
		Name:      name,
		BundleID:  bundleID,
		Version:   "0.1.0",
		MinimumOS: defaultMinimumOS,
		Types: []Type{{
			ID:          bundleID + "." + ext,
			Declare:     DeclareExported,
			Description: strings.ToUpper(ext) + " file",
			Extensions:  []string{ext},
			ConformsTo:  []string{"public.data"},
			Preview:     true,
		}},
	}
	if err := m.Validate(); err != nil {
		return err
	}
	var manifest bytes.Buffer
	enc := json.NewEncoder(&manifest)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		return err
	}
	files := map[string][]byte{
		ManifestName: manifest.Bytes(),
		"main.go":    []byte(strings.Replace(starterMain, "TYPE", strconv.Quote(m.Types[0].ID), 1)),
	}
	for name := range files {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return fmt.Errorf("%s already exists", name)
		}
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

const libraryPath = "samuelks.com/quicklook"

// InitModule creates a Go module in a directory that isn't in one, and adds the library at a version
// such as "v1.0.0" or "latest". It returns the module path, or an empty string if the directory is
// already in a module.
func InitModule(ctx context.Context, dir, version string) (string, error) {
	goCommand := func(args ...string) (string, error) {
		return output(ctx, "go", append([]string{"-C", dir}, args...)...)
	}
	gomod, err := goCommand("env", "GOMOD")
	if err != nil {
		return "", err
	}
	if gomod = strings.TrimSpace(gomod); gomod != "" && gomod != os.DevNull {
		return "", nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	path := modulePath(filepath.Base(abs))
	if _, err := goCommand("mod", "init", path); err != nil {
		return "", err
	}
	if _, err := goCommand("get", libraryPath+"@"+version); err != nil {
		return "", err
	}
	_, err = goCommand("mod", "tidy")
	return path, err
}

var notModulePathRE = regexp.MustCompile(`[^a-z0-9]+`)

// modulePath returns a valid module path based on a directory's name.
func modulePath(name string) string {
	name = strings.Trim(notModulePathRE.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if name == "" {
		name = "app"
	}
	return "example.com/" + name
}

// LibraryVersion returns the version of the library that this program was built from, or "latest" if
// it isn't a published version. The generated bundles have to match the library.
func LibraryVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Path != libraryPath || info.Main.Sum == "" {
		return "latest"
	}
	return info.Main.Version
}
