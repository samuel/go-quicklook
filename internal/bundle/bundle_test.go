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

	"samuelks.com/quicklook/internal/shim"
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
		"entitlements.plist":     m.extensionEntitlements(),
		"app-entitlements.plist": m.appEntitlements(),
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

func TestSystemTypes(t *testing.T) {
	flic := Type{ID: "public.flc-animation", Declare: DeclareNone, Thumbnail: true}
	unknown := Type{ID: "com.example.unknown", Declare: DeclareNone, Preview: true}
	declared := Type{ID: "com.example.t", Declare: DeclareImported, Description: "T", Extensions: []string{"t", "u"}}
	for _, tc := range []struct {
		typ  Type
		want string
	}{
		{unknown, "com.example.unknown"},
		{declared, "T (.t, .u)"},
	} {
		if got := tc.typ.displayName(); got != tc.want {
			t.Errorf("%s: name = %q, want %q", tc.typ.ID, got, tc.want)
		}
	}

	if shim.LookupType(flic.ID) == nil {
		t.Skip("requires macOS and cgo")
	}
	// The description depends on the user's language.
	if got := flic.displayName(); strings.HasPrefix(got, flic.ID) || !strings.Contains(got, ".flc") {
		t.Errorf("name = %q, want a description and extensions", got)
	}
	if !isAudiovisual(flic.ID) {
		t.Errorf("%s isn't audiovisual", flic.ID)
	}
	if isAudiovisual("public.png") || isAudiovisual(unknown.ID) {
		t.Error("an image or unknown type is audiovisual")
	}

	m := Manifest{Types: []Type{declared, flic}}
	dir := t.TempDir()
	for name, want := range map[string]string{"a.t": declared.ID, "a.flc": flic.ID, "a.png": ""} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		var got string
		if typ := m.typeForFile(path); typ != nil {
			got = typ.ID
		}
		if got != want {
			t.Errorf("type of %s = %q, want %q", name, got, want)
		}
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
		{`"version"`, `"minimumOS": "14.0", "version"`, "too old"},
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

// serveModules makes the go command download modules from a map of files instead of the network. The
// keys look like "example.com/module@v1.0.0/file".
func serveModules(t *testing.T, files map[string]string) {
	t.Helper()
	proxy := t.TempDir()
	modules := make(map[string]map[string]string)
	for name, content := range files {
		path, rest, _ := strings.Cut(name, "@")
		version, file, _ := strings.Cut(rest, "/")
		key := path + "@" + version
		if modules[key] == nil {
			modules[key] = make(map[string]string)
		}
		modules[key][file] = content
	}
	versions := make(map[string]string)
	for key, files := range modules {
		path, version, _ := strings.Cut(key, "@")
		var archive bytes.Buffer
		zw := zip.NewWriter(&archive)
		for name, content := range files {
			w, err := zw.Create(key + "/" + name)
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
		dir := filepath.Join(proxy, filepath.FromSlash(path), "@v")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		versions[path] += version + "\n"
		for name, content := range map[string]string{
			"list": versions[path], version + ".info": `{"Version":"` + version + `"}`,
			version + ".mod": files["go.mod"], version + ".zip": archive.String(),
		} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("GOPROXY", "file://"+filepath.ToSlash(proxy))
	t.Setenv("GOPRIVATE", "")
	t.Setenv("GONOPROXY", "")
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("GOFLAGS", "-modcacherw") // so that the cache can be deleted
}

func TestInitModule(t *testing.T) {
	serveModules(t, map[string]string{
		libraryPath + "@v1.2.3/go.mod": "module " + libraryPath + "\n",
		libraryPath + "@v1.2.3/a.go":   "package quicklook\n",
	})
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

func TestHandlerRank(t *testing.T) {
	for _, tc := range []struct {
		conformsTo string
		open       bool
		want       string
	}{
		{"public.image", false, "Alternate"},
		{"public.source-code", false, "None"},
		{"public.data", false, "None"},
		{"public.data", true, "Alternate"},
	} {
		if got := (&Type{ConformsTo: []string{tc.conformsTo}, Open: tc.open}).handlerRank(); got != tc.want {
			t.Errorf("%s with open %t: got %s, want %s", tc.conformsTo, tc.open, got, tc.want)
		}
	}
}

const requireLibrary = "\nrequire " + libraryPath + " v0.6.1\n"

func TestCheckLibraryVersion(t *testing.T) {
	for _, tc := range []struct{ library, program, want string }{
		{"v0.6.0", "v0.6.0", ""},
		{"v0.6.0", "v0.8.0", ""},
		{"v0.7.9", "v0.7.0", ""},
		{"v0.7.1-0.20261224165753-07836aaccd03", "v0.7.0", ""},
		{"", "v0.2.0", ""},
		{"v9.0.0", "latest", ""},
		{"v0.8.0", "v0.7.9", "go install " + libraryPath + "/cmd/goql@v0.8.0"},
		{"v1.0.0", "v0.9.0", "newer than this version"},
		{"v0.0.0-20261224165753-07836aaccd03", "v0.2.0", "needs " + oldestLibrary},
	} {
		err := checkLibraryVersion(tc.library, tc.program)
		if (err == nil) != (tc.want == "") || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("library %q with goql %q: got %v, want %q", tc.library, tc.program, err, tc.want)
		}
	}
}

func TestFetch(t *testing.T) {
	manifest, err := os.ReadFile("testdata/example/quicklook.json")
	if err != nil {
		t.Fatal(err)
	}
	const program = "package main\n\nfunc main() {}\n"
	serveModules(t, map[string]string{
		libraryPath + "@v0.6.1/go.mod":                    "module " + libraryPath + "\n",
		libraryPath + "@v0.0.1/go.mod":                    "module " + libraryPath + "\n",
		"example.com/app@v1.0.0/go.mod":                   "module example.com/app\n" + requireLibrary,
		"example.com/unrelated@v1.0.0/go.mod":             "module example.com/unrelated\n",
		"example.com/unrelated@v1.0.0/main.go":            program,
		"example.com/unrelated@v1.0.0/" + ManifestName:    string(manifest),
		"example.com/old@v1.0.0/go.mod":                   "module example.com/old\n\nrequire " + libraryPath + " v0.0.1\n",
		"example.com/old@v1.0.0/main.go":                  program,
		"example.com/old@v1.0.0/" + ManifestName:          string(manifest),
		"example.com/app@v1.0.0/cmd/look/main.go":         program,
		"example.com/app@v1.0.0/cmd/look/" + ManifestName: string(manifest),
		"example.com/app@v1.0.0/plain/main.go":            program,
		"example.com/app@v1.0.0/library/a.go":             "package library\n",
		"example.com/replaced@v1.0.0/go.mod":              "module example.com/replaced\n\nreplace example.com/x => ../x\n",
		"example.com/replaced@v1.0.0/main.go":             program,
		"example.com/replaced@v1.0.0/" + ManifestName:     string(manifest),
	})
	for _, arg := range []string{"example.com/app/cmd/look", "example.com/app/cmd/look@v1.0.0"} {
		b, cleanup, err := Fetch(t.Context(), arg)
		if err != nil {
			t.Fatal(err)
		}
		if b.Source.Package != "example.com/app/cmd/look" || b.Source.Version != "v1.0.0" || !strings.HasPrefix(b.Source.Sum, "h1:") {
			t.Errorf("%s: source = %+v", arg, b.Source)
		}
		if err := os.WriteFile(filepath.Join(b.Dir, "main.go"), nil, 0o600); err != nil {
			t.Errorf("the copy isn't writable: %v", err)
		}
		cleanup()
		if _, err := os.Stat(b.Dir); err == nil {
			t.Error("the copy wasn't deleted")
		}
	}
	for arg, want := range map[string]string{
		"example.com/app/plain":           "has no quicklook.json",
		"example.com/app/library":         "isn't a program",
		"example.com/app/missing":         "does not contain package",
		"example.com/app/cmd/look@v2.0.0": "v2.0.0",
		"example.com/replaced":            "replace directives",
		"example.com/unrelated":           "doesn't use " + libraryPath,
		"example.com/old":                 "needs " + oldestLibrary + " or later",
		"./app":                           "local path",
		"app":                             "must look like",
		"example.com/app/...":             "must look like",
		"example.com/app@":                "must look like",
	} {
		_, _, err := Fetch(t.Context(), arg)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", arg, err, want)
		}
	}
}

func TestFetchUpgrade(t *testing.T) {
	manifest, err := os.ReadFile("testdata/example/quicklook.json")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{libraryPath + "@v0.6.1/go.mod": "module " + libraryPath + "\n"}
	for _, version := range []string{"v1.0.0", "v1.1.0", "v1.2.0-beta.1"} {
		files["example.com/app@"+version+"/go.mod"] = "module example.com/app\n" + requireLibrary
		files["example.com/app@"+version+"/main.go"] = "package main\n\nfunc main() {}\n"
		files["example.com/app@"+version+"/"+ManifestName] = string(manifest)
	}
	serveModules(t, files)
	for installed, want := range map[string]string{
		"v1.0.0":        "v1.1.0",
		"v1.1.0":        "v1.1.0",
		"v1.2.0-beta.1": "v1.2.0-beta.1", // newer than the latest release
	} {
		b, cleanup, err := FetchUpgrade(t.Context(), &Source{Package: "example.com/app", Version: installed})
		if err != nil {
			t.Fatal(err)
		}
		cleanup()
		if b.Source.Version != want {
			t.Errorf("upgraded %s to %s, want %s", installed, b.Source.Version, want)
		}
	}
}

func TestPrintable(t *testing.T) {
	if got := printable("é\x1b[2K\n\u202e"); got != "é\ufffd[2K\ufffd\ufffd" {
		t.Errorf("got %q", got)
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
	if got := commandOutput(t, "otool", "-l", binary); !strings.Contains(got, "minos 15.0") {
		t.Error("the binary doesn't use the minimum OS")
	}

	// Other apps are ignored.
	if err := os.MkdirAll(filepath.Join(out, "Other.app", "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	apps, err := appsIn(t.Context(), out)
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || apps[0].Path != filepath.Join(out, b.Manifest.AppName()) || apps[0].Name != b.Manifest.Name ||
		apps[0].BundleID != b.Manifest.BundleID || apps[0].Version != b.Manifest.Version {
		t.Fatalf("apps = %+v", apps)
	}
	if same, err := apps[0].SameTypes(b.Manifest); err != nil || !same {
		t.Errorf("SameTypes = %t, %v for the same manifest", same, err)
	}
	b.Manifest.Types[0].Thumbnail = true
	if same, err := apps[0].SameTypes(b.Manifest); err != nil || same {
		t.Errorf("SameTypes = %t, %v after adding thumbnails", same, err)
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
