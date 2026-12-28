package bundle

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"samuelks.com/quicklook/internal/shim"
)

type report struct {
	w        io.Writer
	problems int
}

func (r *report) ok(format string, args ...any) { r.line("ok      ", format, args...) }

func (r *report) note(format string, args ...any) { r.line("note    ", format, args...) }

func (r *report) problem(format string, args ...any) {
	r.problems++
	r.line("PROBLEM ", format, args...)
}

func (r *report) line(label, format string, args ...any) {
	fmt.Fprintf(r.w, label+format+"\n", args...) //nolint:errcheck // written to the terminal
}

// Doctor checks the installed app and, if path isn't empty, whether Quick Look will use it for the
// file. It returns the number of problems.
func (b *Builder) Doctor(ctx context.Context, w io.Writer, path string) (int, error) {
	if err := requireMacOS(); err != nil {
		return 0, err
	}
	r := &report{w: w}
	app, err := b.InstalledPath()
	if err != nil {
		return 0, err
	}
	if _, err := os.Stat(app); err != nil {
		r.problem("%s isn't installed: run goql install", b.Manifest.AppName())
	} else {
		r.ok("installed at %s", app)
		if src, err := installedSource(ctx, app); err != nil {
			r.problem("the source of the app can't be read: %v", err)
		} else if src != nil {
			r.ok("built from %s", src)
		} else {
			r.ok("built from a local directory")
		}
		b.checkSigning(ctx, r, app)
		b.checkRegistration(ctx, r, app)
	}
	if path != "" {
		if _, err := os.Stat(path); err != nil {
			return r.problems, err
		}
		b.checkFile(ctx, r, path)
	}
	return r.problems, nil
}

func (b *Builder) checkSigning(ctx context.Context, r *report, app string) {
	if _, err := output(ctx, "codesign", "--verify", "--deep", "--strict", app); err != nil {
		r.problem("the signature isn't valid: %v", err)
	} else if s, err := signer(ctx, app); err == nil {
		r.ok("signed (%s)", s)
	}
	if err := checkSandbox(ctx, app); err != nil {
		r.problem("app: %v", err)
	} else {
		r.ok("app is sandboxed")
	}
	for _, e := range b.Manifest.extensions() {
		if err := checkSandbox(ctx, extensionPath(app, e)); err != nil {
			r.problem("%s extension: %v", e.name, err)
		} else {
			r.ok("%s extension is sandboxed", e.name)
		}
	}
}

func (b *Builder) checkRegistration(ctx context.Context, r *report, app string) {
	for _, e := range b.Manifest.extensions() {
		regs, err := registrations(ctx, e.bundleID(b.Manifest))
		if err != nil {
			r.problem("%s extension: %v", e.name, err)
			continue
		}
		i := slices.IndexFunc(regs, func(reg registration) bool { return reg.path == extensionPath(app, e) })
		switch {
		case i < 0:
			r.problem("%s extension isn't registered: open the app once or run goql install", e.name)
		case regs[i].disabled:
			r.problem("%s extension is turned off in System Settings > General > Login Items & Extensions", e.name)
		default:
			r.ok("%s extension is registered", e.name)
		}
		for _, reg := range regs {
			if reg.path != extensionPath(app, e) {
				r.problem("another copy of the %s extension is registered and may be used instead: %s", e.name, reg.path)
			}
		}
	}
}

func (b *Builder) checkFile(ctx context.Context, r *report, path string) {
	contentType, err := shim.FileType(path)
	if err != nil {
		r.problem("macOS doesn't report a content type for %s: %v", path, err)
		return
	}
	t := b.Manifest.typeForID(contentType)
	if t == nil {
		switch declared := b.Manifest.TypeForPath(path); {
		case strings.HasPrefix(contentType, "dyn."):
			r.problem("no installed app declares a type for %s files", filepath.Ext(path))
		case declared != nil:
			r.problem("%s files have the type %s, declared by the system or another app, instead of %s: add a type to the "+
				`manifest with that id and "declare": "none"`, filepath.Ext(path), contentType, declared.ID)
		default:
			r.problem("the type of the file is %s, which isn't in the manifest", contentType)
		}
		return
	}
	r.ok("the type of the file is %s", contentType)

	if !t.Preview && !t.Thumbnail && t.Open {
		r.note("the manifest only lets the app open this type, so previews come from the system or another app")
		return
	}
	if !t.Preview && !t.Thumbnail {
		r.note("the manifest only declares this type, so previews come from the system or another app")
		return
	}
	for _, e := range b.Manifest.extensions() {
		if !slices.Contains(e.types, contentType) {
			r.note("the manifest doesn't enable the %s extension for this type", e.name)
			continue
		}
		others, err := claimants(ctx, e.point, contentType)
		if err != nil {
			r.problem("looking for other %s extensions: %v", e.name, err)
			continue
		}
		others = slices.DeleteFunc(others, func(reg registration) bool { return reg.id == e.bundleID(b.Manifest) })
		for _, reg := range others {
			r.problem("another %s extension also supports this type and may be used instead: %s", e.name, reg.path)
		}
		if len(others) == 0 {
			r.ok("no other %s extension supports this type", e.name)
		}
		if e.point == shim.PointThumbnail && isAudiovisual(contentType) {
			r.note("the type is audio or video, so macOS may use its own thumbnails instead, even if it can't read the file")
		}
	}
}

// isAudiovisual reports whether a type is a kind of audio or video. macOS 27 has a thumbnail extension for all of them,
// which it prefers to the extensions of apps. pluginkit doesn't list it.
func isAudiovisual(contentType string) bool {
	info := shim.LookupType(contentType)
	return info != nil && slices.Contains(info.Supertypes, "public.audiovisual-content")
}

// claimants returns the enabled extensions that list a content type.
func claimants(ctx context.Context, point, contentType string) ([]registration, error) {
	out, err := output(ctx, "pluginkit", "-m", "-v", "-p", point)
	if err != nil {
		return nil, err
	}
	var found []registration
	for _, reg := range parseRegistrations(out) {
		if reg.disabled {
			continue
		}
		// Extensions without the key or that can't be read don't support any files.
		out, err := output(ctx, "plutil", "-extract", "NSExtension.NSExtensionAttributes.QLSupportedContentTypes",
			"json", "-o", "-", filepath.Join(reg.path, "Contents", "Info.plist"))
		if err != nil {
			continue
		}
		var types []string
		if json.Unmarshal([]byte(out), &types) == nil && slices.Contains(types, contentType) {
			found = append(found, reg)
		}
	}
	return found, nil
}
