package bundle

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"samuelks.com/quicklook"
	"samuelks.com/quicklook/internal/settings"
)

// Setting is a setting of an installed app. Its text can be shown in a terminal.
type Setting struct {
	Name, Description, Value string
	Values                   []string
}

// Settings returns the settings of the app.
func (a *App) Settings(ctx context.Context) ([]*Setting, error) {
	dir, err := settings.Dir(a.BundleID)
	if err != nil {
		return nil, err
	}
	chosen, err := settings.Load(dir)
	if err != nil {
		return nil, err
	}
	// The app runs in its sandbox.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	binary := filepath.Join(a.Path, "Contents", "MacOS", strings.TrimSuffix(filepath.Base(a.Path), ".app"))
	out, err := output(ctx, binary, quicklook.RenderCommand, "-settings")
	if err != nil {
		if strings.Contains(err.Error(), "flag provided but not defined") {
			return nil, fmt.Errorf("%s was built with a version of %s that doesn't have settings", a.Name, libraryPath)
		}
		return nil, fmt.Errorf("listing the settings of %s: %w", a.Name, err)
	}
	var declared []settings.Setting
	if err := json.Unmarshal([]byte(out), &declared); err != nil {
		return nil, fmt.Errorf("parsing the settings of %s: %w", a.Name, err)
	}
	list := make([]*Setting, len(declared))
	for i, s := range declared {
		list[i] = &Setting{Name: printable(s.Name), Description: printable(s.Description), Value: printable(s.Value(chosen))}
		for _, v := range s.Values {
			list[i].Values = append(list[i].Values, printable(v))
		}
	}
	return list, nil
}

// Setting returns the setting with a name.
func (a *App) Setting(ctx context.Context, name string) (*Setting, error) {
	list, err := a.Settings(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(s *Setting) bool { return s.Name == name })
	if i < 0 {
		return nil, fmt.Errorf("%s has no setting named %q: goql settings %s shows the names", a.Name, name, a.Name)
	}
	return list[i], nil
}

// ChangeSetting changes a setting for the next previews.
func (a *App) ChangeSetting(ctx context.Context, name, value string) error {
	s, err := a.Setting(ctx, name)
	if err != nil {
		return err
	}
	if !slices.Contains(s.Values, value) {
		return fmt.Errorf("%s can't be %q: use %s", name, value, strings.Join(s.Values, ", "))
	}
	dir, err := settings.Dir(a.BundleID)
	if err != nil {
		return err
	}
	chosen, err := settings.Load(dir)
	if err != nil {
		return err
	}
	if chosen == nil {
		chosen = make(map[string]string)
	}
	chosen[name] = value
	if err := settings.Create(dir); err != nil {
		return err
	}
	return settings.Save(dir, chosen)
}
