package bundle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// App is an installed app that was built by this package.
type App struct {
	Path     string
	Name     string
	BundleID string
	Version  string
	Source   *Source // nil if it was built from a local directory

	types appTypes
}

// appTypes is what an app tells macOS about file types, as decoded from JSON.
type appTypes struct {
	Imported, Exported any
	// Supported has the content types of each extension by the name of the extension.
	Supported map[string]any
}

// applicationsDir returns the directory for installed apps.
func applicationsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Applications"), nil
}

// InstalledApps returns the installed apps in order of name.
func InstalledApps(ctx context.Context) ([]*App, error) {
	if err := requireMacOS(); err != nil {
		return nil, err
	}
	dir, err := applicationsDir()
	if err != nil {
		return nil, err
	}
	return appsIn(ctx, dir)
}

// FindApp returns the installed app with a name, ignoring case.
func FindApp(ctx context.Context, name string) (*App, error) {
	apps, err := InstalledApps(ctx)
	if err != nil {
		return nil, err
	}
	name = strings.TrimSuffix(name, ".app")
	for _, app := range apps {
		if strings.EqualFold(app.Name, name) {
			return app, nil
		}
	}
	return nil, fmt.Errorf("no installed app is named %q: goql list shows the names", name)
}

func appsIn(ctx context.Context, dir string) ([]*App, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var apps []*App
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".app" || !entry.IsDir() {
			continue
		}
		app, err := readApp(ctx, filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", entry.Name(), err)
		}
		if app != nil {
			apps = append(apps, app)
		}
	}
	return apps, nil
}

// readApp returns nil if the app wasn't built by this package.
func readApp(ctx context.Context, path string) (*App, error) {
	supported := make(map[string]any)
	for _, e := range allExtensions() {
		plist := infoPath(extensionPath(path, e))
		if _, err := os.Stat(plist); errors.Is(err, os.ErrNotExist) {
			continue
		}
		var info struct {
			NSExtension struct {
				NSExtensionPrincipalClass string
				NSExtensionAttributes     struct{ QLSupportedContentTypes any }
			}
		}
		if err := readPlist(ctx, plist, &info); err != nil || info.NSExtension.NSExtensionPrincipalClass != e.class {
			continue // an extension of some other app
		}
		supported[e.name] = info.NSExtension.NSExtensionAttributes.QLSupportedContentTypes
	}
	if len(supported) == 0 {
		return nil, nil
	}
	var info struct {
		CFBundleName, CFBundleIdentifier, CFBundleShortVersionString string
		UTImportedTypeDeclarations, UTExportedTypeDeclarations       any
		GoqlSource                                                   *Source
	}
	if err := readPlist(ctx, infoPath(path), &info); err != nil {
		return nil, err
	}
	return &App{
		Path:     path,
		Name:     info.CFBundleName,
		BundleID: info.CFBundleIdentifier,
		Version:  info.CFBundleShortVersionString,
		Source:   info.GoqlSource,
		types: appTypes{
			Imported:  info.UTImportedTypeDeclarations,
			Exported:  info.UTExportedTypeDeclarations,
			Supported: supported,
		},
	}, nil
}

func infoPath(bundle string) string { return filepath.Join(bundle, "Contents", "Info.plist") }

func readPlist(ctx context.Context, path string, v any) error {
	out, err := output(ctx, "plutil", "-convert", "json", "-o", "-", path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(out), v); err != nil {
		return fmt.Errorf("parsing %s: %w", path, err)
	}
	return nil
}

// Uninstall removes the app and its settings, and stops its extensions.
func (a *App) Uninstall(ctx context.Context) error {
	return uninstall(ctx, a.Path, a.BundleID)
}

// SameTypes reports whether an app built from the manifest supports and declares the same file types.
func (a *App) SameTypes(m *Manifest) (bool, error) {
	info := m.appInfo(nil)
	want := appTypes{
		Imported:  info["UTImportedTypeDeclarations"],
		Exported:  info["UTExportedTypeDeclarations"],
		Supported: make(map[string]any),
	}
	for _, e := range m.extensions() {
		want.Supported[e.name] = e.types
	}
	// Convert to the types that JSON is decoded to.
	b, err := json.Marshal(want)
	if err != nil {
		return false, err
	}
	want = appTypes{}
	if err := json.Unmarshal(b, &want); err != nil {
		return false, err
	}
	return reflect.DeepEqual(a.types, want), nil
}
