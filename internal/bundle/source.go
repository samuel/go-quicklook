package bundle

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
)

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
	out, err := output(ctx, "plutil", "-convert", "json", "-o", "-", filepath.Join(app, "Contents", "Info.plist"))
	if err != nil {
		return nil, err
	}
	var info struct {
		Source *Source `json:"GoqlSource"`
	}
	if err := json.Unmarshal([]byte(out), &info); err != nil {
		return nil, fmt.Errorf("parsing Info.plist: %w", err)
	}
	return info.Source, nil
}
