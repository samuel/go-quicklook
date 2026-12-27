// Package shim connects Go code to the macOS extension points for Quick Look.
package shim

// Provider creates the content for requests from Quick Look. It's called concurrently.
type Provider interface {
	Preview(contentType, path string) (*Reply, error)
	Thumbnail(contentType, path string, maxWidth, maxHeight int) (*Image, error)
}

// Reply is a preview. Data is only used if Path is empty.
type Reply struct {
	Title string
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
	// AppID is the bundle identifier of the app that contains the extension.
	AppID string
	// TempDir is the temporary directory inside the sandbox.
	TempDir string
}

// AppSetting is a setting to show in the app's window.
type AppSetting struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Value       string   `json:"value"`
	Values      []string `json:"values"`
	// Switch is set if the values are off and on. It's shown as a checkbox instead of a menu.
	Switch bool `json:"switch"`
}

// Extension points for Quick Look.
const (
	PointPreview   = "com.apple.quicklook.preview"
	PointThumbnail = "com.apple.quicklook.thumbnail"
)

// TypeInfo describes a uniform type identifier.
type TypeInfo struct {
	Description string // in the user's language, or empty
	Extensions  []string
	Supertypes  []string // every type that it conforms to, directly or not
}
