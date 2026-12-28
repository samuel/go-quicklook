// Package bundle builds, signs, and installs the app that contains Quick Look extensions.
package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"samuelks.com/quicklook/internal/shim"
)

// ManifestName is the name of the manifest file in a project's directory.
const ManifestName = "quicklook.json"

const defaultMinimumOS = "15.0"

// Manifest describes an app and its extensions.
type Manifest struct {
	Name      string `json:"name"`
	BundleID  string `json:"bundleID"`
	Version   string `json:"version"`
	MinimumOS string `json:"minimumOS,omitempty"`
	Copyright string `json:"copyright,omitempty"`
	Types     []Type `json:"types"`
}

// Declare says who defines a uniform type identifier.
type Declare string

// Values for Declare.
const (
	DeclareImported Declare = "imported" // defined by someone else
	DeclareExported Declare = "exported" // defined by the app's author
	DeclareNone     Declare = "none"     // already declared by the system or another app
)

// Type is a file type that the app supports. If Preview, Thumbnail, and Open aren't set then the type
// is only declared, which is enough for the system to preview a type that conforms to one it supports,
// such as public.source-code.
type Type struct {
	ID           string   `json:"id"`
	Declare      Declare  `json:"declare"`
	Description  string   `json:"description,omitempty"`
	Extensions   []string `json:"extensions,omitempty"`
	MIMETypes    []string `json:"mimeTypes,omitempty"`
	ConformsTo   []string `json:"conformsTo,omitempty"`
	ReferenceURL string   `json:"referenceURL,omitempty"`
	Preview      bool     `json:"preview"`
	Thumbnail    bool     `json:"thumbnail"`
	// Open adds the app to Finder's "Open With" menu for the type.
	Open bool `json:"open,omitempty"`
}

// LoadManifest reads and validates the manifest in a project's directory.
func LoadManifest(dir string) (*Manifest, error) {
	path := filepath.Join(dir, ManifestName)
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m, err := ParseManifest(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

// ParseManifest parses and validates a manifest.
func ParseManifest(b []byte) (*Manifest, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("unexpected data after the manifest")
	}
	if m.MinimumOS == "" {
		m.MinimumOS = defaultMinimumOS
	}
	return &m, m.Validate()
}

var (
	identifierRE = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
	versionRE    = regexp.MustCompile(`^\d+(\.\d+){0,2}$`)
	nameRE       = regexp.MustCompile(`^[\pL\pN][\pL\pN _.-]*$`)
)

// Validate returns every problem with the manifest.
func (m *Manifest) Validate() error {
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if !nameRE.MatchString(m.Name) {
		fail("name %q must start with a letter or digit and contain only letters, digits, spaces, and ._-", m.Name)
	}
	if !identifierRE.MatchString(m.BundleID) {
		fail("bundleID %q must look like com.example.MyApp", m.BundleID)
	}
	if !versionRE.MatchString(m.Version) {
		fail("version %q must look like 1.0.0", m.Version)
	}
	if !versionRE.MatchString(m.MinimumOS) {
		fail("minimumOS %q must look like %s", m.MinimumOS, defaultMinimumOS)
	} else if major, _ := strconv.Atoi(strings.Split(m.MinimumOS, ".")[0]); major < 15 {
		fail("minimumOS %s is too old: goql requires macOS 15 or later", m.MinimumOS)
	}
	if len(m.extensions()) == 0 {
		fail("types must have at least one type with preview or thumbnail set to true")
	}
	seen := make(map[string]bool)
	for i, t := range m.Types {
		name := t.ID
		if name == "" {
			name = fmt.Sprintf("types[%d]", i)
		}
		if seen[t.ID] {
			fail("%s: listed more than once", name)
		}
		seen[t.ID] = true
		for _, err := range t.validate() {
			fail("%s: %w", name, err)
		}
	}
	return errors.Join(errs...)
}

func (t *Type) validate() []error {
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	switch {
	case strings.HasPrefix(t.ID, "dyn."):
		fail("dynamic identifiers can't be used: declare a type for the file extension")
	case slices.Contains([]string{"public.data", "public.item", "public.content"}, t.ID):
		fail("too general: Quick Look needs specific types")
	case !identifierRE.MatchString(t.ID):
		fail("id %q must look like com.example.type", t.ID)
	}
	switch t.Declare {
	case DeclareNone:
		if !t.Preview && !t.Thumbnail && !t.Open {
			fail("preview, thumbnail, or open must be true")
		}
		if t.Description != "" || t.ReferenceURL != "" || len(t.Extensions)+len(t.MIMETypes)+len(t.ConformsTo) != 0 {
			fail(`description, extensions, mimeTypes, conformsTo, and referenceURL aren't used when declare is "none"`)
		}
	case DeclareImported, DeclareExported:
		if strings.HasPrefix(t.ID, "public.") || strings.HasPrefix(t.ID, "com.apple.") {
			fail(`identifiers owned by Apple can't be declared: use an identifier of your own or set declare to "none"`)
		}
		if t.Description == "" {
			fail("description is required")
		}
		if len(t.Extensions)+len(t.MIMETypes) == 0 {
			fail("extensions or mimeTypes is required")
		}
		if len(t.ConformsTo) == 0 {
			fail(`conformsTo is required: use "public.image" for images and "public.data" if nothing else fits`)
		}
		for _, ext := range t.Extensions {
			if ext == "" || strings.HasPrefix(ext, ".") || strings.Contains(ext, "/") {
				fail("extension %q must not be empty, start with a period, or contain a slash", ext)
			}
		}
	default:
		fail(`declare must be "imported", "exported", or "none"`)
	}
	return errs
}

// TypeForPath returns the type declared for a file's extension, or nil if there isn't one.
func (m *Manifest) TypeForPath(path string) *Type {
	ext := strings.TrimPrefix(filepath.Ext(path), ".")
	for i, t := range m.Types {
		if slices.ContainsFunc(t.Extensions, func(e string) bool { return strings.EqualFold(e, ext) }) {
			return &m.Types[i]
		}
	}
	return nil
}

// typeForFile is like TypeForPath, but it also finds types that the manifest doesn't declare by asking macOS for the
// type of the file.
func (m *Manifest) typeForFile(path string) *Type {
	if t := m.TypeForPath(path); t != nil {
		return t
	}
	id, err := shim.FileType(path)
	if err != nil {
		return nil
	}
	return m.typeForID(id)
}

// typeForID returns the type with an identifier, or nil if there isn't one.
func (m *Manifest) typeForID(id string) *Type {
	i := slices.IndexFunc(m.Types, func(t Type) bool { return t.ID == id })
	if i < 0 {
		return nil
	}
	return &m.Types[i]
}

// AppName returns the file name of the app.
func (m *Manifest) AppName() string { return m.Name + ".app" }
