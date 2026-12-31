package quicklook

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"io"
	"log/slog"
	"maps"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"

	"samuelks.com/quicklook/internal/settings"
	"samuelks.com/quicklook/internal/shim"
)

// memoryLimit makes the garbage collector work harder as an extension grows, since macOS can end
// extensions that use too much memory. It doesn't restrict how large an image can be.
const memoryLimit = 512 << 20

// Main runs the program and doesn't return. When started by macOS as an extension it serves
// requests using the registered handlers. As an app it opens files with the same handlers, and shows a
// window that describes the extensions and has controls for their settings.
// From the command line it runs [RenderCommand] or lists the supported content types.
//
// The default [slog] logger writes to the unified log, with the bundle identifier of the extension or
// app as the subsystem. Messages are readable by administrators of the computer, so
// avoid logging the contents of files.
func Main() {
	ext := shim.CurrentExtension()
	if ext == nil {
		if len(os.Args) > 1 && os.Args[1] == RenderCommand {
			if err := renderCommand(context.Background(), defaultRegistry, os.Args[2:], os.Stdout); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		}
		if id := shim.AppID(); id != "" {
			showApp(defaultRegistry, id)
			os.Exit(0)
		}
		fmt.Println("This program contains Quick Look extensions for:")
		for _, contentType := range defaultRegistry.contentTypes() {
			fmt.Println("  " + contentType)
		}
		os.Exit(0)
	}

	setUp(defaultRegistry)
	for _, contentType := range defaultRegistry.missing(ext) {
		slog.Error("No handler for a content type in Info.plist", "point", ext.Point, "contentType", contentType)
	}
	p := provider{registry: defaultRegistry}
	if ext.Point == shim.PointPreview {
		p.profile = shim.SRGBProfile()
		p.images = &previewFiles{
			dir:     filepath.Join(os.TempDir(), "quicklook-images"),
			maxSize: previewFilesSize,
		}
		p.images.removeAbandoned()
		p.audio = newAudioFiles(previewFilesSize)
	}
	if dir, err := settings.Dir(ext.AppID); err != nil {
		slog.Error("Using the default settings", "err", err)
	} else {
		defaultRegistry.loadSettings = func() (map[string]string, error) { return settings.Load(dir) }
	}
	defaultRegistry.onStuck = func() {
		slog.Error("Exiting because every handler is stuck")
		os.Exit(1)
	}
	os.Exit(shim.Run(p))
}

// newAudioFiles returns the files for audio previews, after removing abandoned ones.
func newAudioFiles(maxSize int64) *previewFiles {
	f := &previewFiles{dir: filepath.Join(os.TempDir(), "quicklook-audio"), maxSize: maxSize}
	f.removeAbandoned()
	return f
}

// setUp prepares a process that macOS started, which is an extension or the app.
func setUp(r *registry) {
	slog.SetDefault(slog.New(slog.NewTextHandler(shim.LogWriter(), &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			// The unified log records the time.
			if len(groups) == 0 && a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	})))
	// The inherited value can be outside the sandbox.
	if err := os.Setenv("TMPDIR", shim.TempDir()); err != nil {
		slog.Error("Failed to set the temporary directory", "err", err)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(memoryLimit)
	}
	r.freeMemory = shim.Trim
}

// app is the program when it's opened as an app.
type app struct {
	*registry
	audio       *previewFiles
	settingsDir string
	settingsErr error // the reason that there's no settingsDir
}

// showApp shows the app's windows until the user quits.
func showApp(r *registry, id string) {
	setUp(r)
	// Any number of windows can be open, and each one needs its file.
	a := app{registry: r, audio: newAudioFiles(math.MaxInt64)}
	a.settingsDir, a.settingsErr = settings.Dir(id)
	if a.settingsErr != nil {
		slog.Error("Using the default settings", "err", a.settingsErr)
	} else {
		r.loadSettings = func() (map[string]string, error) { return settings.Load(a.settingsDir) }
	}
	shim.ShowApp(a, r.previewTypes())
}

func (a app) Settings() []shim.AppSetting {
	return a.appSettings(context.Background(), func(string) bool { return true })
}

func (a app) appSettings(ctx context.Context, include func(name string) bool) []shim.AppSetting {
	values := a.settingValues(ctx)
	list := make([]shim.AppSetting, 0, len(a.settings))
	for _, s := range a.settings {
		if include(s.Name) {
			list = append(list, shim.AppSetting{
				Name: s.Name, Description: s.Description, Value: values[s.Name], Values: s.Values, Switch: s.Switch,
			})
		}
	}
	return list
}

func (a app) ChangeSetting(name, value string) error {
	if a.settingsErr != nil {
		return a.settingsErr
	}
	return settings.Change(a.settingsDir, name, value)
}

// Match returns the type to open a file as, or an empty string if no handler recognizes it.
func (a app) Match(path string) string { return a.match(context.Background(), path) }

// Open returns what to show for a file, and the settings that made a difference, also after an error. The values in
// chosen replace the ones of the settings with these names.
func (a app) Open(contentType, path string, chosen map[string]string) (*shim.Reply, []shim.AppSetting, error) {
	values := maps.Clone(chosen)
	if values == nil {
		values = make(map[string]string)
	}
	// The window can zoom, and keeps enlarged pixels sharp.
	values[enlargeSetting] = string(EnlargeOff)
	values[audioPictureSetting] = switchOn
	var used usedSettings
	ctx := context.WithValue(context.Background(), chosenSettingsKey{}, values)
	reply, err := a.open(context.WithValue(ctx, usedSettingsKey{}, &used), contentType, path)
	return reply, a.appSettings(ctx, used.has), err
}

