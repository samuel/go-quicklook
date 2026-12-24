package bundle

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
)

// oldestLibrary is the first release of the library that works with the bundles this package builds.
// Update it when a bundle needs something new from the library.
const oldestLibrary = "v0.1.0"

// checkLibrary returns an error if the project uses a version of the library that doesn't match the
// bundles this package builds.
func (b *Builder) checkLibrary(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "go", "list", "-m", "-e", "-json", libraryPath)
	cmd.Dir = b.Dir
	cmd.Env = b.goEnv()
	out, err := cmdOutput(cmd)
	if err != nil {
		return fmt.Errorf("finding the version of %s: %w", libraryPath, err)
	}
	var module struct {
		Version string
		Replace *struct{ Version string }
		Error   *struct{ Err string }
	}
	if err := json.Unmarshal([]byte(out), &module); err != nil {
		return fmt.Errorf("finding the version of %s: %w", libraryPath, err)
	}
	if module.Error != nil {
		return fmt.Errorf("the project doesn't use %s: %s", libraryPath, module.Error.Err)
	}
	version := module.Version
	if module.Replace != nil {
		version = module.Replace.Version
	}
	return checkLibraryVersion(version, LibraryVersion())
}

// checkLibraryVersion compares the version of the library in a project with the version of this
// program. Versions that aren't published, such as a local directory, are accepted. Bundles can only
// change in a minor release, so patch releases are ignored.
func checkLibraryVersion(library, program string) error {
	used, ok := parseMinor(library)
	if !ok {
		return nil
	}
	if oldest, _ := parseMinor(oldestLibrary); used.compare(oldest) < 0 {
		return fmt.Errorf("the project uses %s %s, but this version of goql needs %s or later: update it in the project's go.mod",
			libraryPath, library, oldestLibrary)
	}
	if current, ok := parseMinor(program); ok && used.compare(current) > 0 {
		return fmt.Errorf("the project uses %s %s, which is newer than this version of goql (%s): run go install %s/cmd/goql@%s",
			libraryPath, library, program, libraryPath, library)
	}
	return nil
}

type minorVersion struct{ major, minor int }

var minorVersionRE = regexp.MustCompile(`^v(\d+)\.(\d+)\.`)

func parseMinor(version string) (minorVersion, bool) {
	m := minorVersionRE.FindStringSubmatch(version)
	if m == nil {
		return minorVersion{}, false
	}
	major, err1 := strconv.Atoi(m[1])
	minor, err2 := strconv.Atoi(m[2])
	return minorVersion{major, minor}, err1 == nil && err2 == nil
}

func (v minorVersion) compare(w minorVersion) int {
	return cmp.Or(cmp.Compare(v.major, w.major), cmp.Compare(v.minor, w.minor))
}
