// Package shim connects Go code to the macOS extension points for Quick Look.
package shim

// Provider creates the content for requests from Quick Look. It's called concurrently.
type Provider interface {
	Preview(contentType, path string) (*Reply, error)
	Thumbnail(contentType, path string, maxWidth, maxHeight int) (*Image, error)
}

// Reply is a preview. Exactly one of Image, Data, and Path is used: Image if it's not nil, then Path
// if it's not empty, and otherwise Data.
type Reply struct {
	Title string
	Image *Image
	Path  string

	ContentType   string
	Data          []byte
	Width, Height int
	Attachments   []Attachment
}

// Attachment is a file used by an HTML preview.
type Attachment struct {
	ID, ContentType string
	Data            []byte
}

// Image is an 8-bit RGBA image in the sRGB color space. Pix must not be modified after it's returned
// to Quick Look, and must have Stride*Height bytes.
type Image struct {
	Pix                   []byte
	Width, Height, Stride int
	Premultiplied         bool
}

// Extension describes the extension that the process is running as.
type Extension struct {
	Point        string
	ContentTypes []string
	// TempDir is the temporary directory inside the sandbox.
	TempDir string
}

// Extension points for Quick Look.
const (
	PointPreview   = "com.apple.quicklook.preview"
	PointThumbnail = "com.apple.quicklook.thumbnail"
)
