package bundle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode"

	"samuelks.com/quicklook/internal/shim"
)

// CheckInstall returns an error if installing the app could affect one that isn't an earlier version
// of it. A published package can only replace an app from the same package.
func (b *Builder) CheckInstall(ctx context.Context) error {
	if err := requireMacOS(); err != nil {
		return err
	}
	dest, err := b.InstalledPath()
	if err != nil {
		return err
	}
	if err := b.checkReplace(ctx, dest); err != nil {
		return err
	}
	if b.Source == nil {
		return nil
	}
	installed, err := b.installed(ctx)
	if err != nil {
		return err
	}
	if installed.exists && (installed.source == nil || installed.source.Package != b.Source.Package) {
		return fmt.Errorf("%s was built from %s, not %s: run goql uninstall %q first to install this one",
			dest, DescribeSource(installed.source), b.Source.Package, b.Manifest.Name)
	}

	// macOS can use any app or extension with the same identifier.
	out, err := output(ctx, "mdfind", fmt.Sprintf(`kMDItemCFBundleIdentifier == "%s"c`, b.Manifest.BundleID))
	if err != nil {
		return err
	}
	others := strings.Split(strings.TrimSpace(out), "\n")
	for _, e := range b.Manifest.extensions() {
		regs, err := registrations(ctx, e.bundleID(b.Manifest))
		if err != nil {
			return err
		}
		for _, reg := range regs {
			others = append(others, reg.path)
		}
	}
	others = slices.DeleteFunc(others, func(path string) bool {
		return path == "" || path == dest || strings.HasPrefix(path, dest+"/")
	})
	if len(others) != 0 {
		return fmt.Errorf("the bundle identifier %s is already used by %s", b.Manifest.BundleID, others[0])
	}
	return nil
}

type installedApp struct {
	exists bool
	source *Source
}

func (b *Builder) installed(ctx context.Context) (installedApp, error) {
	path, err := b.InstalledPath()
	if err != nil {
		return installedApp{}, err
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return installedApp{}, nil
	} else if err != nil {
		return installedApp{}, err
	}
	src, err := installedSource(ctx, path)
	return installedApp{exists: true, source: src}, err
}

// DescribeSource returns the source of an app for display.
func DescribeSource(s *Source) string {
	if s == nil {
		return "a local directory"
	}
	return s.String()
}

// Summary describes what Install would install.
func (b *Builder) Summary(ctx context.Context, w io.Writer) error {
	installed, err := b.installed(ctx)
	if err != nil {
		return err
	}
	var s strings.Builder
	m := b.Manifest
	fmt.Fprintf(&s, "Source:   %s\n", DescribeSource(b.Source))
	fmt.Fprintf(&s, "App:      %s %s (%s)\n", m.Name, m.Version, m.BundleID)
	if installed.exists {
		fmt.Fprintf(&s, "Replaces: the installed app from %s\n", DescribeSource(installed.source))
	}
	s.WriteString("File types:\n")
	for _, t := range m.Types {
		var kinds []string
		if t.Preview {
			kinds = append(kinds, "previews")
		}
		if t.Thumbnail {
			kinds = append(kinds, "thumbnails")
		}
		if len(kinds) == 0 && t.Open {
			kinds = append(kinds, "opened in the app only")
		} else if len(kinds) == 0 {
			kinds = append(kinds, "declared only")
		}
		fmt.Fprintf(&s, "  %s: %s\n", printable(t.displayName()), strings.Join(kinds, " and "))
		for _, e := range m.extensions() {
			if !slices.Contains(e.types, t.ID) {
				continue
			}
			others, err := claimants(ctx, e.point, t.ID)
			if err != nil {
				return err
			}
			for _, reg := range others {
				if reg.id != e.bundleID(m) {
					fmt.Fprintf(&s, "    The %s extension %s also supports this type\n", e.name, printable(reg.path))
				}
			}
		}
	}
	_, err = io.WriteString(w, s.String())
	return err
}

// displayName returns the description and file extensions of a type. They come from macOS if the manifest doesn't
// declare the type.
func (t *Type) displayName() string {
	name, extensions := t.Description, t.Extensions
	if t.Declare == DeclareNone {
		if info := shim.LookupType(t.ID); info != nil {
			name, extensions = info.Description, info.Extensions
		}
	}
	if name == "" {
		name = t.ID
	}
	if len(extensions) != 0 {
		name += " (." + strings.Join(extensions, ", .") + ")"
	}
	return name
}

// printable replaces characters that could change how a terminal shows the rest of the text.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return unicode.ReplacementChar
		}
		return r
	}, s)
}
