# Quick Look for Go

This package implements macOS Quick Look preview and thumbnail extensions in Go. These are the app
extensions that replaced `.qlgenerator` plugins, which macOS 15 and later don't load.

Register a handler for each file type and call `Main`:

```go
package main

import (
	"samuelks.com/pcx"
	"samuelks.com/quicklook"
)

func main() {
	quicklook.Handle("com.example.pcx", quicklook.ImageHandler(pcx.Decode, pcx.DecodeConfig))
	quicklook.Main()
}
```

`ImageHandler` covers image formats. Other handlers can return:

- an image (`ImagePreview`)
- audio that the handler decodes (`AudioPreview`), which plays with Quick Look's own controls, and can show a
  picture at the same time
- a PDF, HTML, XML, plain text, or RTF document (`DataPreview`), where HTML can include images with
  `ImageAttachment`
- a file in a format that Quick Look supports (`FilePreview`)

See the [package documentation](https://pkg.go.dev/samuelks.com/quicklook) for details.

Handlers run on any platform with `Render` and `RenderThumbnail`, which is useful for tests. The
extensions require macOS 15 or later and cgo. They're tested on Apple silicon and Intel.

Limits on file size, image size, time, and concurrency apply to every handler. Change them with
`SetLimits`.

Quick Look stretches and blurs images that are smaller than its window. For formats with pixel art, call
`EnlargeImages` to enlarge them with sharp edges instead. The user can choose how in the app's
[settings](#settings):

```go
quicklook.EnlargeImages(quicklook.EnlargeAuto)
```

For formats with transparency, `ImageBackground` lets the user choose what's behind the image. Otherwise dark
parts can be hard to see when macOS uses its dark appearance:

```go
quicklook.ImageBackground(quicklook.BackgroundCheckerboard)
```

An `AudioPreview` with a `Picture` is shown as a video, such as a song with a description of it. `AudioPicture` lets
the user turn the picture off, so that Quick Look only shows its controls for audio:

```go
quicklook.AudioPicture(true)
```

An extension can also have its own settings, which are a choice or a switch. Use the value in a preview
handler:

```go
var (
	palette = quicklook.ChoiceSetting("palette", "Palette", "VGA", "VGA", "Amiga")
	grid    = quicklook.SwitchSetting("grid", "Show a grid", false)
)

func preview(ctx context.Context, req *quicklook.Request) (quicklook.Preview, error) {
	m, err := decode(req.Path, palette.Value(ctx)) // "VGA" or "Amiga"
	if err != nil {
		return nil, err
	}
	if grid.Value(ctx) {
		drawGrid(m)
	}
	return &quicklook.ImagePreview{Image: m}, nil
}
```

Thumbnail handlers always get the defaults, because macOS keeps thumbnails and wouldn't ask for new ones
after a change. To try a value without Quick Look, use `goql render -set palette=Amiga FILE`, or
`palette.With(ctx, "Amiga")` with `Render` in a test.

## Building and installing

Extensions have to be inside a signed app. The `goql` tool builds the app from a main package and a
[`quicklook.json`](#quicklookjson) file. It needs macOS, Go, and Xcode or its command line tools.

```sh
go install samuelks.com/quicklook/cmd/goql@latest
```

If the shell can't find `goql`, add Go's directory for programs to your `PATH`, which is usually `~/go/bin`.

To start a new project in the current directory, with a handler that shows `.foo` files as text:

```sh
goql init -id com.example.MyApp -ext foo
goql install
```

`goql init` names the module after the directory. Change the name with `go mod edit -module`.

| Command          | Description                                                  |
| ---------------- | ------------------------------------------------------------ |
| `goql init`      | Create `quicklook.json`, `main.go`, and `go.mod`             |
| `goql render`    | Run a handler on a file and save the result                  |
| `goql install`   | Build the app and install it in `~/Applications`             |
| `goql doctor`    | Find out why there's no preview                              |
| `goql uninstall` | Remove the installed app                                     |
| `goql list`      | Show the installed apps and where they came from             |
| `goql upgrade`   | Update apps installed from a published package               |
| `goql settings`  | Show or change the settings of an installed app              |
| `goql build`     | Only build the app, for arm64 and amd64                      |

Use `goql <command> -h` for the flags of a command.

The app is signed with an Apple Development certificate if there is one. Otherwise it's signed ad hoc,
which works on the computer that built it.

## Installing published extensions

`goql install` also downloads, builds, and installs an app that someone else published as a Go module:

```sh
goql install samuelks.com/retrolook           # latest version
goql install samuelks.com/retrolook@v1.0.0
```

It shows the source, the app, and its file types, and asks before building. Use `-y` to skip the
question. A published app only replaces an app installed from the same package.

```sh
goql list
goql upgrade              # every published app, or one with goql upgrade RetroLook
goql uninstall RetroLook
```

An upgrade only asks if the file types of the app changed.

Extensions and the app that contains them run in a sandbox, but an extension can read every file that
it's asked to preview. Only install apps from people you trust.

To publish an app, push its module and tag a version. The `go.mod` file can't have `replace` directives.

## Opening files in the app

The app also opens files itself, with the same handlers. This is useful for zooming, and for files that Quick
Look doesn't pass to the extension because macOS gives them another type. Open the app from `~/Applications`
and drop a file on its window, or choose File > Open. If the app doesn't know the type of the file, it goes by the
contents, for handlers that have a `Match` function. Otherwise choose a format at the top of the window.

Zoom with the buttons or the View menu, and images, text, and PDFs also with a trackpad. At the actual size, an
image has one point for each pixel, and larger pixels stay sharp. JavaScript is off in HTML, as in Quick Look. Links
to web pages open in the browser.

Below the toolbar are the [settings](#settings) that make a difference for the file. A change there only applies to that
window, and isn't saved. Handlers don't have to do anything for this: the app shows a setting if the handler calls its
`Value` method for the file.

For types that conform to `public.image`, Finder also has the app in its "Open With" menu. It becomes the
default app for a type if no other app supports exactly that type. Other types aren't in the menu, so that the
app doesn't replace a text editor. Add them with `open` in [`quicklook.json`](#quicklookjson). This also works for a
type of Apple's that Quick Look shouldn't use the extension for. For example, macOS considers every `.bin` file to be a
MacBinary archive, but some have text art. The app opens the ones that a handler recognizes:

```go
quicklook.Handle("com.example.textart", quicklook.Handler{Preview: preview, Match: isTextArt})
```

```json
{ "id": "com.apple.macbinary-archive", "declare": "none", "preview": false, "thumbnail": false, "open": true }
```

## Settings

Open an app from `~/Applications` to change its settings, or use `goql`:

```sh
goql settings RetroLook              # show the settings
goql settings RetroLook enlarge 4x   # change one
```

A change applies to the next preview in Quick Look, and to files that are open in the app, except for values that were
chosen in the window of a file. The settings are in `~/Library/Application Support/goql`, and `goql uninstall` removes
them. The values of a switch are `on` and `off`.

Apps have their own settings, and these from the library if they call `AudioPicture`, `ImageBackground`, or
`EnlargeImages`:

| Setting         | Values                                                                    |
| --------------- | ------------------------------------------------------------------------- |
| `audio-picture` | `on`: show a picture while audio plays, if there is one                   |
|                 | `off`: only show the controls for audio                                   |
| `background`    | `none`: the window shows through the transparent parts of images          |
|                 | `white`, `black`, `checkerboard`: show this behind the image              |
| `enlarge`       | `off`: Quick Look stretches small images, which blurs them                |
|                 | `auto`: enlarge an image just enough to fill Quick Look's smallest window |
|                 | `2x`, `4x`, `8x`: enlarge every image, up to a size of 1280x960 pixels    |

Settings don't change thumbnails. `enlarge` and `audio-picture` don't change files opened in the app.

## quicklook.json

```json
{
  "name": "MyApp",
  "bundleID": "com.example.MyApp",
  "version": "1.0.0",
  "minimumOS": "15.0",
  "types": [
    {
      "id": "com.example.pcx",
      "declare": "imported",
      "description": "PCX image",
      "extensions": ["pcx"],
      "conformsTo": ["public.image"],
      "preview": true,
      "thumbnail": true
    }
  ]
}
```

`id` is the content type passed to `Handle`. `declare` is one of:

- `exported` for a format that you created
- `imported` for a format that someone else created
- `none` for a type that macOS or another app already declares. Only `id`, `preview`, `thumbnail`, and `open`
  are used.

If both `preview` and `thumbnail` are false then the type is only declared. That's enough for macOS to
preview text formats that conform to a type such as `public.source-code`.

Optional fields are `mimeTypes`, `referenceURL`, and `open` ([for "Open With"](#opening-files-in-the-app)) for a type, and `minimumOS` (15.0 by default) and
`copyright` for the app.

## Logs

The `log/slog` output of an extension goes to the unified log. The subsystem is the bundle identifier
followed by `.preview` or `.thumbnail`, or without either for files opened in the app:

```sh
log stream --predicate 'subsystem == "com.example.MyApp.preview"'
```

## Troubleshooting

Quick Look doesn't report why it ignores an extension. Start with `goql doctor FILE`, which checks the
installation, signature, registration, and the type of the file, and looks for other extensions that
support the same type. If it finds no problems:

- Use `goql render FILE` to check the handler.
- Read the [log](#logs) for errors.
- Remove other copies of the app. macOS can use any copy with the same bundle identifier.
- After changing who signs the app, macOS may ask for permission to use its existing data. Previews
  wait until you answer.

Extensions run in a sandbox. They can read the file being previewed and write to `os.TempDir`, but
can't open other files or use the network, except to read their own app's settings. The app that contains
them is sandboxed as well. It can change its settings, and read the files that the user opens with it.

To show an `ImagePreview` or `AudioPreview`, the library writes a TIFF, WAV, or QuickTime file in `os.TempDir`. An
image is up to about 100 MB, and a minute of stereo audio at 44.1 kHz is about 10 MB. For each kind, an extension keeps
the latest files up to 100 MB in total, and always at least two. The app keeps the files of the audio that it opened
until it quits. Files that are left are removed the next time that the extension or app starts.

## Examples

- [`examples/gpxlook`](examples/gpxlook) shows GPS tracks as an HTML page with a drawing and
  statistics, and has a setting for the units. It's a separate module so that this package has no
  dependencies. To install it, run `goql install -C examples/gpxlook` from the root of the repository.
- [RetroLook](https://github.com/samuel/retrolook) is a published app for old graphics and sound
  formats, such as PCX, ILBM, FLIC, ANSI art, and tracker modules. It shows the details of a song while it plays. To
  install it, run `goql install samuelks.com/retrolook`.
- [SourceLook](https://github.com/samuel/sourcelook) is a published app that shows source code as HTML with
  syntax highlighting, and has settings for the text. To install it, run
  `goql install samuelks.com/sourcelook`.

## License

[MIT](LICENSE)
