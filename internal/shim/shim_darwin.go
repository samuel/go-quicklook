//go:build darwin && cgo

package shim

/*
#cgo CFLAGS: -fobjc-arc -Wall
#cgo LDFLAGS: -framework Foundation -framework CoreGraphics -framework QuickLookUI -framework AppKit
#cgo LDFLAGS: -framework QuickLookThumbnailing -framework UniformTypeIdentifiers -framework PDFKit -framework WebKit
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"runtime"
	"runtime/cgo"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"unsafe"
)

var provider Provider

// trimSize is the heap size above which memory is returned to the system.
const trimSize = 64 << 20

// Trim returns garbage from large images to the system. macOS suspends an extension soon after it
// replies, so this has to finish before the reply.
func Trim() {
	samples := []metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/memory/classes/heap/free:bytes"},
	}
	metrics.Read(samples)
	if samples[0].Value.Uint64()+samples[1].Value.Uint64() > trimSize {
		debug.FreeOSMemory()
	}
}

func init() {
	// The extension's main loop has to run on the main thread.
	runtime.LockOSThread()
}

// CurrentExtension returns the extension described by the main bundle, or nil if the process isn't
// an extension.
func CurrentExtension() *Extension {
	info := C.gqlExtensionInfo()
	if info == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(info))
	lines := strings.Split(C.GoString(info), "\n")
	// The identifier of an extension is the app's with one more part.
	id := lines[1]
	return &Extension{
		Point:        lines[0],
		ContentTypes: lines[2:],
		AppID:        strings.TrimSuffix(id, path.Ext(id)),
	}
}

// TempDir returns the temporary directory inside the sandbox.
func TempDir() string {
	dir := C.gqlTempDir()
	defer C.free(unsafe.Pointer(dir))
	return C.GoString(dir)
}

// SRGBProfile returns the ICC profile of the sRGB color space.
func SRGBProfile() []byte {
	p := C.gqlSRGBProfile()
	defer C.free(p.data)
	return C.GoBytes(p.data, C.int(p.len))
}

// Run serves requests using the provider. It must be called from the main goroutine of a process
// that is an extension. It returns the exit code.
func Run(p Provider) int {
	provider = p
	return int(C.gqlRun())
}

// AppID returns the bundle identifier of the app that the process is running as, or an empty string if it isn't
// an app.
func AppID() string {
	id := C.gqlAppID()
	defer C.free(unsafe.Pointer(id))
	return C.GoString(id)
}

// FileType returns the uniform type identifier that macOS uses for a file.
func FileType(path string) (string, error) {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	var cerr *C.char
	id := C.gqlFileType(cpath, &cerr)
	if cerr != nil {
		defer C.free(unsafe.Pointer(cerr))
		return "", errors.New(C.GoString(cerr))
	}
	defer C.free(unsafe.Pointer(id))
	return C.GoString(id), nil
}

// LookupType returns what macOS knows about a uniform type identifier, or nil if no app or system component
// declares it.
func LookupType(id string) *TypeInfo {
	cid := C.CString(id)
	defer C.free(unsafe.Pointer(cid))
	info := C.gqlTypeInfo(cid)
	if info == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(info))
	var t TypeInfo
	if err := json.Unmarshal([]byte(C.GoString(info)), &t); err != nil {
		return nil
	}
	return &t
}

var app App

// ShowApp shows the app's windows. It opens files whose type is one of contentTypes, and lets the user choose one for
// other files. It must be called from the main goroutine. It doesn't return, since macOS ends the process when the user
// quits.
func ShowApp(a App, contentTypes []string) {
	app = a
	types := C.CString(strings.Join(contentTypes, "\n"))
	defer C.free(unsafe.Pointer(types))
	C.gqlShowApp(types)
}

// gqlSettings returns a JSON array of AppSetting.
//
//export gqlSettings
func gqlSettings() *C.char { return settingsJSON(app.Settings()) }

func settingsJSON(settings []AppSetting) *C.char {
	b, err := json.Marshal(settings)
	if err != nil {
		panic(err) // the type always has a JSON encoding
	}
	return C.CString(string(b))
}

//export gqlChangeSetting
func gqlChangeSetting(name, value *C.char) *C.char {
	if err := app.ChangeSetting(C.GoString(name), C.GoString(value)); err != nil {
		return C.CString(err.Error())
	}
	return nil
}

type logWriter struct{}

// LogWriter returns a writer that sends each write to the unified log as one message.
func LogWriter() io.Writer { return logWriter{} }

func (logWriter) Write(b []byte) (int, error) {
	if len(b) != 0 {
		C.gqlLog((*C.char)(unsafe.Pointer(&b[0])), C.size_t(len(b)))
	}
	return len(b), nil
}

// pinned keeps memory in place while Quick Look uses it.
type pinned struct {
	runtime.Pinner
}

func (p *pinned) bytes(b []byte) C.gql_bytes {
	if len(b) == 0 {
		return C.gql_bytes{}
	}
	p.Pin(&b[0])
	return C.gql_bytes{data: unsafe.Pointer(&b[0]), len: C.size_t(len(b))}
}

func (p *pinned) image(m *Image) (C.gql_image, error) {
	if m.Width <= 0 || m.Height <= 0 || m.Stride < m.Width*4 || len(m.Pix) < m.Stride*m.Height {
		return C.gql_image{}, fmt.Errorf("invalid image: %dx%d with stride %d and %d bytes", m.Width, m.Height, m.Stride, len(m.Pix))
	}
	out := C.gql_image{
		pix:    p.bytes(m.Pix[:m.Stride*m.Height]),
		width:  C.int(m.Width),
		height: C.int(m.Height),
		stride: C.size_t(m.Stride),
	}
	if m.Premultiplied {
		out.premultiplied = 1
	}
	return out, nil
}

//export gqlRelease
func gqlRelease(handle C.uintptr_t) {
	h := cgo.Handle(handle)
	h.Value().(*pinned).Unpin()
	h.Delete()
}

//export gqlPreview
func gqlPreview(contentType, path *C.char) C.gql_reply {
	return replyWith(provider.Preview, contentType, path)
}

// gqlOpen opens a file with a JSON object of the values that the user chose for it.
//
//export gqlOpen
func gqlOpen(contentType, path, chosen *C.char) C.gql_reply {
	settings := []AppSetting{}
	out := replyWith(func(contentType, path string) (*Reply, error) {
		var values map[string]string
		if err := json.Unmarshal([]byte(C.GoString(chosen)), &values); err != nil {
			return nil, err
		}
		r, used, err := app.Open(contentType, path, values)
		settings = used
		return r, err
	}, contentType, path)
	out.settings = settingsJSON(settings)
	return out
}

//export gqlMatch
func gqlMatch(path *C.char) *C.char { return C.CString(app.Match(C.GoString(path))) }

func replyWith(open func(contentType, path string) (*Reply, error), contentType, path *C.char) C.gql_reply {
	return reply(func(p *pinned) (C.gql_reply, error) {
		r, err := open(C.GoString(contentType), C.GoString(path))
		if err != nil {
			return C.gql_reply{}, err
		}
		if r == nil {
			return C.gql_reply{}, errors.New("no preview")
		}
		var out C.gql_reply
		if r.Image != nil {
			if out.image, err = p.image(r.Image); err != nil {
				return C.gql_reply{}, err
			}
		}
		out.data = p.bytes(r.Data)
		attachments := make([]C.gql_attachment, len(r.Attachments))
		for i, a := range r.Attachments {
			attachments[i].data = p.bytes(a.Data)
		}

		out.title = C.CString(r.Title)
		out.content_type = C.CString(r.ContentType)
		out.width = C.int(r.Width)
		out.height = C.int(r.Height)
		if r.Path != "" {
			out.path = C.CString(r.Path)
		}
		if n := len(attachments); n != 0 {
			for i, a := range r.Attachments {
				attachments[i].identifier = C.CString(a.ID)
				attachments[i].content_type = C.CString(a.ContentType)
			}
			out.attachments = (*C.gql_attachment)(C.malloc(C.size_t(n) * C.sizeof_gql_attachment))
			out.attachment_count = C.int(n)
			copy(unsafe.Slice(out.attachments, n), attachments)
		}
		return out, nil
	})
}

//export gqlThumbnail
func gqlThumbnail(contentType, path *C.char, maxWidth, maxHeight C.int) C.gql_reply {
	return reply(func(p *pinned) (C.gql_reply, error) {
		m, err := provider.Thumbnail(C.GoString(contentType), C.GoString(path), int(maxWidth), int(maxHeight))
		if err != nil {
			return C.gql_reply{}, err
		}
		if m == nil {
			return C.gql_reply{}, errors.New("no thumbnail")
		}
		image, err := p.image(m)
		return C.gql_reply{image: image}, err
	})
}

// reply calls fn and converts an error or panic to a reply.
func reply(fn func(*pinned) (C.gql_reply, error)) (out C.gql_reply) {
	p := new(pinned)
	defer func() {
		if r := recover(); r != nil {
			p.Unpin()
			out = C.gql_reply{error: C.CString(fmt.Sprintf("panic: %v", r))}
		}
	}()
	out, err := fn(p)
	Trim() // converting an image can leave a copy
	if err != nil {
		p.Unpin()
		return C.gql_reply{error: C.CString(err.Error())}
	}
	out.handle = C.uintptr_t(cgo.NewHandle(p))
	return out
}
