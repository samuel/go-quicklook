// Package shim connects Go code to the macOS extension points for Quick Look.
package shim

// Provider creates the content for requests from Quick Look. It's called concurrently.
type Provider interface {
	Preview(contentType, path string) (*Reply, error)
	Thumbnail(contentType, path string, maxWidth, maxHeight int) (*Image, error)
}

// Reply is a preview. It has either an image, a path, or data. Only the app supports images, and only extensions
// support attachments.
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
	// AppID is the bundle identifier of the app that contains the extension.
	AppID string
}

// App creates the content of the app's windows. Open is called concurrently.
type App interface {
	// Settings returns the settings with their current values. The user can change them outside of the app, but the
	// result has to have the same settings each time.
	Settings() []AppSetting
	ChangeSetting(name, value string) error
	// Match returns the type to open a file as, going by its contents, or an empty string. It's called if the type of
	// the file isn't one of those that were passed to ShowApp.
	Match(path string) string
	// Open returns what to show for a file. The type is one of those that were passed to ShowApp, and may not be the
	// type of the file. The values in chosen replace the ones of the settings with these names. It also returns the
	// settings that made a difference for the file, even if there's an error.
	Open(contentType, path string, chosen map[string]string) (*Reply, []AppSetting, error)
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
