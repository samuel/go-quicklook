package bundle

import (
	"archive/zip"
	"bytes"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "update golden files")

func TestPlistGolden(t *testing.T) {
	m, err := LoadManifest("testdata/example")
	if err != nil {
		t.Fatal(err)
	}
	exts := m.extensions()
	if len(exts) != 1 || exts[0].name != "preview" {
		t.Fatalf("got %d extensions, want only preview", len(exts))
	}
	// Cover the thumbnail extension as well.
	m.Types[0].Thumbnail = true
	exts = m.extensions()
	for name, info := range map[string]dict{
		"app.plist":              m.appInfo(&Source{Package: "example.com/a/cmd/b", Version: "v1.2.3", Sum: "h1:abc="}),
		"preview.plist":          m.extensionInfo(exts[0]),
		"thumbnail.plist":        m.extensionInfo(exts[1]),
		"entitlements.plist":     extensionEntitlements(),
		"app-entitlements.plist": appEntitlements(),
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("testdata", name)
			got := encodePlist(info)
			if *update {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestManifestValidation(t *testing.T) {
	const valid = `{"name": "A", "bundleID": "com.example.a", "version": "1.0", "types": [
		{"id": "com.example.t", "declare": "imported", "description": "T", "extensions": ["t"], "conformsTo": ["public.data"], "preview": true}
	]}`
	m, err := ParseManifest([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	if m.MinimumOS != defaultMinimumOS {
		t.Errorf("minimumOS = %q", m.MinimumOS)
	}
	if m.TypeForPath("x/FILE.T") == nil || m.TypeForPath("t") != nil {
		t.Error("TypeForPath doesn't match on the extension")
	}

	for _, tc := range []struct{ old, new, want string }{
		{`"name": "A"`, `"name": "../A"`, "name"},
		{`com.example.a"`, `example"`, "bundleID"},
		{`"1.0"`, `"v1"`, "version"},
		{`"version"`, `"minimumOS": "12.0", "version"`, "too old"},
		{`"version"`, `"extra": 1, "version"`, "unknown field"},
		{`"com.example.t"`, `"dyn.abc"`, "dynamic"},
		{`"com.example.t"`, `"public.data"`, "too general"},
		{`"com.example.t"`, `"public.png"`, "owned by Apple"},
		{`"imported"`, `"mine"`, "declare must be"},
		{`"imported"`, `"none"`, "aren't used"},
		{`["t"]`, `[".t"]`, "start with a period"},
		{`["public.data"]`, `[]`, "conformsTo"},
		{`"preview": true`, `"preview": false`, "at least one type"},
		{"]}", `, {"id": "com.example.t", "declare": "none", "preview": true}]}`, "more than once"},
	} {
		// Replace the last occurrence so that the closing brackets are at the end.
		i := strings.LastIndex(valid, tc.old)
		_, err := ParseManifest([]byte(valid[:i] + tc.new + valid[i+len(tc.old):]))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.new, err, tc.want)
		}
	}
}

func TestParseRegistrations(t *testing.T) {
	const out = "     com.example.a(1.0)\tUUID\t2026-12-24 00:55:45 +0000\t/Apps/A B.app/x.appex\n" +
		"-    com.example.b((null))\tUUID\t2026-12-24 00:55:45 +0000\t/b.appex\n" +
		" (2 plug-ins)\n"
	want := []registration{
		{id: "com.example.a", path: "/Apps/A B.app/x.appex"},
		{id: "com.example.b", path: "/b.appex", disabled: true},
	}
	if got := parseRegistrations(out); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestInit(t *testing.T) {
	dir := t.TempDir()
	if err := Init(dir, "My App", "com.example.My-App", ".foo"); err != nil {
		t.Fatal(err)
	}
	m, err := LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `"`+m.Types[0].ID+`"`) {
		t.Errorf("main.go doesn't handle %s", m.Types[0].ID)
	}
	if err := Init(dir, "My App", "com.example.My-App", "foo"); err == nil {
		t.Error("overwrote existing files")
	}
}

func TestInitModule(t *testing.T) {
	// Serve a small module instead of using the network.
	proxy := t.TempDir()
	versions := filepath.Join(proxy, filepath.FromSlash(libraryPath), "@v")
	if err := os.MkdirAll(versions, 0o755); err != nil {
		t.Fatal(err)
	}
	const gomod = "module " + libraryPath + "\n"
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	for name, content := range map[string]string{"go.mod": gomod, "a.go": "package quicklook\n"} {
		w, err := zw.Create(libraryPath + "@v1.2.3/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"list": "v1.2.3\n", "v1.2.3.info": `{"Version":"v1.2.3"}`, "v1.2.3.mod": gomod, "v1.2.3.zip": archive.String(),
	} {
		if err := os.WriteFile(filepath.Join(versions, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GOPROXY", "file://"+filepath.ToSlash(proxy))
	t.Setenv("GOPRIVATE", "")
	t.Setenv("GONOPROXY", "")
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("GOFLAGS", "-modcacherw") // so that the cache can be deleted

	dir := filepath.Join(t.TempDir(), "My App")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := "package main\n\nimport _ \"" + libraryPath + "\"\n\nfunc main() {}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"example.com/my-app", ""} { // the second time there's already a module
		got, err := InitModule(t.Context(), dir, "v1.2.3")
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("module = %q, want %q", got, want)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "require "+libraryPath+" v1.2.3\n") {
		t.Errorf("go.mod:\n%s", b)
	}
	if got := modulePath("_é"); got != "example.com/app" {
		t.Errorf("modulePath = %q", got)
	}
}

func TestBuild(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS")
	}
	if testing.Short() {
		t.Skip("compiles an app")
	}
	b, err := NewBuilder("testdata/example", t.Output())
	if err != nil {
		t.Fatal(err)
	}
	b.Identity = AdHoc
	source := &Source{Package: "example.com/a", Version: "v1.2.3", Sum: "h1:abc="}
	out, err := os.MkdirTemp(".", ".test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(out) }) //nolint:errcheck // temporary directory

	// The output directory is relative. The second build replaces the first.
	var app string
	for _, src := range []*Source{source, nil} {
		b.Source = src
		if app, err = b.Build(t.Context(), out); err != nil {
			t.Fatal(err)
		}
		if got, err := installedSource(t.Context(), app); err != nil || !reflect.DeepEqual(got, src) {
			t.Errorf("source = %v, %v, want %v", got, err, src)
		}
	}
	if s, err := signer(t.Context(), app); err != nil || s != "ad hoc" {
		t.Errorf("signer = %q, %v", s, err)
	}
	preview := extensionPath(app, b.Manifest.extensions()[0])
	for _, path := range []string{preview, app} {
		if err := checkSandbox(t.Context(), path); err != nil {
			t.Error(err)
		}
	}
	if err := checkSandbox(t.Context(), "/usr/bin/true"); err == nil {
		t.Error("a program isn't sandboxed but no error was reported")
	}
	if _, err := os.Stat(filepath.Join(app, "Contents", "PlugIns", "thumbnail.appex")); err == nil {
		t.Error("built a thumbnail extension without any types")
	}
	binary := filepath.Join(preview, "Contents", "MacOS", b.Manifest.Name)
	if got := commandOutput(t, "otool", "-l", binary); !strings.Contains(got, "minos 13.0") {
		t.Error("the binary doesn't use the minimum OS")
	}

	b.Manifest.BundleID = "com.example.different"
	if _, err := b.Build(t.Context(), out); err == nil || !strings.Contains(err.Error(), "different app") {
		t.Errorf("replacing another app: got %v", err)
	}
}

func commandOutput(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), name, args...).Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}
