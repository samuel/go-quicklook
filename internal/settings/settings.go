// Package settings stores the values that a user chose for an app's settings. The app, its extensions, and goql
// share a file outside of the sandboxes, which the entitlements of the app and extensions give access to.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
)

const fileName = "settings.json"

// Setting is a choice between values.
type Setting struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Default     string   `json:"default"`
	Values      []string `json:"values"`
	// Switch is set if the values are off and on.
	Switch bool `json:"switch,omitempty"`
}

// Value returns the chosen value, or the default if there isn't a valid one.
func (s *Setting) Value(chosen map[string]string) string {
	if v := chosen[s.Name]; slices.Contains(s.Values, v) {
		return v
	}
	return s.Default
}

var bundleIDRE = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)

// RelativeDir returns the directory for the settings of an app, relative to the user's home directory.
func RelativeDir(bundleID string) string {
	return "Library/Application Support/goql/" + bundleID
}

// Dir returns the directory for the settings of an app.
func Dir(bundleID string) (string, error) {
	if !bundleIDRE.MatchString(bundleID) {
		return "", fmt.Errorf("invalid bundle identifier %q", bundleID)
	}
	// $HOME can be the sandbox's container.
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	return filepath.Join(u.HomeDir, RelativeDir(bundleID)), nil
}

// Load returns the chosen values by name. It's empty if nothing was saved.
func Load(dir string) (map[string]string, error) {
	path := filepath.Join(dir, fileName)
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var values map[string]string
	if err := json.Unmarshal(b, &values); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return values, nil
}

// Save replaces the chosen values. The directory has to exist.
func Save(dir string, values map[string]string) error {
	b, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return err
	}
	// An extension can read the file at any time, so it can't be partly written.
	path := filepath.Join(dir, fileName)
	if err := os.WriteFile(path+".new", append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// Change saves the value of one setting and keeps the others.
func Change(dir, name, value string) error {
	chosen, err := Load(dir)
	if err != nil {
		return err
	}
	if chosen == nil {
		chosen = make(map[string]string)
	}
	chosen[name] = value
	return Save(dir, chosen)
}

// Create creates the directory, since the sandbox doesn't let the app do that.
func Create(dir string) error { return os.MkdirAll(dir, 0o700) }

// Remove removes the settings and the directory.
func Remove(dir string) error {
	for _, path := range []string{filepath.Join(dir, fileName+".new"), filepath.Join(dir, fileName), dir} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	os.Remove(filepath.Dir(dir)) //nolint:errcheck // it's not empty if other apps have settings
	return nil
}
