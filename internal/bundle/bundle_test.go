package bundle

import (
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
		"app.plist":          m.appInfo(),
		"preview.plist":      m.extensionInfo(exts[0]),
		"thumbnail.plist":    m.extensionInfo(exts[1]),
		"entitlements.plist": entitlements(),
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
		{`"version"`, `"minimumOS": "11.0", "version"`, "too old"},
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
	if err := Init(dir, "My Plugin", "com.example.My-Plugin", ".foo"); err != nil {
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
	if err := Init(dir, "My Plugin", "com.example.My-Plugin", "foo"); err == nil {
		t.Error("overwrote existing files")
	}
}

func TestBuild(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS")
	}
	if testing.Short() {
		t.Skip("compiles a plugin")
	}
	b, err := NewBuilder("testdata/example", t.Output())
	if err != nil {
		t.Fatal(err)
	}
	b.Identity = AdHoc
	out, err := os.MkdirTemp(".", ".test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(out) }) //nolint:errcheck // temporary directory

	// The output directory is relative. The second build replaces the first.
	var app string
	for range 2 {
		if app, err = b.Build(t.Context(), out); err != nil {
			t.Fatal(err)
		}
	}
	if s, err := signer(t.Context(), app); err != nil || s != "ad hoc" {
		t.Errorf("signer = %q, %v", s, err)
	}
	preview := extensionPath(app, b.Manifest.extensions()[0])
	if err := checkSandbox(t.Context(), preview); err != nil {
		t.Error(err)
	}
	if err := checkSandbox(t.Context(), app); err == nil {
		t.Error("the app isn't sandboxed but no error was reported")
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
