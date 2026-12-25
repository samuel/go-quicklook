package bundle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// AdHoc is the identity for signing without a certificate.
const AdHoc = "-"

// Builder builds and installs an app.
type Builder struct {
	Dir      string // directory of the main package and manifest
	Manifest *Manifest
	// Identity is the certificate to sign with, as accepted by codesign. If it's empty then the
	// first Apple Development certificate is used, or ad hoc signing if there isn't one.
	Identity string
	// Arches are the values of GOARCH to build. The default is the current architecture.
	Arches []string
	// Source is recorded in the app. It's nil for a local directory.
	Source *Source
	Log    io.Writer
}

// NewBuilder returns a builder for the project in a directory.
func NewBuilder(dir string, log io.Writer) (*Builder, error) {
	m, err := LoadManifest(dir)
	if err != nil {
		return nil, err
	}
	return &Builder{Dir: dir, Manifest: m, Arches: []string{runtime.GOARCH}, Log: log}, nil
}

// BuildDir returns the default output directory for Build.
func (b *Builder) BuildDir() string { return filepath.Join(b.Dir, "build") }

func (b *Builder) logf(format string, args ...any) {
	fmt.Fprintf(b.Log, format+"\n", args...) //nolint:errcheck // progress messages
}

// output runs a command and returns its standard output. The error includes standard error.
func output(ctx context.Context, name string, args ...string) (string, error) {
	return cmdOutput(exec.CommandContext(ctx, name, args...))
}

func cmdOutput(cmd *exec.Cmd) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s: %w: %s", filepath.Base(cmd.Path), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func requireMacOS() error {
	if runtime.GOOS != "darwin" {
		return errors.New("this command requires macOS")
	}
	return nil
}

// Build creates the app in a directory and returns its path. It replaces an app that was built from
// the same project.
func (b *Builder) Build(ctx context.Context, outDir string) (string, error) {
	if err := requireMacOS(); err != nil {
		return "", err
	}
	if err := b.checkLibrary(ctx); err != nil {
		return "", err
	}
	// The compiler runs in the project's directory.
	outDir, err := filepath.Abs(outDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	dest := filepath.Join(outDir, b.Manifest.AppName())
	if err := b.checkReplace(ctx, dest); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(outDir, ".goql-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // nothing to do about a leftover temporary directory

	binary := filepath.Join(tmp, "binary")
	if err := b.compile(ctx, tmp, binary); err != nil {
		return "", err
	}
	app := filepath.Join(tmp, b.Manifest.AppName())
	if err := b.assemble(app, binary); err != nil {
		return "", err
	}
	if err := b.sign(ctx, tmp, app); err != nil {
		return "", err
	}
	if err := os.RemoveAll(dest); err != nil {
		return "", err
	}
	if err := os.Rename(app, dest); err != nil {
		return "", err
	}
	return dest, nil
}

// checkReplace returns an error if the path exists and isn't this project's app.
func (b *Builder) checkReplace(ctx context.Context, app string) error {
	if _, err := os.Lstat(app); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	id, err := output(ctx, "plutil", "-extract", "CFBundleIdentifier", "raw", filepath.Join(app, "Contents", "Info.plist"))
	if err != nil {
		return fmt.Errorf("%s exists and its bundle identifier can't be read: %w", app, err)
	}
	if id = strings.TrimSpace(id); id != b.Manifest.BundleID {
		return fmt.Errorf("%s is a different app: its bundle identifier is %s, not %s", app, id, b.Manifest.BundleID)
	}
	return nil
}

// goEnv returns the environment for go commands. A published package doesn't use a workspace.
func (b *Builder) goEnv() []string {
	if b.Source != nil {
		return append(os.Environ(), "GOWORK=off")
	}
	return os.Environ()
}

func (b *Builder) compile(ctx context.Context, tmp, out string) error {
	// The build cache ignores MACOSX_DEPLOYMENT_TARGET so the flags are needed as well.
	minVersion := "-mmacosx-version-min=" + b.Manifest.MinimumOS
	cgoFlags := func(name string) string {
		flags, ok := os.LookupEnv(name)
		if !ok {
			flags = "-O2 -g"
		}
		return name + "=" + flags + " " + minVersion
	}
	var binaries []string
	for _, arch := range b.Arches {
		b.logf("Compiling for %s", arch)
		binary := filepath.Join(tmp, "binary-"+arch)
		cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-ldflags=-s -w", "-o", binary, ".")
		cmd.Dir = b.Dir
		cmd.Stdout, cmd.Stderr = b.Log, b.Log
		cmd.Env = append(b.goEnv(),
			"GOOS=darwin",
			"GOARCH="+arch,
			"CGO_ENABLED=1",
			"MACOSX_DEPLOYMENT_TARGET="+b.Manifest.MinimumOS,
			cgoFlags("CGO_CFLAGS"),
			cgoFlags("CGO_LDFLAGS"),
		)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("go build: %w", err)
		}
		binaries = append(binaries, binary)
	}
	if len(binaries) == 0 {
		return errors.New("no architectures to build")
	}
	_, err := output(ctx, "lipo", append([]string{"-create", "-output", out}, binaries...)...)
	return err
}

func (b *Builder) assemble(app, binary string) error {
	data, err := os.ReadFile(binary)
	if err != nil {
		return err
	}
	write := func(dir string, info dict) error {
		contents := filepath.Join(dir, "Contents")
		if err := os.MkdirAll(filepath.Join(contents, "MacOS"), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(contents, "Info.plist"), encodePlist(info), 0o644); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(contents, "MacOS", b.Manifest.Name), data, 0o755)
	}
	if err := write(app, b.Manifest.appInfo(b.Source)); err != nil {
		return err
	}
	for _, e := range b.Manifest.extensions() {
		if err := write(extensionPath(app, e), b.Manifest.extensionInfo(e)); err != nil {
			return err
		}
	}
	return nil
}

