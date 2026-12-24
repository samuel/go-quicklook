package bundle

import "context"

// sourceKey is the key for the source in the Info.plist of an app.
const sourceKey = "GoqlSource"

// Source is the published package that an app was built from.
type Source struct {
	Package string // import path of the main package
	Version string
	Sum     string // checksum of the module, as in go.sum
}

func (s *Source) String() string { return s.Package + "@" + s.Version }

// installedSource returns the source recorded in an app, or nil if it was built from a local
// directory.
func installedSource(ctx context.Context, app string) (*Source, error) {
	var info struct{ GoqlSource *Source }
	err := readPlist(ctx, infoPath(app), &info)
	return info.GoqlSource, err
}
