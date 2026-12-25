package bundle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"samuelks.com/quicklook/internal/settings"
)

const lsregister = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"

// InstalledPath returns where Install puts the app.
func (b *Builder) InstalledPath() (string, error) {
	dir, err := applicationsDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, b.Manifest.AppName()), nil
}

// Install builds the app, copies it to ~/Applications, and waits for macOS to register its
// extensions.
func (b *Builder) Install(ctx context.Context) (string, error) {
	if err := b.CheckInstall(ctx); err != nil {
		return "", err
	}
	dest, err := b.InstalledPath()
	if err != nil {
		return "", err
	}
	// Build outside of the project's directory so that there's no second copy for macOS to find.
	tmp, err := os.MkdirTemp("", "goql-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // nothing to do about a leftover temporary directory
	app, err := b.Build(ctx, tmp)
	if err != nil {
		return "", err
	}

	if _, err := os.Stat(dest); err == nil {
		b.warnSigner(ctx, dest, app)
		if err := stop(ctx, dest); err != nil {
			return "", err
		}
		if err := os.RemoveAll(dest); err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", err
	}
	if _, err := output(ctx, "ditto", app, dest); err != nil {
		return "", err
	}

	if dir, err := settings.Dir(b.Manifest.BundleID); err != nil {
		return "", err
	} else if err := settings.Create(dir); err != nil {
		return "", err
	}

	b.logf("Registering")
	if err := b.unregisterBuild(ctx); err != nil {
		return "", err
	}
	if _, err := output(ctx, lsregister, "-f", "-R", dest); err != nil {
		return "", err
	}
	if err := b.register(ctx, dest); err != nil {
		return "", err
	}
	// Files can have a cached thumbnail from before the app was installed.
	for _, args := range [][]string{{"-r"}, {"-r", "cache"}} {
		if _, err := output(ctx, "qlmanage", args...); err != nil {
			return "", err
		}
	}
	return dest, nil
}

func (b *Builder) warnSigner(ctx context.Context, installed, app string) {
	before, err1 := signer(ctx, installed)
	after, err2 := signer(ctx, app)
	if err1 == nil && err2 == nil && before != after {
		b.logf("Warning: the installed app was signed by a different signer (%s, now %s). macOS may ask for "+
			"permission to use its existing data, and previews wait until you answer.", before, after)
	}
}

// stop ends running extensions of an installed app.
func stop(ctx context.Context, app string) error {
	pattern := "^" + regexp.QuoteMeta(filepath.Join(app, "Contents", "PlugIns")+"/")
	_, err := output(ctx, "pkill", "-f", pattern)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil // nothing was running
	}
	return err
}

// register registers the extensions of an installed app and waits until macOS keeps them registered.
func (b *Builder) register(ctx context.Context, app string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// A registration can be dropped shortly after it's added while macOS updates its database.
	const stable = 6
	for _, e := range b.Manifest.extensions() {
		path := extensionPath(app, e)
		for seen := 0; seen < stable; {
			regs, err := registrations(ctx, e.bundleID(b.Manifest))
			if err == nil && containsPath(regs, path) {
				seen++
			} else if err == nil {
				seen = 0
				_, err = output(ctx, "pluginkit", "-a", path)
			}
			if err != nil && ctx.Err() == nil {
				return err
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("macOS didn't register the %s extension: run goql doctor", e.name)
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
	return nil
}

// unregisterBuild makes macOS forget the app in the build directory. Otherwise it can use that copy
// instead of the installed one, since they have the same identifier.
func (b *Builder) unregisterBuild(ctx context.Context) error {
	app, err := filepath.Abs(filepath.Join(b.BuildDir(), b.Manifest.AppName()))
	if err != nil {
		return err
	}
	if _, err := os.Stat(app); err != nil {
		return nil //nolint:nilerr // there's no build
	}
	// This fails if it isn't registered.
	output(ctx, lsregister, "-u", app) //nolint:errcheck // see above
	return nil
}

// Uninstall removes the app from ~/Applications. It returns false if it wasn't installed.
func (b *Builder) Uninstall(ctx context.Context) (bool, error) {
	if err := requireMacOS(); err != nil {
		return false, err
	}
	app, err := b.InstalledPath()
	if err != nil {
		return false, err
	}
	if _, err := os.Lstat(app); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err := b.checkReplace(ctx, app); err != nil {
		return false, err
	}
	return true, uninstall(ctx, app, b.Manifest.BundleID)
}

func uninstall(ctx context.Context, app, bundleID string) error {
	for _, e := range allExtensions() {
		if path := extensionPath(app, e); exists(path) {
			output(ctx, "pluginkit", "-r", path) //nolint:errcheck // it might not be registered
		}
	}
	output(ctx, lsregister, "-u", app) //nolint:errcheck // it might not be registered
	if err := stop(ctx, app); err != nil {
		return err
	}
	if err := os.RemoveAll(app); err != nil {
		return err
	}
	dir, err := settings.Dir(bundleID)
	if err != nil {
		return err
	}
	return settings.Remove(dir)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// registration is an extension known to macOS.
type registration struct {
	id       string
	path     string
	disabled bool
}

// registrations returns the registered extensions with an identifier.
func registrations(ctx context.Context, id string) ([]registration, error) {
	out, err := output(ctx, "pluginkit", "-m", "-A", "-D", "-v", "-i", id)
	return parseRegistrations(out), err
}

// parseRegistrations parses lines of "<state>    <id>(<version>)\t<uuid>\t<date>\t<path>".
func parseRegistrations(out string) []registration {
	var regs []registration
	for line := range strings.Lines(out) {
		fields := strings.Split(strings.TrimRight(line, "\n"), "\t")
		if len(fields) < 4 {
			continue
		}
		id, _, _ := strings.Cut(strings.TrimLeft(fields[0], " +-!?="), "(")
		regs = append(regs, registration{
			id:       id,
			path:     fields[len(fields)-1],
			disabled: strings.HasPrefix(fields[0], "-"),
		})
	}
	return regs
}

func containsPath(regs []registration, path string) bool {
	for _, r := range regs {
		if r.path == path {
			return true
		}
	}
	return false
}
