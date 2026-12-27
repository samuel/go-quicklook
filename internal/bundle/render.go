package bundle

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"samuelks.com/quicklook"
)

// Render builds the project for this computer and runs a handler without Quick Look. The result is
// written to out, or to the current directory if it's empty. The type is found from the file's
// extension if contentType is empty. Each setting is NAME=VALUE, and the others have their defaults.
func (b *Builder) Render(ctx context.Context, path, contentType string, thumbnail int, out string, settings []string) error {
	if contentType == "" {
		t := b.Manifest.TypeForPath(path)
		if t == nil {
			return fmt.Errorf("the manifest has no type for %s files: use -type", filepath.Ext(path))
		}
		contentType = t.ID
	}
	tmp, err := os.MkdirTemp("", "goql-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // nothing to do about a leftover temporary directory

	binary := filepath.Join(tmp, "binary")
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, ".")
	build.Dir = b.Dir
	build.Stdout, build.Stderr = b.Log, b.Log
	if err := build.Run(); err != nil {
		return fmt.Errorf("go build: %w", err)
	}
	args := []string{quicklook.RenderCommand, "-type", contentType, "-thumbnail", strconv.Itoa(thumbnail), "-o", out}
	for _, s := range settings {
		args = append(args, "-set", s)
	}
	cmd := exec.CommandContext(ctx, binary, append(args, "--", path)...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