func (a app) open(ctx context.Context, contentType, path string) (*shim.Reply, error) {
	preview, err := a.preview(ctx, &Request{Path: path, ContentType: contentType})
	if err != nil {
		slog.Error("Opening a file failed", "contentType", contentType, "err", err)
		return nil, err
	}
	switch p := preview.(type) {
	case *ImagePreview:
		return &shim.Reply{Title: p.Title, Image: shimImage(p.Image)}, nil
	case *AudioPreview:
		return audioReply(a.audio, p, path)
	case *DataPreview:
		inline := *p
		inline.Data, inline.Attachments = inlineAttachments(p), nil
		preview = &inline
	}
	return shimReply(preview), nil
}

func (r *registry) contentTypes() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Sorted(maps.Keys(r.handlers))
}

// previewTypes returns the content types that have a handler for previews.
func (r *registry) previewTypes() []string {
	return slices.DeleteFunc(r.contentTypes(), func(t string) bool { return r.lookup(t).Preview == nil })
}

// missing returns the content types that the extension declares but has no handler for.
func (r *registry) missing(ext *shim.Extension) []string {
	var types []string
	for _, contentType := range ext.ContentTypes {
		h := r.lookup(contentType)
		if (ext.Point == shim.PointPreview && h.Preview == nil) ||
			(ext.Point == shim.PointThumbnail && h.Thumbnail == nil) {
			types = append(types, contentType)
		}
	}
	return types
}

// provider converts between the registry and the shim.
type provider struct {
	*registry
	// These are only set in a preview extension.
	images, audio *previewFiles
	profile       []byte // ICC profile of images
}

func (p provider) Preview(contentType, path string) (*shim.Reply, error) {
	preview, err := p.preview(context.Background(), &Request{Path: path, ContentType: contentType})
	if err != nil {
		slog.Error("Preview failed", "contentType", contentType, "err", err)
		return nil, err
	}
	switch preview := preview.(type) {
	case *ImagePreview:
		return fileReply(p.images, ".tiff", preview.Title, path, func(w io.Writer) error {
			return writeTIFF(w, shimImage(preview.Image), p.profile)
		})
	case *AudioPreview:
		return audioReply(p.audio, preview, path)
	default:
		return shimReply(preview), nil
	}
}

func audioReply(files *previewFiles, p *AudioPreview, path string) (*shim.Reply, error) {
	return fileReply(files, audioFileExt(p), p.Title, path, func(w io.Writer) error { return writeAudio(w, p) })
}

// fileReply shows a new file with the extension ext that write creates. The default title is the name of the file at path.
func fileReply(files *previewFiles, ext, title, path string, write func(io.Writer) error) (*shim.Reply, error) {
	if title == "" {
		title = filepath.Base(path)
	}
	file, err := files.create(ext, write)
	if err != nil {
		slog.Error("Failed to write the file of a preview", "err", err)
		return nil, err
	}
	return &shim.Reply{Title: title, Path: file}, nil
}

func (p provider) Thumbnail(contentType, path string, maxWidth, maxHeight int) (*shim.Image, error) {
	m, err := p.thumbnail(context.Background(), &ThumbnailRequest{
		Request:   Request{Path: path, ContentType: contentType},
		MaxWidth:  maxWidth,
		MaxHeight: maxHeight,
	})
	if err != nil {
		slog.Error("Thumbnail failed", "contentType", contentType, "err", err)
		return nil, err
	}
	return shimImage(m), nil
}

// shimReply converts a preview that doesn't need a new file.
func shimReply(preview Preview) *shim.Reply {
	switch p := preview.(type) {
	case *FilePreview:
		return &shim.Reply{Title: p.Title, Path: p.Path}
	case *DataPreview:
		r := &shim.Reply{
			Title:       p.Title,
			ContentType: p.ContentType,
			Data:        p.Data,
			Width:       p.Width,
			Height:      p.Height,
		}
		for id, a := range p.Attachments {
			r.Attachments = append(r.Attachments, shim.Attachment{ID: id, ContentType: a.ContentType, Data: a.Data})
		}
		return r
	default:
		panic(fmt.Sprintf("quicklook: unknown preview type %T", preview))
	}
}

// shimImage returns the pixels of an image without copying them if possible.
func shimImage(m image.Image) *shim.Image {
	b := m.Bounds()
	out := &shim.Image{Width: b.Dx(), Height: b.Dy()}
	switch m := m.(type) {
	case *image.RGBA:
		out.Pix, out.Stride, out.Premultiplied = m.Pix, m.Stride, true
	case *image.NRGBA:
		out.Pix, out.Stride = m.Pix, m.Stride
	}
	// The last row of a subimage can be shorter than the stride.
	if out.Pix == nil || len(out.Pix) < out.Stride*out.Height {
		c := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(c, c.Rect, m, b.Min, draw.Src)
		out.Pix, out.Stride, out.Premultiplied = c.Pix, c.Stride, true
	}
	return out
}
