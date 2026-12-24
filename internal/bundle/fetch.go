package bundle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Fetch downloads a published package, such as "example.com/a/cmd/b@v1.0.0", and returns a builder
// for a copy of it. The version is the latest if there isn't one. Call the returned function to
// delete the copy.
func Fetch(ctx context.Context, arg string) (*Builder, func(), error) {
	pkg, version, ok := strings.Cut(arg, "@")
	if !ok {
		version = "latest"
	}
	switch first, _, _ := strings.Cut(pkg, "/"); {
	case strings.HasPrefix(pkg, ".") || filepath.IsAbs(pkg):
		return nil, nil, fmt.Errorf("%s is a local path: use -C for a project in a local directory", pkg)
	case !strings.Contains(first, ".") || strings.HasPrefix(pkg, "-") || strings.Contains(pkg, "...") || version == "":
		return nil, nil, fmt.Errorf("%q must look like example.com/package or example.com/package@v1.0.0", arg)
	}
	return fetchTemp(ctx, pkg, version)
}

// FetchUpgrade is like [Fetch] for the latest version of an installed app's package. It returns the
// installed version if that's newer, such as when it's a commit after the latest release.
func FetchUpgrade(ctx context.Context, src *Source) (*Builder, func(), error) {
	return fetchTemp(ctx, src.Package, src.Version, "upgrade")
}

func fetchTemp(ctx context.Context, pkg string, versions ...string) (*Builder, func(), error) {
	tmp, err := os.MkdirTemp("", "goql-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { os.RemoveAll(tmp) } //nolint:errcheck // nothing to do about a leftover temporary directory
	b, err := fetch(ctx, tmp, pkg, versions)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return b, cleanup, nil
}

// fetch gets each version in order. The last one can be relative to the one before.
func fetch(ctx context.Context, tmp, pkg string, versions []string) (*Builder, error) {
	// Adding the package to an empty module finds the module that contains it.
	work := filepath.Join(tmp, "work")
	if err := os.Mkdir(work, 0o755); err != nil {
		return nil, err
	}
	if _, err := goOutput(ctx, work, "mod", "init", "work"); err != nil {
		return nil, err
	}
	for _, version := range versions {
		if _, err := goOutput(ctx, work, "get", pkg+"@"+version); err != nil {
			return nil, err
		}
	}
	var info struct {
		Name, Dir string
		Module    *struct{ Path, Version string }
	}
	if err := goJSON(ctx, work, &info, "list", "-json=Name,Dir,Module", pkg); err != nil {
		return nil, err
	}
	if info.Module == nil {
		return nil, fmt.Errorf("%s isn't in a module", pkg)
	}
	if info.Name != "main" {
		return nil, fmt.Errorf("%s isn't a program", pkg)
	}
	var module struct{ Dir, GoMod, Sum string }
	if err := goJSON(ctx, work, &module, "mod", "download", "-json", info.Module.Path+"@"+info.Module.Version); err != nil {
		return nil, err
	}

	if _, err := os.Stat(filepath.Join(module.Dir, "go.mod")); err != nil {
		return nil, fmt.Errorf("%s has no go.mod", info.Module.Path)
	}
	var gomod struct{ Replace []struct{} }
	if err := goJSON(ctx, work, &gomod, "mod", "edit", "-json", module.GoMod); err != nil {
		return nil, err
	}
	if len(gomod.Replace) != 0 {
		return nil, fmt.Errorf("the go.mod of %s has replace directives, so it can only be installed from a local directory", info.Module.Path)
	}

	dir, err := filepath.Rel(module.Dir, info.Dir)
	if err != nil {
		return nil, err
	}
	// The module cache is read-only.
	src := filepath.Join(tmp, "src")
	if err := os.CopyFS(src, os.DirFS(module.Dir)); err != nil {
		return nil, err
	}
	b, err := NewBuilder(filepath.Join(src, dir), os.Stderr)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s has no %s, so it isn't an app with Quick Look extensions", pkg, ManifestName)
	} else if err != nil {
		return nil, err
	}
	b.Source = &Source{Package: pkg, Version: info.Module.Version, Sum: module.Sum}
	return b, b.checkLibrary(ctx)
}

// goOutput runs a go command in a directory, ignoring workspaces.
func goOutput(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	return cmdOutput(cmd)
}

func goJSON(ctx context.Context, dir string, v any, args ...string) error {
	out, err := goOutput(ctx, dir, args...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(out), v); err != nil {
		return fmt.Errorf("go %s: %w", args[0], err)
	}
	return nil
}