func extensionPath(app string, e *extension) string {
	return filepath.Join(app, "Contents", "PlugIns", e.name+".appex")
}

var identityRE = regexp.MustCompile(`(?m)^\s*\d+\) ([0-9A-F]{40}) "(Apple Development: .*)"`)

// findIdentity returns the hash and name of a certificate for local use.
func findIdentity(ctx context.Context) (hash, name string) {
	out, err := output(ctx, "security", "find-identity", "-v", "-p", "codesigning")
	if err != nil {
		return AdHoc, "ad hoc"
	}
	if m := identityRE.FindStringSubmatch(out); m != nil {
		return m[1], m[2]
	}
	return AdHoc, "ad hoc"
}

func (b *Builder) sign(ctx context.Context, tmp, app string) error {
	identity, name := b.Identity, b.Identity
	if identity == "" {
		identity, name = findIdentity(ctx)
	}
	b.logf("Signing (%s)", name)
	signBundle := func(path string, entitlements dict) error {
		entitlementsPath := filepath.Join(tmp, "entitlements.plist")
		if err := os.WriteFile(entitlementsPath, encodePlist(entitlements), 0o600); err != nil {
			return err
		}
		if _, err := output(ctx, "codesign", "--force", "--options", "runtime", "--timestamp=none", "--sign", identity,
			"--entitlements", entitlementsPath, path); err != nil {
			return err
		}
		return checkSandbox(ctx, path)
	}
	// Nested code has to be signed before the app that contains it.
	for _, e := range b.Manifest.extensions() {
		if err := signBundle(extensionPath(app, e), b.Manifest.extensionEntitlements()); err != nil {
			return err
		}
	}
	if err := signBundle(app, b.Manifest.appEntitlements()); err != nil {
		return err
	}
	_, err := output(ctx, "codesign", "--verify", "--deep", "--strict", app)
	return err
}

// checkSandbox returns an error if a bundle isn't sandboxed. macOS ignores an extension that isn't,
// without reporting why.
func checkSandbox(ctx context.Context, path string) error {
	out, err := output(ctx, "codesign", "--display", "--entitlements", "-", "--xml", path)
	if err != nil {
		return err
	}
	if !strings.Contains(out, "<key>"+sandboxEntitlement+"</key><true/>") {
		return fmt.Errorf("%s is signed without the sandbox entitlement", path)
	}
	return nil
}

// signer returns who signed a bundle: a team identifier or "ad hoc".
func signer(ctx context.Context, path string) (string, error) {
	// codesign writes the description to standard error.
	out, err := exec.CommandContext(ctx, "codesign", "--display", "--verbose=2", path).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("codesign: %w: %s", err, bytes.TrimSpace(out))
	}
	for line := range strings.Lines(string(out)) {
		if team, ok := strings.CutPrefix(strings.TrimSpace(line), "TeamIdentifier="); ok && team != "not set" {
			return "team " + team, nil
		}
	}
	return "ad hoc", nil
}
