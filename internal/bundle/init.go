package bundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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

// Init writes a manifest and main.go for a plugin that previews files with an extension as text.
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
