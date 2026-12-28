// Package quicklook implements macOS Quick Look preview and thumbnail extensions in Go.
//
// A program registers a [Handler] for each file type it supports and then calls [Main]:
//
//	func main() {
//		quicklook.Handle("com.example.pcx", quicklook.ImageHandler(pcx.Decode, pcx.DecodeConfig))
//		quicklook.Main()
//	}
//
// The same binary serves as the preview extension, the thumbnail extension, and the app that
// contains them. Handlers don't depend on macOS. Use [Render] and [RenderThumbnail] to run them
// in tests on any platform.
package quicklook

import (
	"context"
	"image"
)

// Handler creates previews and thumbnails for a file type. A function may be nil if it's not
// supported. Handlers are called concurrently.
//
// The context is canceled when the time limit is reached. The result is then ignored, but the
// handler keeps running until it returns, so slow handlers should check the context. An extension
// exits if [Limits].Concurrent handlers are running past the time limit, and macOS starts it again
// for the next file.
type Handler struct {
	Preview func(context.Context, *Request) (Preview, error)
	// Thumbnail returns an image of any size, which is scaled to fit the request.
	Thumbnail func(context.Context, *ThumbnailRequest) (image.Image, error)
	// Match returns whether Preview supports a file, by looking at its contents. The app calls it for a file that the
	// user opens if there's no handler for the type of the file. If no handler matches, the user has to choose a format.
	// Quick Look only goes by the type.
	Match func(context.Context, *Request) bool
}

// Request describes the file to preview.
type Request struct {
	Path string
	// ContentType is the uniform type identifier that the handler was registered with, also if the file has
	// another one.
	ContentType string
}

// ThumbnailRequest describes the file to create a thumbnail for.
type ThumbnailRequest struct {
	Request
	// MaxWidth and MaxHeight are the space available for the thumbnail in pixels.
	MaxWidth, MaxHeight int
}

var defaultRegistry = newRegistry()

// Handle registers the handler for a uniform type identifier such as "com.example.pcx". It panics
// if the identifier is empty or already registered, or if the handler has no functions. Call it
// before [Main].
func Handle(contentType string, h Handler) {
	defaultRegistry.handle(contentType, h)
}

// SetLimits replaces the limits applied to all handlers. Call it before [Main].
func SetLimits(l Limits) {
	defaultRegistry.setLimits(l)
}

// Render returns the preview for a file using the handler registered for contentType. It applies
// the same limits as the extension.
func Render(ctx context.Context, path, contentType string) (Preview, error) {
	return defaultRegistry.preview(ctx, &Request{Path: path, ContentType: contentType})
}

// RenderThumbnail returns the thumbnail for a file using the handler registered for contentType.
// Large images are reduced, but the result can still be up to twice the maximum size because the
// final scaling is done when drawing.
func RenderThumbnail(ctx context.Context, path, contentType string, maxWidth, maxHeight int) (image.Image, error) {
	return defaultRegistry.thumbnail(ctx, &ThumbnailRequest{
		Request:   Request{Path: path, ContentType: contentType},
		MaxWidth:  maxWidth,
		MaxHeight: maxHeight,
	})
}
