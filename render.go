package quicklook

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image/png"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"samuelks.com/quicklook/internal/settings"
)

// RenderCommand is the first argument that makes [Main] run a handler and write the result to a
// file, without Quick Look, or list the settings. The goql tool uses it.
const RenderCommand = "quicklook-render"

var extensionsByType = map[string]string{
	TypePDF:       ".pdf",
	TypeHTML:      ".html",
	TypeXML:       ".xml",
	TypePlainText: ".txt",
	TypeRTF:       ".rtf",
	"public.png":  ".png",
	"public.jpeg": ".jpg",
}

var mimeTypes = map[string]string{
	"public.png":              "image/png",
	"public.jpeg":             "image/jpeg",
	"com.compuserve.gif":      "image/gif",
	"public.svg-image":        "image/svg+xml",
	"public.css":              "text/css",
	"com.netscape.javascript": "text/javascript",
	TypeHTML:                  "text/html",
}

func renderCommand(ctx context.Context, r *registry, args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet(RenderCommand, flag.ContinueOnError)
	contentType := flags.String("type", "", "content type of the file")
	thumbnail := flags.Int("thumbnail", 0, "render a thumbnail for this size in pixels instead of a preview")
	out := flags.String("o", "", "output file")
	listSettings := flags.Bool("settings", false, "print the settings as JSON instead")
	flags.Func("set", "use `NAME=VALUE` for a setting", func(s string) error {
		name, value, _ := strings.Cut(s, "=")
		chosen, err := r.choose(ctx, name, value)
		if err != nil {
			return err
		}
		ctx = chosen
		return nil
	})
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *listSettings {
		return json.NewEncoder(stdout).Encode(append([]settings.Setting{}, r.settings...))
	}
	if flags.NArg() != 1 || *contentType == "" {
		return errors.New("a file and content type are required")
	}
	if *thumbnail > 0 && ctx.Value(chosenSettingsKey{}) != nil {
		return errors.New("settings only change previews, not thumbnails")
	}
	path := flags.Arg(0)

	kind, ext := "preview", ".png"
	var data []byte
	if *thumbnail > 0 {
		kind = "thumbnail"
		m, err := r.thumbnail(ctx, &ThumbnailRequest{
			Request:   Request{Path: path, ContentType: *contentType},
			MaxWidth:  *thumbnail,
			MaxHeight: *thumbnail,
		})
		if err != nil {
			return err
		}
		if data, err = encodePreview(&ImagePreview{Image: m}); err != nil {
			return err
		}
	} else {
		p, err := r.preview(ctx, &Request{Path: path, ContentType: *contentType})
		if err != nil {
			return err
		}
		switch p := p.(type) {
		case *DataPreview:
			if ext = extensionsByType[p.ContentType]; ext == "" {
				ext = ".data"
			}
		case *AudioPreview:
			ext = audioFileExt(p)
		case *FilePreview:
			ext = filepath.Ext(p.Path)
		}
		if data, err = encodePreview(p); err != nil {
			return err
		}
	}

	if *out == "" {
		*out = filepath.Base(path) + "." + kind + ext
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		return err
	}
	_, err := fmt.Fprintln(stdout, *out)
	return err
}

func encodePreview(preview Preview) ([]byte, error) {
	switch p := preview.(type) {
	case *ImagePreview:
		var b bytes.Buffer
		err := png.Encode(&b, p.Image)
		return b.Bytes(), err
	case *AudioPreview:
		var b bytes.Buffer
		err := writeAudio(&b, p)
		return b.Bytes(), err
	case *FilePreview:
		return os.ReadFile(p.Path)
	case *DataPreview:
		return inlineAttachments(p), nil
	default:
		return nil, fmt.Errorf("unknown preview type %T", preview)
	}
}

// inlineAttachments replaces "cid:" URLs in HTML so it can be viewed in a browser.
func inlineAttachments(p *DataPreview) []byte {
	if len(p.Attachments) == 0 {
		return p.Data
	}
	// Replace longer identifiers first since one can be a prefix of another.
	ids := slices.SortedFunc(maps.Keys(p.Attachments), func(a, b string) int { return len(b) - len(a) })
	var pairs []string
	for _, id := range ids {
		a := p.Attachments[id]
		mimeType := mimeTypes[a.ContentType]
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		pairs = append(pairs, "cid:"+id, "data:"+mimeType+";base64,"+base64.StdEncoding.EncodeToString(a.Data))
	}
	return []byte(strings.NewReplacer(pairs...).Replace(string(p.Data)))
}
